package feature

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/baldaworks/backoffice/bootstrap"
	coreapi "github.com/baldaworks/balda/api/core/gen"
	"go.laravel.com/laraveltest"
)

const (
	startLogin  = "/login/passkey/start"
	finishLogin = "/login/passkey/finish"
	cancelLogin = "/login/passkey/cancel"
	pendingKey  = "passkeyLoginTransaction"
)

func TestPasskeyLoginSessionBinding(t *testing.T) {
	for _, test := range []struct {
		assurance, destination string
	}{
		{"normal", "/"},
		{"restricted", "/account/password"},
	} {
		t.Run(test.assurance, func(t *testing.T) {
			core := http.NewServeMux()
			var binding atomic.Pointer[coreapi.StartPasskeyLoginRequest]
			core.HandleFunc("POST /api/core/v1/auth/passkey/start", func(w http.ResponseWriter, r *http.Request) {
				var req coreapi.StartPasskeyLoginRequest
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Browser == "" || req.Csrf == "" || r.Header.Get("Authorization") != "" {
					t.Error("missing or invalid browser binding")
				}
				binding.Store(&req)
				coreJSON(t, w, map[string]any{"transaction": "server-only", "options": map[string]any{"publicKey": map[string]string{"challenge": "public"}}})
			})
			core.HandleFunc("POST /api/core/v1/auth/passkey/finish", func(w http.ResponseWriter, r *http.Request) {
				var req coreapi.VerifyRequest
				start := binding.Load()
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil || start == nil || req.Browser != start.Browser || req.Csrf != start.Csrf ||
					req.Transaction != "server-only" || len(req.Assertion) != 1 || r.Header.Get("Authorization") != "" {
					t.Error("direct assertion must use the stored binding")
				}
				coreJSON(t, w, coreapi.SessionCredentials{Assurance: test.assurance, AccessToken: "new-access",
					RefreshToken: "new-refresh", CsrfToken: "new-csrf", AccessExpiresAt: time.Now().Add(time.Hour), RefreshExpiresAt: time.Now().Add(24 * time.Hour)})
			})
			server := httptest.NewServer(core)
			t.Cleanup(server.Close)
			t.Setenv("BALDA_CORE_URL", server.URL+"/api/core/v1")
			client := laraveltest.New(t, bootstrap.Options()).WithoutRedirects()
			client.WithSession(map[string]any{"old-session": "previous", "transaction": "password-mfa"}).
				PostJSON(startLogin, nil).AssertOK().AssertHeaderContains("Cache-Control", "no-store").
				AssertJSONPath("publicKey.challenge", "public").AssertJSONMissingPath("transaction").
				AssertSessionHas(pendingKey, "server-only").AssertSessionMissing("transaction")
			assertion := map[string]string{"assertion": `{"id":"signed"}`, "transaction": "untrusted", "browser": "other", "csrf": "other"}
			client.PostJSON(finishLogin, assertion).AssertRedirect(test.destination).AssertSessionMissing(pendingKey).
				AssertSessionMissing("old-session").AssertSessionHas("access", "new-access").AssertSessionHas("assurance", test.assurance)
		})
	}
}

func TestPasskeyLoginFailures(t *testing.T) {
	var finishes atomic.Int32
	core := http.NewServeMux()
	core.HandleFunc("POST /api/core/v1/auth/passkey/start", func(w http.ResponseWriter, _ *http.Request) {
		coreJSON(t, w, map[string]any{"transaction": "expires", "options": map[string]any{"publicKey": map[string]string{"challenge": "public"}}})
	})
	core.HandleFunc("POST /api/core/v1/auth/passkey/finish", func(w http.ResponseWriter, _ *http.Request) {
		finishes.Add(1)
		w.WriteHeader(http.StatusUnauthorized)
	})
	server := httptest.NewServer(core)
	t.Cleanup(server.Close)
	t.Setenv("BALDA_CORE_URL", server.URL+"/api/core/v1")
	client := laraveltest.New(t, bootstrap.Options()).WithoutRedirects()
	assertion := map[string]string{"assertion": `{"id":"signed"}`}
	for _, path := range []string{startLogin, finishLogin, cancelLogin} {
		client.WithToken("balda_sa_synthetic").PostJSON(path, nil).AssertForbidden()
	}
	client.PostJSON(startLogin, nil).AssertOK()
	client.NewBrowser().WithoutRedirects().PostJSON(finishLogin, assertion).AssertRedirect("/login")
	client.PostJSON(cancelLogin, nil).AssertOK().AssertSessionMissing(pendingKey)
	client.PostJSON(finishLogin, assertion).AssertRedirect("/login").AssertSessionMissing("access")
	client.PostJSON(startLogin, nil).AssertOK()
	client.PostJSON(finishLogin, map[string]string{"assertion": "bad"}).AssertRedirect("/login").AssertSessionMissing(pendingKey)
	client.PostJSON(startLogin, nil).AssertOK()
	client.PostJSON(finishLogin, assertion).AssertRedirect("/login").AssertSessionMissing(pendingKey).AssertSessionMissing("access")
	client.PostJSON(finishLogin, assertion).AssertRedirect("/login").AssertSessionMissing("access")
	if got := finishes.Load(); got != 1 {
		t.Fatalf("forwarded %d assertions, want only the one matching the active challenge", got)
	}
}

func TestPasskeyLoginThrottling(t *testing.T) {
	var starts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if starts.Add(1) == 1 {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(server.Close)
	t.Setenv("BALDA_CORE_URL", server.URL+"/api/core/v1")
	client := laraveltest.New(t, bootstrap.Options())
	client.Freeze()
	client.PostJSON(startLogin, nil).AssertStatus(http.StatusTooManyRequests)
	for range 14 {
		client.PostJSON(startLogin, nil).AssertStatus(http.StatusServiceUnavailable).AssertSessionMissing(pendingKey)
	}
	client.PostJSON(startLogin, nil).AssertStatus(http.StatusTooManyRequests)
	if got := starts.Load(); got != 15 {
		t.Fatalf("forwarded %d start requests, want 15", got)
	}
}
