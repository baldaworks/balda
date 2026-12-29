//go:build integration

package telegramfx

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/baldaworks/balda/core/internal/apps/balda/auth"
	"net/http"
	"net/http/httptest"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/channel/telegram"
	"github.com/baldaworks/balda/core/internal/apps/balda/integrationcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/integrationruntime"
	"github.com/baldaworks/balda/core/internal/apps/balda/tgbotkit"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
	"github.com/tgbotkit/client"
	"github.com/tgbotkit/runtime/events"
)

const pollSettings = `{"mode":"polling"}`
const testBotUpdate = `{"update_id":41,"message":{"message_id":5,"date":1713221000,"from":{"id":17,"first_name":"U","is_bot":false},"chat":{"id":17,"type":"private"},"message_thread_id":9,"text":"hello"}}`

type botFixture struct {
	id                                           int64
	mu                                           sync.Mutex
	url                                          string
	set, deleted, polls                          int
	rejected, invalid, pending, overlap, dropped bool
	offset                                       atomic.Int64
	received                                     chan telegram.MessageContext
}

func (b *botFixture) Load(context.Context) (int, error) { return int(b.offset.Load()), nil }
func (b *botFixture) Save(_ context.Context, offset int) error {
	b.offset.Store(int64(offset))
	return nil
}

func (b *botFixture) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	var body struct {
		URL    string `json:"url"`
		Offset int    `json:"offset"`
		Drop   bool   `json:"drop_pending_updates"`
		Secret string `json:"secret_token"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	b.mu.Lock()
	defer b.mu.Unlock()
	if body.Drop {
		b.dropped = true
	}
	switch strings.ToLower(path.Base(r.URL.Path)) {
	case "getme":
		if b.invalid {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = fmt.Fprint(w, `{"ok":false,"error_code":401,"description":"invalid"}`)
			return
		}
		_, _ = fmt.Fprintf(w, `{"ok":true,"result":{"id":%d,"is_bot":true,"first_name":"fixture","username":"testbot"}}`, b.id)
	case "getwebhookinfo":
		_, _ = fmt.Fprintf(w, `{"ok":true,"result":{"url":%q,"has_custom_certificate":false,"pending_update_count":1}}`, b.url)
	case "setwebhook":
		b.set++
		if b.rejected || body.Secret != "testsecret" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = fmt.Fprint(w, `{"ok":false,"error_code":400,"description":"rejected"}`)
			return
		}
		b.url = body.URL
		_, _ = fmt.Fprint(w, `{"ok":true,"result":true}`)
	case "deletewebhook":
		b.deleted++
		b.url = ""
		_, _ = fmt.Fprint(w, `{"ok":true,"result":true}`)
	case "getupdates":
		b.polls++
		if b.url != "" {
			b.overlap = true
		}
		if b.pending && body.Offset <= 41 {
			_, _ = fmt.Fprintf(w, `{"ok":true,"result":[%s]}`, testBotUpdate)
		} else {
			_, _ = fmt.Fprint(w, `{"ok":true,"result":[]}`)
		}
	default:
		http.NotFound(w, r)
	}
}

func (b *botFixture) setup(t *testing.T, id integrationcmd.ID) (Connection, integrationcmd.Record) {
	t.Helper()
	b.received = make(chan telegram.MessageContext, 10)
	server := httptest.NewServer(b)
	t.Cleanup(server.Close)
	api, err := client.NewClientWithResponses(server.URL)
	require.NoError(t, err)
	c := Connection{Token: "synthetic", Secret: "testsecret", CallbackURL: "https://example.test/gateway/telegram/" + string(id), Offsets: b, API: api, Logger: zerolog.Nop(),
		Register: func(reg tgbotkit.Registry, a *telegram.Adapter, _ telegram.BotIdentity) error {
			reg.OnMessage(func(_ context.Context, event *events.MessageEvent) error {
				if msg, ok := a.MessageContextFromEvent(event); ok {
					b.received <- msg
				}
				return nil
			})
			return nil
		}}
	rec := integrationcmd.Record{Revision: integrationcmd.Revision{ID: id, Version: 1}, ChannelType: "telegram", AccountKey: fmt.Sprint(b.id), SettingsJSON: `{"mode":"webhook"}`, Enabled: true}
	return c, rec
}

func openTestBot(t *testing.T, c Connection, r integrationcmd.Record) integrationruntime.Client {
	t.Helper()
	ready := make(chan struct{})
	f := ManagedFactory(func(context.Context, integrationcmd.Record) (Connection, error) { return c, nil })
	live, err := f.Open(t.Context(), r, ready)
	require.NoError(t, err)
	close(ready)
	live.Close = sync.OnceFunc(live.Close)
	t.Cleanup(live.Close)
	return live
}

func TestManagedTelegramReceiversAndModeChange(t *testing.T) {
	a, b := &botFixture{id: 11}, &botFixture{id: 22, pending: true}
	ca, ra := a.setup(t, "02c6074d-6a2e-4ade-afd1-52ce2d229ed0")
	cb, rb := b.setup(t, "999263c9-9b22-410b-b02c-b66159780d50")
	rb.SettingsJSON = pollSettings
	cb.CallbackURL = "" // Polling must work without a public origin.
	channels := auth.NewBindingChannels(nil)
	ca.Channels, cb.Channels = channels, channels
	first := openTestBot(t, ca, ra)
	second := openTestBot(t, cb, rb)
	require.Len(t, channels.List(), 2)
	info, ok := channels.Get(string(ra.ID))
	require.True(t, ok)
	require.Equal(t, "11", info.Integration.Key)
	_, ok = channels.Get("telegram")
	require.False(t, ok)
	require.Empty(t, second.Callbacks)
	post := func(secret string) int {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, ca.CallbackURL, strings.NewReader(testBotUpdate))
		req.Header.Set("X-Telegram-Bot-Api-Secret-Token", secret)
		first.Callbacks[""].ServeHTTP(w, req)
		return w.Code
	}
	require.Equal(t, http.StatusUnauthorized, post("wrong"))
	require.Equal(t, http.StatusOK, post(ca.Secret))
	receive := func(b *botFixture, id integrationcmd.ID) {
		t.Helper()
		select {
		case msg := <-b.received:
			require.Equal(t, string(id), msg.Locator.IntegrationID)
			require.Equal(t, 9, msg.TopicID)
		case <-time.After(5 * time.Second):
			t.Fatal("no Telegram update")
		}
	}
	receive(a, ra.ID)
	receive(b, rb.ID)
	require.Eventually(t, func() bool { return b.offset.Load() == 42 }, 5*time.Second, 10*time.Millisecond)
	require.Zero(t, a.offset.Load())
	first.Close()
	_, ok = channels.Get(string(ra.ID))
	require.False(t, ok)
	require.Len(t, channels.List(), 1)
	a.mu.Lock()
	a.pending = true
	a.mu.Unlock()
	ra.SettingsJSON = pollSettings
	polling := openTestBot(t, ca, ra)
	receive(a, ra.ID)
	require.Eventually(t, func() bool { return a.offset.Load() == 42 }, 5*time.Second, 10*time.Millisecond)
	polling.Close()
	// Reopen the same polling connection. The mock still has the previous
	// update and will return it again if recovery starts at offset zero.
	a.mu.Lock()
	previousPolls := a.polls
	a.mu.Unlock()
	resumed := openTestBot(t, ca, ra)
	require.Eventually(t, func() bool { a.mu.Lock(); defer a.mu.Unlock(); return a.polls > previousPolls }, 5*time.Second, 10*time.Millisecond)
	resumed.Close()
	require.Empty(t, a.received)
	ra.SettingsJSON = `{"mode":"webhook"}`
	restarted := openTestBot(t, ca, ra)
	restarted.Close()
	second.Close()
	a.mu.Lock()
	defer a.mu.Unlock()
	require.Equal(t, ca.CallbackURL, a.url)
	require.Equal(t, 2, a.set)
	require.Equal(t, 1, a.deleted)
	require.Positive(t, a.polls)
	require.False(t, a.dropped || a.overlap)
	require.EqualValues(t, 42, a.offset.Load())
}

func TestManagedTelegramIdentityAndRegistrationAreDistinct(t *testing.T) {
	b := &botFixture{id: 11}
	c, r := b.setup(t, "02c6074d-6a2e-4ade-afd1-52ce2d229ed0")
	open := func() error {
		t.Helper()
		live, err := c.open(t.Context(), r, make(chan struct{}))
		if live.Close != nil {
			live.Close()
		}
		return err
	}
	b.invalid = true
	require.ErrorIs(t, open(), integrationcmd.ErrIdentity)
	b.invalid = false
	r.AccountKey = ""
	c.Confirm = func(_ context.Context, id telegram.BotIdentity) error {
		if id.ID != 11 {
			t.Fatalf("wrong identity = %d", id.ID)
		}
		return integrationcmd.ErrConflict
	}
	require.ErrorIs(t, open(), integrationcmd.ErrConflict)
	require.Zero(t, b.set)
	r.AccountKey = "wrong"
	require.ErrorIs(t, open(), integrationcmd.ErrIdentity)
	r.AccountKey = "11"
	b.rejected = true
	me, err := telegram.VerifyBot(t.Context(), c.API)
	require.NoError(t, err)
	require.EqualValues(t, 11, me.ID)
	require.Zero(t, b.set)
	require.ErrorIs(t, open(), integrationcmd.ErrRegistration)
	b.rejected = false
	b.url = "https://foreign.example/receiver"
	r.SettingsJSON = pollSettings
	require.ErrorIs(t, open(), integrationcmd.ErrRegistration)
	require.Zero(t, b.deleted)
	require.Zero(t, b.polls)
	c.PreviousURL = b.url
	live := openTestBot(t, c, r)
	live.Close()
	b.mu.Lock()
	defer b.mu.Unlock()
	require.Equal(t, 1, b.deleted)
	require.False(t, b.dropped)
}
