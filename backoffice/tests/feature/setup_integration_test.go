//go:build integration

package feature

import (
	"net/http"
	"testing"

	"github.com/baldaworks/balda/backoffice/bootstrap"
	"go.laravel.com/laraveltest"
)

func TestSetupLoginRecovery(t *testing.T) {
	t.Setenv("BALDA_QUICKSTART", "simple")
	t.Setenv("APP_URL", "http://localhost")
	for _, scenario := range []string{"mfa", "unavailable", "conflict", "lost-ready", "lost-pending"} {
		t.Run(scenario, func(t *testing.T) {
			core := http.NewServeMux()
			core.HandleFunc("POST /api/core/v1/setup/claim", func(w http.ResponseWriter, r *http.Request) {
				if scenario == "lost-ready" || scenario == "lost-pending" {
					panic(http.ErrAbortHandler)
				}
				if scenario == "conflict" {
					w.WriteHeader(http.StatusConflict)
					return
				}
				w.WriteHeader(http.StatusCreated)
			})
			core.HandleFunc("GET /api/core/v1/setup/status", func(w http.ResponseWriter, r *http.Request) {
				if scenario == "lost-pending" {
					coreJSON(t, w, map[string]string{"state": "pending"})
					return
				}
				coreJSON(t, w, map[string]string{"state": "ready"})
			})
			core.HandleFunc("POST /api/core/v1/auth/login", func(w http.ResponseWriter, r *http.Request) {
				if scenario == "conflict" {
					t.Error("losing claim attempted login")
				}
				if scenario == "mfa" {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusAccepted)
					coreJSON(t, w, map[string]any{"transaction": "pending", "options": map[string]any{"publicKey": map[string]string{"challenge": "test"}}})
					return
				}
				w.WriteHeader(http.StatusServiceUnavailable)
			})
			serveCore(t, core)
			client := laraveltest.New(t, bootstrap.Options()).WithoutRedirects()
			payload := map[string]string{"code": "example", "password": "synthetic password"}
			client.WithHeader("Origin", "https://other.example").PostJSON("http://localhost/setup", payload).AssertForbidden()
			resp := client.WithHeader("Origin", "http://localhost").PostJSON("http://localhost/setup", payload)
			if scenario == "lost-pending" {
				resp.AssertOK().AssertSessionMissing("access").AssertInertia("Setup")
				return
			}
			resp.AssertRedirect("/login").AssertSessionMissing("access")
			if scenario == "mfa" {
				resp.AssertSessionHas("transaction", "pending")
			}
		})
	}
}
