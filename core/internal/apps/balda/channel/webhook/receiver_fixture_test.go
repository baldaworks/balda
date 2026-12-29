package webhook

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	webhookapi "github.com/baldaworks/balda/api/webhook"
	"github.com/baldaworks/balda/core/internal/apps/balda/webhookapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/webhookcmd"
	"github.com/rs/zerolog"
)

func post(r *Receiver, path, body string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	rec := httptest.NewRecorder()
	r.Handler().ServeHTTP(rec, req)
	return rec
}

type fakeAcceptor struct {
	lastReq webhookcmd.Request
	result  webhookapi.Result
	err     error
}

func (f *fakeAcceptor) Accept(_ context.Context, req webhookcmd.Request) (webhookapi.Result, error) {
	f.lastReq = req
	if f.err != nil {
		return webhookapi.Result{}, f.err
	}
	if f.result.JobID == "" {
		f.result.JobID = "job-1"
	}
	if f.result.MessageID == "" {
		f.result.MessageID = "msg-1"
	}
	return f.result, nil
}

func testReceiver(t *testing.T, svc *fakeAcceptor, route webhookapp.ConfiguredRoute) *Receiver {
	t.Helper()
	routes := map[string]RouteConfig{}
	configured := []webhookapp.ConfiguredRoute{}
	if route.Name != "" {
		routes[route.Name] = RouteConfig{PromptTemplate: route.PromptTemplate,
			Envelope: RouteEnvelopeConfig{AckOnDelivery: route.AckOnDelivery},
			Auth:     RouteAuthConfig{Type: route.AuthType, Header: route.AuthHeader, Value: route.AuthValue},
			Dedupe:   RouteDedupeConfig{Source: route.DedupeSource, Header: route.DedupeHeader}}
		if route.ReportToKey != "" {
			cfg := routes[route.Name]
			cfg.Envelope.ReportTo = &RouteTargetConfig{Target: route.ReportToKind, Key: route.ReportToKey}
			routes[route.Name] = cfg
		}
		configured = append(configured, route)
	}
	ingress, err := webhookapp.NewIngress("", configured, nil, svc)
	if err != nil {
		t.Fatal(err)
	}
	receiver, err := NewReceiver(Config{Enabled: true, ListenAddr: "127.0.0.1:0", Routes: routes}, ingress, zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	return receiver
}
