//go:build integration

package webhook

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	webhookapi "github.com/baldaworks/balda/api/webhook"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliverycmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/state"
	"github.com/baldaworks/balda/core/internal/apps/balda/statetest"
	"github.com/baldaworks/balda/core/internal/apps/balda/turncmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/webhookapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/webhookcmd"
	gateway "github.com/baldaworks/balda/gateway/webhook"
	actortransport "github.com/baldaworks/go-actorlayer/transport"
	"github.com/rs/zerolog"
)

type historyAcceptor struct {
	store      state.WebhookAdmissionStore
	jobs       state.JobStore
	last       webhookcmd.Request
	created    int
	firstJobID string
}

func (a *historyAcceptor) Accept(ctx context.Context, req webhookcmd.Request) (webhookapi.Result, error) {
	a.last = req
	admission := webhookcmd.Admission{RouteName: req.RouteName, DedupeKey: req.DedupeKey,
		RequestID: req.RequestID, Prompt: req.Prompt, RawBody: &req.RawBody,
		Source: webhookcmd.SourceExternal, JobID: "webhook-" + req.RequestID,
		SessionID: "wh-" + req.RequestID, CreatedAt: time.Now().UTC()}
	selected, created, err := a.store.Create(ctx, admission)
	if err != nil {
		return webhookapi.Result{}, err
	}
	if created {
		a.created++
		if a.firstJobID == "" {
			a.firstJobID = selected.JobID
		}
		if _, err := a.jobs.CreateJob(ctx, state.JobRecord{ID: selected.JobID,
			SessionID: selected.SessionID, Objective: selected.Prompt,
			Status: state.JobStatusCreated, PrivateRunKind: state.PrivateRunKindWebhook}); err != nil {
			return webhookapi.Result{}, err
		}
	}
	return webhookapi.Result{RequestID: selected.RequestID, JobID: selected.JobID,
		MessageID: "msg-1", Duplicate: !created}, nil
}

func TestReceiver_AuthRequestIDCannotEnterHistory(t *testing.T) {
	provider, err := state.NewSQLiteProvider(t.Context(), statetest.TempSQLite(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = provider.Close() })
	const secret = "confidential-route-secret"
	acceptor := &historyAcceptor{store: provider.WebhookAdmissions(), jobs: provider.Jobs()}
	configured := webhookapp.ConfiguredRoute{Name: "event",
		PromptTemplate: "request={{.RequestID}}", AuthType: "header",
		AuthHeader: "X-Request-Id", AuthValue: secret}
	ingress, err := webhookapp.NewIngress("", []webhookapp.ConfiguredRoute{configured}, nil, acceptor)
	if err != nil {
		t.Fatal(err)
	}
	receiver, err := NewReceiver(Config{Enabled: true, ListenAddr: "127.0.0.1:0",
		Routes: map[string]RouteConfig{"event": {PromptTemplate: configured.PromptTemplate,
			Auth: RouteAuthConfig{Type: "header", Header: "X-Request-Id", Value: secret}}}},
		ingress, zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/webhooks/event", strings.NewReader("ordinary input"))
	request.Header.Set("X-Request-Id", secret)
	response := httptest.NewRecorder()
	receiver.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusAccepted || strings.Contains(response.Body.String(), secret) ||
		strings.Contains(acceptor.last.RequestID, secret) || strings.Contains(acceptor.last.Prompt, secret) {
		t.Fatalf("credential entered response/admission: status=%d response=%q input=%+v",
			response.Code, response.Body.String(), acceptor.last)
	}
	firstRequestID := acceptor.last.RequestID
	firstDedupeKey := acceptor.last.DedupeKey
	retry := httptest.NewRequest(http.MethodPost, "/webhooks/event", strings.NewReader("ordinary input"))
	retry.Header.Set("X-Request-Id", secret)
	retryResponse := httptest.NewRecorder()
	receiver.Handler().ServeHTTP(retryResponse, retry)
	if retryResponse.Code != http.StatusAccepted || !strings.Contains(retryResponse.Body.String(), `"duplicate":true`) ||
		strings.Contains(retryResponse.Body.String(), secret) || acceptor.last.RequestID == firstRequestID ||
		acceptor.last.DedupeKey != firstDedupeKey || strings.Contains(firstDedupeKey, secret) || acceptor.created != 1 {
		t.Fatalf("retry created another job or exposed credential: first=%q retry=%q acceptor=%+v",
			response.Body.String(), retryResponse.Body.String(), acceptor)
	}
	history, found, err := provider.WebhookAdmissions().GetHistory(t.Context(), "event", acceptor.firstJobID)
	if err != nil || !found || history.RawBody == nil || *history.RawBody != "ordinary input" {
		t.Fatalf("history = %+v found=%t err=%v", history, found, err)
	}
	list, err := provider.WebhookAdmissions().ListHistory(t.Context(), "event", time.Time{}, "", 10)
	if err != nil || len(list) != 1 {
		t.Fatalf("retry history = %+v err=%v", list, err)
	}
	if job, found, err := provider.Jobs().GetJob(t.Context(), acceptor.firstJobID); err != nil || !found || job.ID != acceptor.firstJobID {
		t.Fatalf("retry job = %+v found=%t err=%v", job, found, err)
	}
	encoded, err := json.Marshal(history)
	if err != nil || strings.Contains(string(encoded), secret) || strings.Contains(string(encoded), "RequestID") ||
		strings.Contains(string(encoded), "Prompt") {
		t.Fatalf("history exposed credential or legacy fields: %s err=%v", encoded, err)
	}
	denied := httptest.NewRequest(http.MethodPost, "/webhooks/event", strings.NewReader("ordinary input"))
	denied.Header.Set("X-Request-Id", "wrong-credential")
	deniedResponse := httptest.NewRecorder()
	receiver.Handler().ServeHTTP(deniedResponse, denied)
	if deniedResponse.Code != http.StatusUnauthorized || strings.Contains(deniedResponse.Body.String(), "wrong-credential") {
		t.Fatalf("auth rejection reflected credential: status=%d body=%q", deniedResponse.Code, deniedResponse.Body.String())
	}
}

func TestReceiver_LegacyCredentialDedupePreservesDeliveredAdmission(t *testing.T) {
	provider, err := state.NewSQLiteProvider(t.Context(), statetest.TempSQLite(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = provider.Close() })
	const secret = "pre-upgrade-credential"
	const routeName = "event"
	const jobID = "webhook-legacy"
	legacyKey := "webhook:" + routeName + ":" + secret
	legacy := webhookcmd.Admission{RouteName: routeName, DedupeKey: legacyKey,
		RequestID: secret, Prompt: "legacy request=" + secret, JobID: jobID,
		SessionID: "wh-legacy", CreatedAt: time.Now().UTC()}
	if _, created, err := provider.WebhookAdmissions().Create(t.Context(), legacy); err != nil || !created {
		t.Fatalf("seed admission: created=%t err=%v", created, err)
	}
	if _, err := provider.WebhookAdmissions().RecordReceipt(t.Context(), routeName, legacyKey,
		webhookcmd.Receipt{MessageID: "original-receipt", Stream: "balda.cmd.job", Sequence: 7}); err != nil {
		t.Fatalf("seed receipt: %v", err)
	}
	if created, err := provider.Jobs().CreateJob(t.Context(), state.JobRecord{ID: jobID,
		SessionID: legacy.SessionID, Objective: legacy.Prompt, Status: state.JobStatusCompleted,
		PrivateRunKind: state.PrivateRunKindWebhook}); err != nil || !created {
		t.Fatalf("seed job: created=%t err=%v", created, err)
	}
	if _, created, err := provider.Jobs().ReserveDelivery(t.Context(), state.DeliveryRecord{
		ID: "legacy-delivery", DeliveryKey: jobID + ":delivery:final", JobID: jobID,
		SessionID: legacy.SessionID, Channel: "telegram", AddressKey: "123:0",
		Kind: "delivery", Payload: "report sent", PayloadHash: "report-hash",
	}); err != nil || !created {
		t.Fatalf("seed delivery: created=%t err=%v", created, err)
	}
	published := 0
	publisher := webhookapp.JobPublisherFunc(func(_ context.Context, _ turncmd.SessionTurnPayload, _, _ string) (*actortransport.DispatchReceipt, string, error) {
		published++
		return nil, "", errors.New("legacy admission must not be republished")
	})
	service := webhookapp.NewService(nil, provider.WebhookAdmissions(), publisher)
	configured := webhookapp.ConfiguredRoute{Name: routeName,
		PromptTemplate: "request={{.RequestID}}", AuthType: "header",
		AuthHeader: "X-Request-Id", AuthValue: secret, AckOnDelivery: true,
		ReportToKind: "managed_alias", ReportToKey: "main_chat"}
	ingress, err := webhookapp.NewIngress("", []webhookapp.ConfiguredRoute{configured}, nil, service)
	if err != nil {
		t.Fatal(err)
	}
	receiver, err := NewReceiver(Config{Enabled: true, ListenAddr: "127.0.0.1:0",
		Routes: map[string]RouteConfig{routeName: {PromptTemplate: configured.PromptTemplate,
			Envelope: RouteEnvelopeConfig{AckOnDelivery: true,
				ReportTo: &RouteTargetConfig{Target: "managed_alias", Key: "main_chat"}},
			Auth: RouteAuthConfig{Type: "header", Header: "X-Request-Id", Value: secret}}}},
		ingress, zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	receiver.SetDeliveryReceipts(provider.Jobs())
	previousRequestID := ""
	for attempt := range 2 {
		response := post(receiver, "/webhooks/event", "retry body", map[string]string{"X-Request-Id": secret})
		wantStatus, wantState, wantProviderID := http.StatusAccepted, "accepted", ""
		if attempt == 1 {
			wantStatus, wantState, wantProviderID = http.StatusOK, "delivered", "provider-message"
		}
		if response.Code != wantStatus {
			t.Fatalf("attempt %d status=%d body=%q", attempt, response.Code, response.Body.String())
		}
		var got gateway.AcceptedResponse
		if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if got.JobID != jobID || got.MessageID != "original-receipt" ||
			got.Status != wantState || got.ProviderMessageID != wantProviderID ||
			!got.Duplicate || got.RequestID == "" || got.RequestID == previousRequestID ||
			strings.Contains(response.Body.String(), secret) {
			t.Fatalf("attempt %d changed admission or disclosed credential: %+v", attempt, got)
		}
		previousRequestID = got.RequestID
		if attempt == 0 {
			if err := provider.Jobs().MarkDeliverySent(t.Context(), jobID+":delivery:final", deliverycmd.Result{ProviderMessageID: "provider-message"}); err != nil {
				t.Fatalf("mark delivery sent: %v", err)
			}
		}
	}
	serviceResult, err := service.Accept(t.Context(), webhookcmd.Request{RequestID: "safe-direct-id",
		RouteName: routeName, Prompt: "new prompt", DedupeKey: "webhook:" + routeName + ":new",
		LegacyDedupeKey: legacyKey})
	if err != nil || serviceResult.RequestID != "safe-direct-id" || serviceResult.JobID != jobID ||
		serviceResult.MessageID != "original-receipt" || !serviceResult.Duplicate {
		t.Fatalf("legacy service result: %+v err=%v", serviceResult, err)
	}
	if published != 0 {
		t.Fatalf("legacy admission was published %d times", published)
	}
	sum := sha256.Sum256([]byte(secret))
	if _, found, err := provider.WebhookAdmissions().Get(t.Context(), routeName,
		"webhook:"+routeName+":"+hex.EncodeToString(sum[:])); err != nil || found {
		t.Fatalf("new admission: found=%t err=%v", found, err)
	}
	history, err := provider.WebhookAdmissions().ListHistory(t.Context(), routeName, time.Time{}, "", 10)
	if err != nil || len(history) != 1 || history[0].JobID != jobID || history[0].RawBody != nil {
		t.Fatalf("legacy history: %+v err=%v", history, err)
	}
	encoded, err := json.Marshal(history)
	if err != nil || strings.Contains(string(encoded), secret) {
		t.Fatalf("legacy history disclosed credential: %s err=%v", encoded, err)
	}
}

func TestReceiver_StartBindsWithNoActiveRoutes(t *testing.T) {
	r := testReceiver(t, &fakeAcceptor{}, webhookapp.ConfiguredRoute{})
	if err := r.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Stop(context.Background()) })
	if r.listener == nil {
		t.Fatal("listener was not bound")
	}
}
