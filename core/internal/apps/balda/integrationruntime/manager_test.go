//go:build unit || (!integration && !e2e)

package integrationruntime_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/channel"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliverycmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/httpfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/integrationcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/integrationruntime"
	"github.com/stretchr/testify/require"
)

const firstID = "02c6074d-6a2e-4ade-afd1-52ce2d229ed0"
const secondID = "999263c9-9b22-410b-b02c-b66159780d50"

type records map[integrationcmd.ID]integrationcmd.Record

func (r records) List(context.Context) ([]integrationcmd.Record, error) {
	var all []integrationcmd.Record
	for _, rec := range r {
		all = append(all, rec)
	}
	return all, nil
}
func (r records) Get(_ context.Context, id integrationcmd.ID) (integrationcmd.Record, error) {
	rec, ok := r[id]
	if !ok {
		return rec, integrationcmd.ErrUnavailable
	}
	return rec, nil
}

func record(id integrationcmd.ID, channel string) integrationcmd.Record {
	return integrationcmd.Record{Revision: integrationcmd.Revision{ID: id, Version: 1}, ChannelType: channel, Enabled: true, AccountKey: string(id)}
}

type sink struct {
	id    string
	mu    sync.Mutex
	calls []deliverycmd.Operation
}

func (a *sink) Deliver(_ context.Context, l deliverycmd.Locator, op deliverycmd.Operation) (deliverycmd.Result, error) {
	if l.IntegrationID != a.id {
		return deliverycmd.Result{}, errors.New("crossed clients")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.calls = append(a.calls, op)
	return deliverycmd.Result{ProviderMessageID: a.id}, nil
}

func phase(t *testing.T, m *integrationruntime.Manager, id integrationcmd.ID, want integrationcmd.Phase) {
	t.Helper()
	require.Eventually(t, func() bool { s, ok := m.Status(id); return ok && s.Phase == want }, 5*time.Second, time.Millisecond)
}

func gateway(t *testing.T, m *integrationruntime.Manager) http.Handler {
	t.Helper()
	r, err := httpfx.NewRegistry("/balda")
	require.NoError(t, err)
	require.NoError(t, r.SetGateway("test", m))
	require.Error(t, r.SetGateway("duplicate", m))
	return r.Handler()
}

func request(h http.Handler, path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/balda/gateway/"+path, nil))
	return w
}

func TestHotClientsAndGateway(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		name := "forward"
		if reverse {
			name = "reverse"
		}
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			store := records{}
			first, second := record(firstID, "telegram"), record(secondID, "telegram")
			sinks := map[integrationcmd.ID]*sink{firstID: {id: firstID}, secondID: {id: secondID}}
			var fail atomic.Bool
			fail.Store(true)
			open := func(_ context.Context, r integrationcmd.Record, _ <-chan struct{}) (integrationruntime.Client, error) {
				if r.ID == secondID && fail.Load() {
					return integrationruntime.Client{}, errors.New("private activation diagnostic")
				}
				h := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(r.ID)) })
				return integrationruntime.Client{Adapter: sinks[r.ID], Callbacks: map[string]http.Handler{"": h}}, nil
			}
			factories := []integrationruntime.Factory{
				{ChannelType: "telegram", Gateway: "telegram", Open: open},
				{ChannelType: "slackagent", Gateway: "slack", Open: open},
			}
			order := []integrationcmd.Record{first, second}
			if reverse {
				factories[0], factories[1] = factories[1], factories[0]
				order[0], order[1] = order[1], order[0]
			}
			m, err := integrationruntime.New(store, factories)
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, m.Stop(context.Background())) })
			require.NoError(t, m.Prepare(ctx))
			h := gateway(t, m)
			require.NoError(t, m.Start(ctx))
			router := channel.NewRouterWithLive(map[string]deliverycmd.Adapter{"telegram": sinks[firstID]}, m)
			for _, r := range order {
				store[r.ID] = r
				require.NoError(t, m.Apply(ctx, r.Revision))
			}
			phase(t, m, firstID, integrationcmd.Connected)
			phase(t, m, secondID, integrationcmd.Failed)
			require.Equal(t, firstID, request(h, "telegram/"+firstID).Body.String())
			require.Equal(t, 503, request(h, "telegram/"+secondID).Code)
			fail.Store(false)
			require.NoError(t, m.Apply(ctx, second.Revision))
			phase(t, m, secondID, integrationcmd.Connected)
			for _, id := range []string{firstID, secondID} {
				loc := deliverycmd.Locator{ChannelType: "telegram", IntegrationID: id, AddressKey: "10:3", SessionID: id}
				require.Equal(t, id, request(h, "telegram/"+id).Body.String())
				got, err := router.SendAgentReplyWithProviderMessageID(ctx, loc, "reply")
				require.NoError(t, err)
				require.Equal(t, id, got)
				require.NoError(t, router.SettleQuestionControls(ctx, loc, "42", "control", "chosen"))
				require.NoError(t, router.SendDraftPlain(ctx, loc, 7, "edit"))
				calls := sinks[integrationcmd.ID(id)].calls
				require.Len(t, calls, 3)
				require.Equal(t, deliverycmd.OperationClearQuestionControls, calls[1].Kind)
				require.Equal(t, 7, calls[2].DraftID)
			}
			for _, path := range []string{"telegram/bad", "slack/" + firstID, "telegram/" + firstID + "/commands", "telegram/" + firstID + "/", "telegram/" + firstID + "%2Fcommands"} {
				require.Equal(t, 404, request(h, path).Code, path)
			}
			for _, loc := range []deliverycmd.Locator{{ChannelType: "telegram"}, {ChannelType: "slackagent", IntegrationID: firstID}, {ChannelType: "telegram", IntegrationID: "unknown"}} {
				err := router.SendPlain(ctx, loc, "rejected")
				kind, ok := deliverycmd.ClassifyError(err)
				require.True(t, ok)
				require.Equal(t, deliverycmd.ErrorKindPermanent, kind)
			}
			deleted := second
			deleted.Version++
			deleted.Enabled, deleted.Deleted = false, true
			store[secondID] = deleted
			require.NoError(t, m.Apply(ctx, deleted.Revision))
			require.Equal(t, 404, request(h, "telegram/"+secondID).Code)
			require.Error(t, router.SendPlain(ctx, deliverycmd.Locator{ChannelType: "telegram", IntegrationID: secondID}, "late"))
			require.Equal(t, firstID, request(h, "telegram/"+firstID).Body.String())
			_, ok := m.Status(secondID)
			require.False(t, ok)
			second.Version = 3
			store[secondID] = second
			require.ErrorIs(t, m.Apply(ctx, second.Revision), integrationcmd.ErrConflict)
		})
	}
}

func TestLateOpenCannotOverrideDisable(t *testing.T) {
	first := record(firstID, "telegram")
	store := records{first.ID: first}
	entered, release, closed := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	f := integrationruntime.Factory{ChannelType: "telegram", Gateway: "telegram", Open: func(_ context.Context, _ integrationcmd.Record, ready <-chan struct{}) (integrationruntime.Client, error) {
		close(entered)
		<-release
		return integrationruntime.Client{Adapter: &sink{id: firstID}, Close: func() {
			select {
			case <-ready:
				t.Error("superseded activation became ready")
			default:
			}
			close(closed)
		}}, nil
	}}
	ctx := t.Context()
	m, err := integrationruntime.New(store, []integrationruntime.Factory{f})
	require.NoError(t, err)
	t.Cleanup(func() { unblock(); require.NoError(t, m.Stop(context.Background())) })
	require.NoError(t, m.Prepare(ctx))
	require.NoError(t, m.Start(ctx))
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("open did not start")
	}
	off := first
	off.Version++
	off.Enabled = false
	// The store is unavailable after the committed change.
	delete(store, off.ID)
	require.NoError(t, m.Disable(off.Revision))
	phase(t, m, firstID, integrationcmd.Disabled)
	require.Equal(t, 404, request(gateway(t, m), "telegram/"+firstID).Code)
	store[first.ID] = first
	require.ErrorIs(t, m.Apply(ctx, first.Revision), integrationcmd.ErrConflict)
	unblock()
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("late client leaked")
	}
	phase(t, m, firstID, integrationcmd.Disabled)
}

func TestSerialReplacementDrainsOldClient(t *testing.T) {
	ctx := t.Context()
	first := record(firstID, "slackagent")
	store := records{first.ID: first}
	block, entered := make(chan struct{}), make(chan struct{})
	var opened, closed atomic.Int32
	f := integrationruntime.Factory{ChannelType: first.ChannelType, Gateway: "slack", Open: func(_ context.Context, r integrationcmd.Record, _ <-chan struct{}) (integrationruntime.Client, error) {
		if opened.Add(1)-closed.Load() != 1 {
			t.Error("overlapping SDK clients")
		}
		return integrationruntime.Client{Adapter: &sink{id: firstID}, Callbacks: map[string]http.Handler{
			"events": http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				close(entered)
				<-block
				w.WriteHeader(http.StatusNoContent)
			}),
		}, Close: func() { closed.Add(1) }}, nil
	}}
	m, err := integrationruntime.New(store, []integrationruntime.Factory{f})
	require.NoError(t, err)
	var once sync.Once
	unblock := func() { once.Do(func() { close(block) }) }
	t.Cleanup(func() { unblock(); require.NoError(t, m.Stop(context.Background())) })
	require.NoError(t, m.Prepare(ctx))
	require.NoError(t, m.Start(ctx))
	phase(t, m, firstID, integrationcmd.Connected)
	h := gateway(t, m)
	done := make(chan int, 1)
	go func() { done <- request(h, "slack/"+firstID+"/events").Code }()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("callback unavailable")
	}
	first.Version++
	store[firstID] = first
	require.NoError(t, m.Apply(ctx, first.Revision))
	require.Equal(t, 503, request(h, "slack/"+firstID+"/events").Code)
	require.EqualValues(t, 1, opened.Load())
	unblock()
	require.Equal(t, 204, <-done)
	phase(t, m, firstID, integrationcmd.Connected)
	require.EqualValues(t, 2, opened.Load())
	require.EqualValues(t, 1, closed.Load())
}

func TestExitedReceiverClosesBothDirections(t *testing.T) {
	first := record(firstID, "telegram")
	done := make(chan struct{})
	f := integrationruntime.Factory{ChannelType: "telegram", Gateway: "telegram", Open: func(context.Context, integrationcmd.Record, <-chan struct{}) (integrationruntime.Client, error) {
		return integrationruntime.Client{Adapter: &sink{id: firstID}, Done: done}, nil
	}}
	m, err := integrationruntime.New(records{first.ID: first}, []integrationruntime.Factory{f})
	require.NoError(t, err)
	require.NoError(t, m.Prepare(t.Context()))
	require.NoError(t, m.Start(t.Context()))
	t.Cleanup(func() { require.NoError(t, m.Stop(context.Background())) })
	phase(t, m, firstID, integrationcmd.Connected)
	close(done)
	phase(t, m, firstID, integrationcmd.Failed)
	status, _ := m.Status(firstID)
	require.Equal(t, "receiver", status.FailureCode)
	require.Equal(t, http.StatusServiceUnavailable, request(gateway(t, m), "telegram/"+firstID).Code)
	_, err = m.Deliver(t.Context(), deliverycmd.Locator{ChannelType: first.ChannelType, IntegrationID: firstID}, deliverycmd.Operation{Kind: deliverycmd.OperationPlain})
	require.Error(t, err)
}

func (records) OriginalRoutes(context.Context) ([]integrationcmd.OriginalRoute, error) {
	return nil, nil
}
func (records) ConfirmCallback(context.Context, integrationcmd.ID, string) error {
	return integrationcmd.ErrConflict
}

type routedRecords struct {
	records
	retired map[string]bool
}

func (r routedRecords) OriginalRoutes(context.Context) ([]integrationcmd.OriginalRoute, error) {
	return []integrationcmd.OriginalRoute{{ChannelType: "slackagent", ID: firstID}}, nil
}
func (r routedRecords) ConfirmCallback(_ context.Context, id integrationcmd.ID, key string) error {
	if id != firstID {
		return integrationcmd.ErrConflict
	}
	r.retired[key] = true
	return nil
}

func TestPreviousCallbacksRetireSeparatelyAndOnlyForOrigin(t *testing.T) {
	ctx := t.Context()
	db := routedRecords{records: records{firstID: record(firstID, "slackagent"), secondID: record(secondID, "slackagent")}, retired: map[string]bool{}}
	startup := make(chan integrationcmd.ID, 4)
	sessions := make(chan integrationcmd.ID, 1)
	f := integrationruntime.Factory{ChannelType: "slackagent", Gateway: "slack", PreviousEndpoints: map[string]string{"commands": "commands", "events": "events"},
		Open: func(_ context.Context, r integrationcmd.Record, _ <-chan struct{}) (integrationruntime.Client, error) {
			h := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(r.ID)) })
			return integrationruntime.Client{Adapter: &sink{id: string(r.ID)}, Callbacks: map[string]http.Handler{"commands": h, "events": h},
				OnStartup:    func(context.Context) { startup <- r.ID },
				CloseSession: func(context.Context, deliverycmd.Locator) error { sessions <- r.ID; return nil },
			}, nil
		}}
	m, err := integrationruntime.New(db, []integrationruntime.Factory{f})
	require.NoError(t, err)
	require.NoError(t, m.Prepare(ctx))
	require.NoError(t, m.Start(ctx))
	defer func() { _ = m.Stop(ctx) }()
	phase(t, m, firstID, integrationcmd.Connected)
	phase(t, m, secondID, integrationcmd.Connected)
	require.Eventually(t, func() bool { return len(startup) == 2 }, time.Second, time.Millisecond)
	require.NotEqual(t, <-startup, <-startup)
	require.NoError(t, m.CloseSession(ctx, deliverycmd.Locator{ChannelType: "slackagent", IntegrationID: secondID}))
	require.Equal(t, integrationcmd.ID(secondID), <-sessions)
	h := gateway(t, m)
	require.Equal(t, secondID, request(h, "slack/"+secondID+"/events").Body.String())
	require.Equal(t, firstID, request(h, "slack/events").Body.String())
	require.Empty(t, db.retired)
	require.Equal(t, 200, request(h, "slack/"+firstID+"/events").Code)
	require.Equal(t, 404, request(h, "slack/events").Code)
	require.Equal(t, firstID, request(h, "slack/commands").Body.String())
	require.Equal(t, 200, request(h, "slack/"+firstID+"/commands").Code)
	require.Equal(t, 404, request(h, "slack/commands").Code)
	require.Equal(t, map[string]bool{"events": true, "commands": true}, db.retired)
}
