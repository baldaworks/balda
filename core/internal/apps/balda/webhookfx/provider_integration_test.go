//go:build integration

package webhookfx

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	webhookapi "github.com/baldaworks/balda/api/webhook"
	"github.com/baldaworks/balda/core/internal/apps/balda/actors"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliverycmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/envelopetarget"
	"github.com/baldaworks/balda/core/internal/apps/balda/jobexec"
	"github.com/baldaworks/balda/core/internal/apps/balda/state"
	"github.com/baldaworks/balda/core/internal/apps/balda/statetest"
	"github.com/baldaworks/balda/core/internal/apps/balda/turncmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/webhookapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/webhookbackofficeapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/webhookcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/webhookmanagement"
	"github.com/baldaworks/balda/core/internal/apps/balda/webhookroutecmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/webhookroutefx"
	"github.com/baldaworks/go-actorlayer"
	actortransport "github.com/baldaworks/go-actorlayer/transport"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

type webhookTurns struct{ turns []turncmd.SessionTurnPayload }

func (d *webhookTurns) Dispatch(_ context.Context, env actorlayer.Envelope) (*actortransport.DispatchReceipt, error) {
	var turn turncmd.SessionTurnPayload
	if err := actorlayer.UnmarshalPayload(env.Payload, &turn); err != nil {
		return nil, err
	}
	d.turns = append(d.turns, turn)
	return &actortransport.DispatchReceipt{MsgID: env.ID}, nil
}

func TestWebhookProviderSurvivesRestartAndRouteEdit(t *testing.T) {
	ctx := t.Context()
	path := statetest.SeedSQLite(t, filepath.Join(t.TempDir(), "webhook.db"))
	dispatch := &webhookTurns{}
	jobs := actors.NewJobActorExecutor(jobexec.New(nil, dispatch))
	failPublish := true
	publisher := webhookapp.JobPublisherFunc(func(ctx context.Context, payload turncmd.SessionTurnPayload, route, request string) (*actortransport.DispatchReceipt, string, error) {
		if failPublish {
			failPublish = false
			return nil, "", errors.New("temporary publication failure")
		}
		env, id, err := turncmd.WebhookJobEnvelope(payload, route, request)
		if err != nil {
			return nil, "", err
		}
		if err := jobs.Handle(ctx, env); err != nil {
			return nil, "", err
		}
		return &actortransport.DispatchReceipt{MsgID: id, Stream: "jobs", Sequence: 1}, id, nil
	})
	report := deliverycmd.Locator{SessionID: "tg-report", ChannelType: "telegram", AddressKey: "10:42", AddressJSON: `{"chat_id":10,"topic_id":42}`}
	resolutions := 0
	resolver := webhookapp.TargetResolverFunc(func(context.Context, envelopetarget.Target) (envelopetarget.Resolved, error) {
		resolutions++
		return envelopetarget.Resolved{Locator: report}, nil
	})
	open := func() (state.Provider, *webhookapp.Ingress, *webhookbackofficeapp.Operations) {
		t.Helper()
		db, err := state.NewSQLiteProvider(ctx, path)
		require.NoError(t, err)
		service := webhookapp.NewService(resolver, db.WebhookAdmissions(), publisher)
		ingress, err := newIngress(ingressParams{Provider: db, Service: service})
		require.NoError(t, err)
		management := webhookmanagement.New(webhookroutefx.NewStore(db))
		return db, ingress, webhookbackofficeapp.New(management, ingress, db.WebhookAdmissions())
	}
	db, ingress, ops := open()
	t.Cleanup(func() { _ = db.Close() })
	digest := strings.Repeat("a", 64)
	require.NoError(t, db.Users().CreateServiceAccount(ctx, "webhook-test", usercmd.RoleAdministrator, digest))
	auth := webhookroutecmd.Authority{UserID: usercmd.ServiceAccountActorID("webhook-test"), ServiceAccountDigest: digest, At: time.Now().UTC()}
	def := webhookroutecmd.Definition{Name: "orders", ProviderID: "alpha", PromptTemplate: "{{.RawBody}}",
		ReportTo: "alerts", DedupeSource: webhookroutecmd.DedupeSourceRequestID}
	created, err := ops.Create(ctx, webhookroutecmd.Create{Definition: def, Authority: auth})
	require.NoError(t, err)
	req := webhookcmd.Inbound{RequestID: "first", Path: "/webhooks/orders", Method: http.MethodPost,
		RawBody: `{"provider_id":"forged"}`, Headers: map[string]string{webhookroutecmd.ManagedSecretHeader: created.Secret, "X-Provider-ID": "forged"}}
	external := func() (webhookapi.Result, error) {
		t.Helper()
		prepared, err := ingress.PrepareExternal(ctx, req.Path, req.Headers)
		require.NoError(t, err)
		return ingress.Admit(ctx, prepared, req)
	}
	_, err = external()
	require.True(t, webhookapi.IsDispatchFailed(err), "unexpected admission error: %v", err)
	pending, found, err := db.WebhookAdmissions().Get(ctx, def.Name, "webhook:orders:first")
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, "alpha", pending.ProviderID)
	require.Empty(t, pending.MessageID)
	def.ProviderID = "beta"
	updated, err := ops.Update(ctx, webhookroutecmd.Update{Name: def.Name, ExpectedVersion: created.Item.Version,
		ProviderSpecified: true, Definition: def, Authority: auth})
	require.NoError(t, err)
	require.NoError(t, db.Close())
	db, ingress, ops = open()

	// Only the original accepted work may be published on either retry.
	for range 2 {
		retry, err := external()
		require.NoError(t, err)
		require.True(t, retry.Duplicate)
		require.Equal(t, pending.JobID, retry.JobID)
	}
	require.Equal(t, 1, resolutions)
	require.Len(t, dispatch.turns, 1)
	require.Equal(t, pending.SessionID, dispatch.turns[0].Locator.SessionID)
	req.RequestID = "second"
	_, err = external()
	require.NoError(t, err)
	_, err = ops.TestPost(ctx, webhookroutecmd.TestPost{Name: def.Name, ExpectedVersion: updated.Version,
		RequestKey: uuid.NewString(), Body: req.RawBody, Authority: auth})
	require.NoError(t, err)
	def.ProviderID = ""
	_, err = ops.Update(ctx, webhookroutecmd.Update{Name: def.Name, ExpectedVersion: updated.Version,
		ProviderSpecified: true, Definition: def, Authority: auth})
	require.NoError(t, err)
	req.RequestID = "third"
	_, err = external()
	require.NoError(t, err)

	want := []string{"alpha", "beta", "beta", ""}
	require.Len(t, dispatch.turns, len(want))
	sessions := make(map[string]bool)
	for i, turn := range dispatch.turns {
		require.Equal(t, want[i], turn.ProviderID)
		require.Equal(t, turncmd.SourceWebhook, turn.Source)
		require.True(t, turncmd.IsPrivateRun(turn.Source, turn.Locator.SessionID))
		require.False(t, sessions[turn.Locator.SessionID])
		sessions[turn.Locator.SessionID] = true
		require.Equal(t, req.RawBody, turn.Text)
		require.True(t, turn.Deliver)
		require.Equal(t, &report, turn.ReportTo)
	}
}
