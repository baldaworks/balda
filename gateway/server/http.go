// Package server exposes only the public Gateway routes.
package server

import (
	"context"
	"errors"
	"io"
	"net/http"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/baldaworks/balda/api/ingress"
	contract "github.com/baldaworks/balda/api/webhook"
	"github.com/baldaworks/balda/gateway/bridge"
	"github.com/baldaworks/balda/gateway/webhook"
	"github.com/rs/zerolog"
	"golang.org/x/time/rate"
)

type Caller interface {
	Call(context.Context, ingress.Request) (ingress.Response, error)
}

var slug = regexp.MustCompile("^[a-z0-9][a-z0-9_-]{0,63}$")
var job = regexp.MustCompile("^[a-zA-Z0-9_-][a-zA-Z0-9_.:-]{0,255}$")

func New(link Caller, base string, log zerolog.Logger) (http.Handler, error) {
	if base != "" && (!strings.HasPrefix(base, "/") || base == "/" || path.Clean(base) != base || strings.ContainsAny(base, "?#%\\ \t\n\r")) {
		return nil, errors.New("invalid gateway base path")
	}
	slots := make(chan struct{}, 64)
	limit := rate.NewLimiter(100, 200)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if r.URL.RawPath != "" || path.Clean(r.URL.Path) != r.URL.Path || strings.ContainsAny(r.URL.Path, "%\\") {
			http.NotFound(w, r)
			return
		}
		if r.URL.Path == "/livez" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if !limit.Allow() {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), bridge.Timeout)
		defer cancel()
		if r.URL.Path == "/readyz" {
			ctx, stop := context.WithTimeout(ctx, time.Second)
			defer stop()
			reply, err := link.Call(ctx, ingress.Request{Op: ingress.Ready})
			if err != nil || reply.Status != 204 {
				w.WriteHeader(503)
				return
			}
			w.WriteHeader(204)
			return
		}
		if !strings.HasPrefix(r.URL.Path, base+"/") {
			http.NotFound(w, r)
			return
		}
		route := strings.TrimPrefix(r.URL.Path, base)
		if strings.HasPrefix(route, "/gateway/") {
			if r.Method != http.MethodPost {
				w.WriteHeader(405)
				return
			}
			body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, contract.MaxBodyBytes))
			if err != nil {
				w.WriteHeader(413)
				return
			}
			reply, err := link.Call(ctx, ingress.Request{Op: ingress.Callback, Path: r.URL.Path, Body: body, Headers: r.Header, Query: r.URL.RawQuery})
			respond(w, reply, err)
			return
		}
		resource, public := strings.CutPrefix(route, "/api/v1/webhooks/")
		if !public {
			var ok bool
			resource, ok = strings.CutPrefix(route, "/webhooks/")
			if !ok {
				http.NotFound(w, r)
				return
			}
		}
		name, rest, more := strings.Cut(resource, "/")
		if !slug.MatchString(name) {
			http.NotFound(w, r)
			return
		}
		if more {
			id, ok := strings.CutPrefix(rest, "jobs/")
			if !public || !ok || !job.MatchString(id) {
				http.NotFound(w, r)
				return
			}
			if r.Method != http.MethodGet {
				w.WriteHeader(405)
				return
			}
			token := r.Header.Get("Authorization")
			if !strings.HasPrefix(token, "Bearer balda_sa_") {
				w.Header().Set("WWW-Authenticate", "Bearer")
				w.WriteHeader(401)
				return
			}
			reply, err := link.Call(ctx, ingress.Request{Op: ingress.History, Path: name, JobID: id, Headers: http.Header{"Authorization": {token}}})
			respond(w, reply, err)
			return
		}
		if r.Method != http.MethodPost {
			w.WriteHeader(405)
			return
		}
		var receipt delivery
		handler := webhook.Handler{Receipts: &receipt, Logger: log, Prepare: func(ctx context.Context, _ string, headers map[string]string) (webhook.Route, error) {
			req := ingress.Request{Path: base + "/webhooks/" + name, Op: ingress.Prepare, Headers: make(http.Header)}
			for k, v := range headers {
				req.Headers.Set(k, v)
			}
			res, err := link.Call(ctx, req)
			if fail := failure(res, err); fail != nil {
				return webhook.Route{}, fail
			}
			return webhook.Route{Name: name, Path: req.Path, AuthHeader: res.AuthHeader, AckOnDelivery: res.AckOnDelivery, Admit: func(ctx context.Context, id, body string) (contract.Result, error) {
				req.Op = ingress.Admit
				req.RequestID = id
				req.Version = res.Version
				req.Body = []byte(body)
				result, err := link.Call(ctx, req)
				receipt = delivery{result.ProviderID, result.Delivered}
				return result.Result, failure(result, err)
			}}, nil
		}}
		handler.ServeHTTP(w, r.WithContext(ctx))
	}), nil
}

type delivery struct {
	id   string
	sent bool
}

func (d *delivery) SentFinalDelivery(context.Context, string) (string, bool, error) {
	return d.id, d.sent, nil
}

func failure(res ingress.Response, err error) error {
	if err != nil {
		return &contract.DispatchFailedError{}
	}
	switch res.Status {
	case 200:
		return nil
	case 401:
		return contract.ErrUnauthorized
	case 404:
		return contract.ErrRouteNotFound
	case 400:
		return &contract.InvalidRequestError{}
	case 422:
		return &contract.TargetNotFoundError{}
	case 429:
		return &contract.QueueFullError{}
	default:
		return &contract.DispatchFailedError{}
	}
}

func respond(w http.ResponseWriter, res ingress.Response, err error) {
	if err != nil || res.Status < 200 || res.Status > 599 {
		w.WriteHeader(503)
		return
	}
	if res.ContentType != "" {
		w.Header().Set("Content-Type", res.ContentType)
	}
	if res.Status == 401 {
		w.Header().Set("WWW-Authenticate", "Bearer")
	}
	w.WriteHeader(res.Status)
	_, _ = w.Write(res.Body)
}
