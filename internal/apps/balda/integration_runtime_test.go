package balda

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/baldaworks/balda/internal/apps/balda/channel"
	"github.com/baldaworks/balda/internal/apps/balda/deliverycmd"
	"github.com/baldaworks/balda/internal/apps/balda/deliveryfx"
	"github.com/baldaworks/balda/internal/apps/balda/deliveryworkflow"
	"github.com/baldaworks/balda/internal/apps/balda/httpfx"
	"github.com/baldaworks/balda/internal/apps/balda/integrationcmd"
	"github.com/baldaworks/balda/internal/apps/balda/integrationruntime"
	"github.com/baldaworks/balda/internal/apps/balda/integrations"
	"github.com/baldaworks/balda/internal/apps/balda/state"
	"github.com/baldaworks/go-actorlayer"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
)

type integrationTestDelivery struct{ calls atomic.Int32 }

func (d *integrationTestDelivery) Deliver(_ context.Context, loc deliverycmd.Locator, _ deliverycmd.Operation) (deliverycmd.Result, error) {
	d.calls.Add(1)
	return deliverycmd.Result{ProviderMessageID: loc.IntegrationID}, nil
}

func TestManagedTransportRecoveryAndLiveDispatch(t *testing.T) {
	ctx := t.Context()
	p, err := state.NewSQLiteProvider(ctx, filepath.Join(t.TempDir(), "integration.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = p.Close() })
	const id = "02c6074d-6a2e-4ade-afd1-52ce2d229ed0"
	rec := integrationcmd.Record{Revision: integrationcmd.Revision{ID: id, Version: 1}, ChannelType: "telegram", AccountKey: "11", DisplayName: "Bot", SettingsJSON: "{}", Enabled: true}
	require.NoError(t, p.Integrations().Create(ctx, rec, nil))
	sink := &integrationTestDelivery{}
	factory := integrationruntime.Factory{ChannelType: "telegram", Gateway: "telegram", Open: func(_ context.Context, r integrationcmd.Record, _ <-chan struct{}) (integrationruntime.Client, error) {
		return integrationruntime.Client{Adapter: sink, Callbacks: map[string]http.Handler{"": http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(r.ID)) })}}, nil
	}}
	var live *integrationruntime.Manager
	var router *channel.Router
	var lifecycle *integrations.Lifecycle
	app := fx.New(fx.NopLogger, managedTransportModule, deliveryfx.Module,
		fx.Provide(func() state.Provider { return p }, fx.Annotate(func() integrationruntime.Factory { return factory }, fx.ResultTags(`group:"balda_integration_factories"`))),
		fx.Populate(&live, &router, &lifecycle))
	require.NoError(t, app.Err())
	stages := applicationLifecycleStages(applicationLifecycleParams{Managed: live}, &telegramLifecycle{})
	var names []string
	for _, s := range stages {
		names = append(names, s.name)
	}
	preparation := slices.Index(names, "integration routing")
	start := slices.Index(names, "managed transports")
	require.GreaterOrEqual(t, preparation, 0)
	require.Less(t, preparation, slices.Index(names, "command ingress outbox"))
	require.Greater(t, start, slices.Index(names, sharedHTTPIngressStage))
	require.NoError(t, stages[preparation].start(ctx))
	t.Cleanup(func() { require.NoError(t, stages[start].stop(context.Background())) })
	registry, err := httpfx.NewRegistry("/test")
	require.NoError(t, err)
	require.NoError(t, registry.SetGateway("transports", live))
	handler := registry.Handler()
	loc := deliverycmd.Locator{IntegrationID: id, ChannelType: "telegram", AddressKey: "1:2", AddressJSON: `{"chat_id":1,"topic_id":2}`, SessionID: "session"}
	env, err := deliverycmd.PlainEnvelopeWithSettlement("", actorlayer.SystemAddress("recovery"), loc, deliverycmd.SettlementOutbox, "delayed", "retry")
	require.NoError(t, err)
	var payload deliverycmd.Payload
	require.NoError(t, actorlayer.UnmarshalPayload(env.Payload, &payload))
	work := deliveryworkflow.New(deliveryfx.NewChannelDispatcher(router), p.Jobs(), nil, nil, nil, zerolog.Nop())
	err = work.Handle(ctx, env, payload)
	require.Equal(t, actorlayer.ErrorKindExternalDelivery, actorlayer.ClassifyError(err), "%v", err)
	require.Zero(t, sink.calls.Load())
	require.NoError(t, stages[start].start(ctx))
	require.Eventually(t, func() bool { s, ok := live.Status(id); return ok && s.Phase == integrationcmd.Connected }, 5*time.Second, time.Millisecond)
	request := func() *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/test/gateway/telegram/"+id, nil))
		return w
	}
	require.Equal(t, id, request().Body.String())
	require.NoError(t, work.Handle(ctx, env, payload))
	require.NoError(t, work.Handle(ctx, env, payload))
	require.EqualValues(t, 1, sink.calls.Load())
	off, err := lifecycle.SetEnabled(ctx, integrationcmd.SetEnabled{Expected: rec.Revision})
	require.NoError(t, err)
	require.EqualValues(t, 2, off.Version)
	require.Equal(t, http.StatusNotFound, request().Code)
	require.Error(t, router.SendPlain(ctx, loc, "disabled"))
	require.ErrorIs(t, lifecycle.Retry(ctx, integrationcmd.Retry{Expected: rec.Revision}), integrationcmd.ErrConflict)
	require.EqualValues(t, 1, sink.calls.Load())
}
