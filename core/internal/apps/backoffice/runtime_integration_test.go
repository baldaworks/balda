//go:build integration

package backoffice

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/backoffice/security"
	"github.com/baldaworks/balda/core/internal/apps/balda/mcpcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
)

const noReferrerPolicy = "no-referrer"

func TestRuntimeRedirectsBrowserRequestsToRoot(t *testing.T) {
	provider, config := newHTTPAppTestState(t)
	config.Server.BasePath = "/balda/backoffice"
	admin := bootstrapTestUser("administrator", usercmd.CredentialStateActive, true, time.Now().UTC())
	createAccessTestUser(t, provider.Users(), admin)

	runtime, err := NewRuntime(config, provider)
	if err != nil {
		t.Fatal(err)
	}
	flows := &mcpAuthorizationFixture{}
	if err := runtime.ConfigureMCPAuthorizations(flows); err != nil {
		t.Fatal(err)
	}
	handler, err := runtime.Handler(t.Context(), config.Server)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		method, path string
		status       int
		location     string
	}{
		{http.MethodGet, "/balda/backoffice", http.StatusFound, "/"},
		{http.MethodGet, "/balda/backoffice/", http.StatusFound, "/"},
		{http.MethodGet, "/balda/backoffice/login", http.StatusFound, "/login"},
		{http.MethodGet, "/balda/backoffice/webhooks/orders?tab=info", http.StatusFound, "/settings/webhooks/orders?tab=info"},
		{http.MethodHead, "/balda/backoffice/schedules?q=night%20shift&page=2", http.StatusFound, "/schedules?q=night%20shift&page=2"},
		{http.MethodGet, "/balda/backoffice/%2e%2e/schedules", http.StatusFound, "/schedules"},
		{http.MethodGet, "/balda/backoffice/healthz", http.StatusOK, ""},
		{http.MethodPost, "/balda/backoffice/schedules", http.StatusMethodNotAllowed, ""},
		{http.MethodGet, "/balda/backoffice-other", http.StatusNotFound, ""},
	} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
		if w.Code != tc.status || w.Header().Get("Location") != tc.location || w.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s %s returned %d, Location %q, Cache-Control %q; want %d, Location %q, no-store", tc.method, tc.path, w.Code, w.Header().Get("Location"), w.Header().Get("Cache-Control"), tc.status, tc.location)
		}
	}

	service, err := newSecurityService(provider.Users(), config.Server)
	if err != nil {
		t.Fatal(err)
	}
	session, err := service.Login(t.Context(), admin.Username, []byte(validPassword))
	if err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"", "/" + strings.Repeat("a", 64)} {
		callback := config.Server.BasePath + mcpOAuthCallbackPath + suffix
		state := "v2-fixture" + suffix
		query := url.Values{"state": {state}, "redirect_uri": {config.Server.PublicURL + callback}}
		started, err := runtime.mcpBrowserHandoffs.begin(mcpcmd.BrowserAuthorization{
			ID: "attempt" + suffix, ConnectionID: "fixture", ExpiresAt: time.Now().Add(time.Minute), AuthorizationURL: "https://issuer.example/authorize?" + query.Encode(),
		}, mcpPrincipal{Principal: security.Principal{AccessExpiresAt: time.Now().Add(time.Minute)}, AccessToken: session.AccessToken})
		if err != nil {
			t.Fatal(err)
		}
		browser, ok := started.Browser.Get()
		if !ok {
			t.Fatal("missing browser invitation")
		}
		link, err := url.Parse(browser.AuthorizationURL)
		if err != nil || link.Path != callback || link.Fragment == "" {
			t.Fatal("unexpected launch URL")
		}
		request := func(method, path, body string) *httptest.ResponseRecorder {
			t.Helper()
			r := httptest.NewRequest(method, path, strings.NewReader(body))
			if method == http.MethodPost {
				r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			}
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			if w.Header().Get("Referrer-Policy") != noReferrerPolicy || w.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("missing privacy headers")
			}
			return w
		}
		// The recipient has no cookies or session. Previewing the link must
		// not spend the invitation or expose the external authorization URL.
		for range 2 {
			preview := request(http.MethodGet, link.RequestURI(), "")
			if preview.Code != 200 || strings.Contains(preview.Body.String(), state) || strings.Contains(preview.Body.String(), link.Fragment) {
				t.Fatal("unsafe link preview")
			}
		}
		form := url.Values{"ticket": {link.Fragment}}.Encode()
		redirect := request(http.MethodPost, link.RequestURI(), form)
		if redirect.Code != http.StatusSeeOther || redirect.Header().Get("Location") != "https://issuer.example/authorize?"+query.Encode() {
			t.Fatal("launch did not redirect to trusted issuer")
		}
		checkEnded := func(w *httptest.ResponseRecorder) {
			t.Helper()
			if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/mcp/oauth/return?result=ended" {
				t.Fatalf("unexpected replay response %d", w.Code)
			}
		}
		checkEnded(request(http.MethodPost, link.RequestURI(), form))
		finish := callback + "?" + url.Values{"state": {state}, "code": {"fixture-code"}}.Encode()
		checkEnded(request(http.MethodGet, finish+"&state=duplicate", ""))
		checkEnded(request(http.MethodGet, finish+"&error=conflict", ""))
		w := request(http.MethodGet, finish, "")
		if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/mcp/oauth/return?result=authorized_pending" {
			t.Fatalf("unexpected OAuth result %d %q", w.Code, w.Header().Get("Location"))
		}
		if flows.callback.CallbackPath != callback || flows.callback.State != state || flows.callback.Code != "fixture-code" || flows.callback.Authority.UserID != admin.ID {
			t.Error("missing original administrator or OAuth input")
		}
		checkEnded(request(http.MethodGet, finish, ""))
	}
}
