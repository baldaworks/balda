package balda

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"

	"github.com/baldaworks/balda/api/ingress"
	webhookapi "github.com/baldaworks/balda/api/webhook"
	"github.com/baldaworks/balda/core/internal/apps/balda/webhookcmd"
	"github.com/baldaworks/balda/gateway/bridge"
)

func externalGateway() bool {
	for _, name := range []string{"BALDA_GATEWAY_NATS_URL", "BALDA_GATEWAY_KEY_FILE", "BALDA_GATEWAY_NATS_CREDS"} {
		if _, present := os.LookupEnv(name); present {
			return true
		}
	}
	return false
}

// gatewayStage connects only after the application has started its ingress
// targets. Neither management routes nor browser sessions enter this registry.
func gatewayStage(p applicationLifecycleParams) lifecycleStage {
	var stop func(context.Context) error
	return lifecycleStage{name: "public gateway", start: func(ctx context.Context) error {
		link, err := bridge.Connect(os.Getenv("BALDA_GATEWAY_NATS_URL"), os.Getenv("BALDA_GATEWAY_KEY_FILE"), os.Getenv("BALDA_GATEWAY_NATS_CREDS"))
		if err != nil {
			return err
		}
		callbacks := p.PublicCallbacks.Handler()
		drain, err := link.Serve(ctx, func(ctx context.Context, req ingress.Request) ingress.Response {
			return dispatchGateway(ctx, p, callbacks, req)
		})
		if err != nil {
			link.Close()
			return err
		}
		stop = func(ctx context.Context) error { defer link.Close(); return drain(ctx) }
		return nil
	}, stop: func(ctx context.Context) error { return stop(ctx) }}
}

func prepareGateway(ctx context.Context, p applicationLifecycleParams) error {
	if p.PublicCallbacks == nil {
		return registerInboundRoutes(ctx, p)
	}
	p.HTTPRegistry = p.PublicCallbacks
	return registerInboundRoutes(ctx, p)
}

func dispatchGateway(ctx context.Context, p applicationLifecycleParams, callbacks http.Handler, req ingress.Request) ingress.Response {
	switch req.Op {
	case ingress.Ready:
		return ingress.Response{Status: http.StatusNoContent}
	case ingress.History:
		token := strings.TrimPrefix(req.Headers.Get("Authorization"), "Bearer ")
		job, status := p.Backoffice.GatewayStatus(ctx, token, req.Path, req.JobID)
		if status != http.StatusOK {
			return ingress.Response{Status: status}
		}
		data, err := json.Marshal(job)
		if err != nil {
			return ingress.Response{Status: http.StatusInternalServerError}
		}
		return ingress.Response{Status: status, Body: data, ContentType: "application/json"}
	case ingress.Callback:
		return invokeCallback(ctx, callbacks, req)
	case ingress.Prepare, ingress.Admit:
		return gatewayWebhook(ctx, p, req)
	default:
		return ingress.Response{Status: http.StatusNotFound}
	}
}

func gatewayWebhook(ctx context.Context, p applicationLifecycleParams, req ingress.Request) ingress.Response {
	headers := make(map[string]string, len(req.Headers))
	for name := range req.Headers {
		headers[name] = req.Headers.Get(name)
	}
	route, err := p.WebhookIngress.PrepareExternal(ctx, req.Path, headers)
	if err != nil {
		return ingress.Response{Status: gatewayError(err)}
	}
	res := ingress.Response{Status: http.StatusOK, Version: route.Version, AuthHeader: route.AuthHeader, AckOnDelivery: route.AckOnDelivery}
	if req.Op == ingress.Prepare {
		return res
	}
	if req.Version != route.Version {
		return ingress.Response{Status: http.StatusConflict}
	}
	result, err := p.WebhookIngress.Admit(ctx, route, webhookcmd.Inbound{RequestID: req.RequestID, Path: req.Path, Method: http.MethodPost, Headers: headers, RawBody: string(req.Body)})
	if err != nil {
		return ingress.Response{Status: gatewayError(err)}
	}
	res.Result = result
	if route.AckOnDelivery {
		if result.JobID == "" {
			return ingress.Response{Status: http.StatusServiceUnavailable}
		}
		res.ProviderID, res.Delivered, err = p.StateProvider.Jobs().SentFinalDelivery(ctx, result.JobID)
		if err != nil {
			return ingress.Response{Status: http.StatusServiceUnavailable}
		}
	}
	return res
}

func gatewayError(err error) int {
	switch {
	case errors.Is(err, webhookapi.ErrUnauthorized):
		return http.StatusUnauthorized
	case errors.Is(err, webhookapi.ErrRouteNotFound):
		return http.StatusNotFound
	case webhookapi.IsQueueFull(err):
		return http.StatusTooManyRequests
	case webhookapi.IsInvalidRequest(err):
		return http.StatusBadRequest
	case webhookapi.IsTargetNotFound(err):
		return http.StatusUnprocessableEntity
	default:
		return http.StatusServiceUnavailable
	}
}

// Callback handlers validate the original provider signature over the exact
// received bytes. Only this isolated registry can receive callback requests.
func invokeCallback(ctx context.Context, h http.Handler, msg ingress.Request) ingress.Response {
	if len(msg.Body) > webhookapi.MaxBodyBytes {
		return ingress.Response{Status: http.StatusRequestEntityTooLarge}
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, msg.Path, bytes.NewReader(msg.Body))
	if err != nil || r.URL.IsAbs() || r.URL.Host != "" {
		return ingress.Response{Status: http.StatusBadRequest}
	}
	r.URL.RawQuery = msg.Query
	r.RequestURI = r.URL.RequestURI()
	r.Header = msg.Headers
	out := &callbackResponse{header: http.Header{}}
	h.ServeHTTP(out, r)
	if out.status == 0 {
		out.status = http.StatusOK
	}
	return ingress.Response{Status: out.status, ContentType: out.header.Get("Content-Type"), Body: out.body.Bytes()}
}

type callbackResponse struct {
	header http.Header
	body   bytes.Buffer
	status int
}

func (w *callbackResponse) Header() http.Header { return w.header }
func (w *callbackResponse) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
}
func (w *callbackResponse) Write(data []byte) (int, error) {
	if w.body.Len()+len(data) > webhookapi.MaxBodyBytes {
		return 0, fmt.Errorf("callback reply exceeded limit")
	}
	w.WriteHeader(http.StatusOK)
	return w.body.Write(data)
}
