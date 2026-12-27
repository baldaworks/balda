//go:build unit || (!integration && !e2e)

package webhook

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/baldaworks/balda/internal/apps/balda/webhookapp"
	"github.com/baldaworks/balda/internal/apps/balda/webhookcmd"
)

type fakeDeliveryReceipts struct {
	messageID string
	sent      bool
	err       error
}

func (f *fakeDeliveryReceipts) SentFinalDelivery(_ context.Context, _ string) (string, bool, error) {
	return f.messageID, f.sent, f.err
}

func assertErrorResponse(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status = %d, want %d: %s", rec.Code, status, rec.Body.String())
	}
	var payload errorResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Error.Code != code {
		t.Fatalf("error code = %q, want %q", payload.Error.Code, code)
	}
}

func TestReceiver_ConfigAuthenticationAndAdmission(t *testing.T) {
	svc := &fakeAcceptor{}
	route := webhookapp.ConfiguredRoute{Name: "event", PromptTemplate: "{{.RawBody}}",
		AuthType: AuthTypeHeader, AuthHeader: "Authorization", AuthValue: "Bearer secret",
		ReportToKind: "managed_alias", ReportToKey: "main_chat", DedupeSource: DedupeSourceHeader,
		DedupeHeader: "X-Dedupe"}
	r := testReceiver(t, svc, route)
	assertErrorResponse(t, post(r, "/webhooks/event", "body", nil), http.StatusUnauthorized, codeUnauthorized)
	rec := post(r, "/webhooks/event", "body", map[string]string{
		"Authorization": "Bearer secret", "X-Dedupe": "same", "X-Request-Id": "req-1"})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if svc.lastReq.Prompt != "body" || svc.lastReq.DedupeKey != "webhook:event:same" ||
		svc.lastReq.ReportTo == nil || svc.lastReq.ReportTo.Key != "main_chat" {
		t.Fatalf("admission = %+v", svc.lastReq)
	}
}

func TestReceiver_HTTPErrorMapping(t *testing.T) {
	route := webhookapp.ConfiguredRoute{Name: "event", PromptTemplate: "{{.RawBody}}"}
	for _, tc := range []struct {
		name       string
		path       string
		body       string
		method     string
		serviceErr error
		wantStatus int
		wantCode   string
	}{
		{name: "method", path: "/webhooks/event", method: http.MethodGet, wantStatus: http.StatusMethodNotAllowed, wantCode: codeInvalidMethod},
		{name: "missing", path: "/webhooks/missing", wantStatus: http.StatusNotFound, wantCode: codeRouteNotFound},
		{name: "oversized", path: "/webhooks/event", body: strings.Repeat("x", MaxBodyBytes+1), wantStatus: http.StatusBadRequest, wantCode: codeInvalidPayload},
		{name: "target", path: "/webhooks/event", body: "body", serviceErr: &webhookcmd.TargetNotFoundError{Cause: errors.New("missing")}, wantStatus: http.StatusNotFound, wantCode: codeDestinationNotFound},
		{name: "queue", path: "/webhooks/event", body: "body", serviceErr: &webhookcmd.QueueFullError{Cause: errors.New("full")}, wantStatus: http.StatusTooManyRequests, wantCode: codeQueueFull},
		{name: "dispatch", path: "/webhooks/event", body: "body", serviceErr: &webhookcmd.DispatchFailedError{Cause: errors.New("down")}, wantStatus: http.StatusServiceUnavailable, wantCode: codeDispatchFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := &fakeAcceptor{err: tc.serviceErr}
			r := testReceiver(t, svc, route)
			method := tc.method
			if method == "" {
				method = http.MethodPost
			}
			req := httptest.NewRequest(method, tc.path, strings.NewReader(tc.body))
			rec := httptest.NewRecorder()
			r.handleWebhook(rec, req)
			assertErrorResponse(t, rec, tc.wantStatus, tc.wantCode)
		})
	}
}

func TestReceiver_TemplateErrorAndPromptLimit(t *testing.T) {
	for _, prompt := range []string{"{{.Missing}}", "{{.RawBody}}{{.RawBody}}"} {
		svc := &fakeAcceptor{}
		r := testReceiver(t, svc, webhookapp.ConfiguredRoute{Name: "event", PromptTemplate: prompt})
		body := "body"
		if strings.Contains(prompt, "RawBody") {
			body = strings.Repeat("x", MaxBodyBytes/2+1)
		}
		assertErrorResponse(t, post(r, "/webhooks/event", body, nil), http.StatusBadRequest, codeInvalidPayload)
		if svc.lastReq.RequestID != "" {
			t.Fatal("invalid prompt was admitted")
		}
	}
}

func TestReceiver_AckOnDelivery(t *testing.T) {
	svc := &fakeAcceptor{}
	r := testReceiver(t, svc, webhookapp.ConfiguredRoute{Name: "event",
		PromptTemplate: "{{.RawBody}}", ReportToKind: "managed_alias", ReportToKey: "main_chat", AckOnDelivery: true})
	receipts := &fakeDeliveryReceipts{}
	r.SetDeliveryReceipts(receipts)
	if rec := post(r, "/webhooks/event", "body", nil); rec.Code != http.StatusAccepted {
		t.Fatalf("pending status = %d", rec.Code)
	}
	receipts.sent, receipts.messageID = true, "provider-1"
	rec := post(r, "/webhooks/event", "body", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("delivered status = %d", rec.Code)
	}
	var response acceptedResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Status != statusDelivered || response.ProviderMessageID != "provider-1" {
		t.Fatalf("response = %+v", response)
	}
}

func TestNormalizeConfig_CurrentRouteContract(t *testing.T) {
	for _, tc := range []struct {
		name      string
		cfg       Config
		wantError bool
	}{
		{name: "no active routes", cfg: Config{Enabled: true}},
		{name: "optional report", cfg: Config{Enabled: true, Routes: map[string]RouteConfig{
			"event": {PromptTemplate: "{{.RawBody}}"},
		}}},
		{name: "ack needs report", cfg: Config{Enabled: true, Routes: map[string]RouteConfig{
			"event": {PromptTemplate: "body", Envelope: RouteEnvelopeConfig{AckOnDelivery: true}},
		}}, wantError: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := normalizeConfig(tc.cfg)
			if (err != nil) != tc.wantError {
				t.Fatalf("normalizeConfig error = %v", err)
			}
		})
	}
}
