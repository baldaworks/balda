//go:build unit || (!integration && !e2e)

package webhook

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	webhookapi "github.com/baldaworks/balda/api/webhook"
)

type countedBody struct{ reads int }

func (b *countedBody) Read([]byte) (int, error) {
	b.reads++
	return 0, errors.New("body read before route authorization")
}
func (b *countedBody) Close() error { return nil }

func TestReceiver_AuthorizesBeforeReadingBody(t *testing.T) {
	for _, tt := range []struct {
		name   string
		err    error
		status int
	}{
		{"unauthorized", webhookapi.ErrUnauthorized, http.StatusUnauthorized},
		{"unavailable", &webhookapi.DispatchFailedError{Cause: errors.New("store unavailable")}, http.StatusServiceUnavailable},
		{"unknown", webhookapi.ErrRouteNotFound, http.StatusNotFound},
	} {
		t.Run(tt.name, func(t *testing.T) {
			receiver := Handler{Prepare: func(context.Context, string, map[string]string) (Route, error) { return Route{}, tt.err }}
			req := httptest.NewRequest(http.MethodPost, "/webhooks/managed", nil)
			body := &countedBody{}
			req.Body = body
			response := httptest.NewRecorder()
			receiver.ServeHTTP(response, req)
			if response.Code != tt.status || body.reads != 0 {
				t.Fatalf("status=%d reads=%d; want %d,0", response.Code, body.reads, tt.status)
			}
		})
	}
}

func TestReceiver_PassesBoundedBodyToIngress(t *testing.T) {
	const body = "body"
	var got string
	r := Handler{Prepare: func(context.Context, string, map[string]string) (Route, error) {
		return Route{Admit: func(_ context.Context, id, raw string) (webhookapi.Result, error) {
			got = raw
			return webhookapi.Result{RequestID: id, MessageID: "msg-1"}, nil
		}}, nil
	}}
	req := httptest.NewRequest(http.MethodPost, "/webhooks/managed", strings.NewReader(body))
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusAccepted || got != body {
		t.Fatalf("status=%d input=%+v", rec.Code, got)
	}
}
