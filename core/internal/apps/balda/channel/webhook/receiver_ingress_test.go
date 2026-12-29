//go:build unit || (!integration && !e2e)

package webhook

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"text/template"
	"time"

	webhookapi "github.com/baldaworks/balda/api/webhook"
	"github.com/baldaworks/balda/core/internal/apps/balda/webhookcmd"
	"github.com/rs/zerolog"
)

type ingressProbe struct {
	admissions int
	prepareErr error
	prepared   webhookcmd.PreparedRoute
	input      webhookcmd.Inbound
}

type deadlineRecorder struct {
	*httptest.ResponseRecorder
	readDeadline time.Time
}

func (r *deadlineRecorder) SetReadDeadline(deadline time.Time) error {
	r.readDeadline = deadline
	return nil
}

func (p *ingressProbe) PrepareExternal(context.Context, string, map[string]string) (webhookcmd.PreparedRoute, error) {
	return p.prepared, p.prepareErr
}

func (p *ingressProbe) Admit(_ context.Context, _ webhookcmd.PreparedRoute, input webhookcmd.Inbound) (webhookapi.Result, error) {
	p.admissions++
	p.input = input
	return webhookapi.Result{RequestID: input.RequestID, MessageID: "msg-1"}, nil
}

func TestReceiver_HandlerServesWithoutBinding(t *testing.T) {
	probe := &ingressProbe{prepared: webhookcmd.PreparedRoute{
		Name: "orders", Path: "/balda/webhooks/orders", PromptTemplate: template.Must(template.New("orders").Parse("{{.RawBody}}")),
	}}
	receiver, err := NewReceiver(Config{BasePath: "/balda", ListenAddr: "127.0.0.1:0"}, probe, zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/balda/webhooks/orders", strings.NewReader("order 42"))
	response := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
	before := time.Now()
	receiver.Handler().ServeHTTP(response, request)
	after := time.Now()
	if response.Code != http.StatusAccepted || probe.input.Path != "/balda/webhooks/orders" || probe.input.RawBody != "order 42" {
		t.Errorf("response status = %d, admitted input = %+v", response.Code, probe.input)
	}
	if response.readDeadline.Before(before.Add(ReadTimeout)) || response.readDeadline.After(after.Add(ReadTimeout)) {
		t.Errorf("shared handler read deadline = %s, want %s from request start", response.readDeadline, ReadTimeout)
	}
	if receiver.listener != nil {
		t.Error("handler unexpectedly bound a listener")
	}
}
