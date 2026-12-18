package backoffice

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/baldaworks/balda/internal/apps/backoffice/security"
	"github.com/baldaworks/balda/internal/apps/balda/mcpcmd"
	"github.com/baldaworks/balda/internal/apps/balda/usercmd"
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
			ConnectionID: "fixture", ExpiresAt: time.Now().Add(time.Minute), AuthorizationURL: "https://issuer.example/authorize?" + query.Encode(),
		}, mcpPrincipal{Principal: security.Principal{AccessExpiresAt: time.Now().Add(time.Minute)}, AccessToken: session.AccessToken})
		if err != nil {
			t.Fatal(err)
		}
		ticket, ok := started.Browser.Get()
		if !ok {
			t.Fatal("browser handoff ticket is missing")
		}

		request := httptest.NewRequest(http.MethodGet, callback+"?"+url.Values{"state": {state}, "code": {"fixture-code"}}.Encode(), nil)
		request.AddCookie(&http.Cookie{Name: mcpHandoffCookie, Value: ticket.CallbackTicket})
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, request)
		location := w.Header().Get("Location")
		if w.Code != http.StatusSeeOther || !strings.HasPrefix(location, "/mcp/oauth/return?") || strings.Contains(location, "fixture-code") {
			t.Fatalf("callback %s returned %d, Location %q", callback, w.Code, location)
		}
		if got := w.Header().Get("Referrer-Policy"); got != noReferrerPolicy {
			t.Errorf("callback %s Referrer-Policy = %q", callback, got)
		}
		if flows.callback.CallbackPath != callback || flows.callback.State != state || flows.callback.Code != "fixture-code" {
			t.Errorf("Core did not complete the V2 authorization at %s", callback)
		}
	}
}

func TestHealthHandlerIsNonSensitiveAndNoStore(t *testing.T) {
	t.Parallel()
	request := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	recorder := httptest.NewRecorder()
	healthHandler().ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK || recorder.Body.String() != "ok\n" {
		t.Fatalf("health response = %d %q", recorder.Code, recorder.Body.String())
	}
	if recorder.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("Cache-Control = %q", recorder.Header().Get("Cache-Control"))
	}
}
