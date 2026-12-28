//go:build integration

package balda

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/channel"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliverycmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliveryfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliveryworkflow"
	"github.com/baldaworks/balda/core/internal/apps/balda/httpfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/integrationcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/integrationruntime"
	"github.com/baldaworks/balda/core/internal/apps/balda/integrations"
	"github.com/baldaworks/balda/core/internal/apps/balda/secrets"
	"github.com/baldaworks/balda/core/internal/apps/balda/state"
	"github.com/baldaworks/balda/core/internal/apps/balda/statetest"
	"github.com/baldaworks/go-actorlayer"
	"github.com/google/uuid"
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
	p, err := state.NewSQLiteProvider(ctx, statetest.SeedSQLite(t, filepath.Join(t.TempDir(), "integration.db")))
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
		fx.Provide(func() state.Provider { return p }),
		fx.Populate(&live, &router, &lifecycle))
	require.NoError(t, app.Err())
	require.NoError(t, live.Configure(transportFactories{factory}))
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

func TestManagedFactoriesUseOnlyActiveRevisionCredentials(t *testing.T) {
	ctx := t.Context()
	provider, err := state.NewSQLiteProvider(ctx, statetest.SeedSQLite(t, filepath.Join(t.TempDir(), "clients.db")))
	require.NoError(t, err)
	t.Cleanup(func() { _ = provider.Close() })
	root, err := secrets.NewRoot(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	require.NoError(t, err)
	protector, err := newIntegrationCredentials(root)
	require.NoError(t, err)
	p := transportParams{Provider: provider, Credentials: protector, HTTP: ResolvedHTTPConfig{BaseURL: "https://example.test", BasePath: "/base"}}
	record := func(channel string, purposes ...string) integrationcmd.Record {
		t.Helper()
		r := integrationcmd.Record{Revision: integrationcmd.Revision{ID: integrationcmd.ID(uuid.NewString()), Version: 1}, Enabled: true,
			ChannelType: channel, DisplayName: channel, AccountKey: "fixture", SettingsJSON: "{}"}
		var frames []integrationcmd.ProtectedCredential
		for _, purpose := range purposes {
			frame, err := protector.Protect(r.ID, purpose, []byte(channel+"-"+purpose))
			require.NoError(t, err)
			frames = append(frames, frame)
		}
		require.NoError(t, provider.Integrations().Create(ctx, r, frames))
		return r
	}
	tg := record("telegram", "token", "auth_token")
	bot, err := p.telegram(ctx, tg)
	require.NoError(t, err)
	require.NotNil(t, bot.OnStartup)
	require.Equal(t, "telegram-token", bot.Token)
	require.Equal(t, "telegram-auth_token", bot.Secret)
	require.Equal(t, "https://example.test/base/gateway/telegram/"+string(tg.ID), bot.CallbackURL)
	app, err := p.slack(ctx, record("slackagent", "bot_token", "signing_secret"))
	require.NoError(t, err)
	require.NotNil(t, app.OnStartup)
	require.Equal(t, "slackagent-signing_secret", app.SigningSecret)
	mm := record("mattermost", "token", "commands_token")
	socket, err := p.mattermost(ctx, mm)
	require.NoError(t, err)
	require.NotNil(t, socket.OnStartup)
	require.Equal(t, "mattermost-token", socket.Token)
	require.Equal(t, "mattermost-commands_token", socket.CommandsToken)
	zu := record("zulip", "api_key", "webhook_token")
	realm, err := p.zulip(ctx, zu)
	require.NoError(t, err)
	require.NotNil(t, realm.OnStartup)
	require.Equal(t, "zulip-api_key", realm.APIKey)
	require.Equal(t, "zulip-webhook_token", realm.WebhookToken)
	for _, r := range []integrationcmd.Record{tg, mm, zu} {
		_, err := provider.Integrations().SetEnabled(ctx, integrationcmd.SetEnabled{Expected: r.Revision})
		require.NoError(t, err)
		values, err := p.secrets(ctx, r)
		require.ErrorIs(t, err, integrationcmd.ErrUnavailable)
		require.Nil(t, values)
	}
}
