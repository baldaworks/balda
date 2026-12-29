//go:build integration || e2e

package balda

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	coreapi "github.com/baldaworks/balda/api/core/gen"

	"github.com/baldaworks/balda/core/internal/apps/balda/mcpbridge"
	"github.com/baldaworks/balda/core/internal/apps/balda/mcpcmd"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.org/x/oauth2"
)

const (
	oauthBrowserClientID             = "browser-client"
	oauthBrowserConfidentialClientID = "confidential-client"
	oauthBrowserRenewalDeclined      = "declined-renewal"
	oauthBrowserRefreshGrant         = "refresh_token"
)

type backofficeOAuthRequest struct{ resource, challenge, redirect, state, clientID, scope string }
type backofficeOAuthDevice struct{ resource, clientID, scope string }

type backofficeOAuthIssuer struct {
	server              *httptest.Server
	mu                  sync.Mutex
	codes               map[string]backofficeOAuthRequest
	devices             map[string]backofficeOAuthDevice
	approved            map[string]bool
	unavailable         atomic.Bool
	deviceUnsupported   atomic.Bool
	metadataUnavailable atomic.Bool
	omitIssuerResponse  atomic.Bool
	renewalProfile      atomic.Bool
	declineRenewal      atomic.Bool
	rejectRefresh       atomic.Bool
	refreshes           atomic.Int32
	accessVersion       atomic.Int32
	currentAccess       atomic.Value
	currentRefresh      atomic.Value
	upstreamRequests    atomic.Int32
	registrations       atomic.Int32
	deviceStarts        atomic.Int32
	deviceBegins        atomic.Int32
	exchanges           atomic.Int32
	hostedCalls         atomic.Int32
	acpCalls            atomic.Int32
}

func newBackofficeOAuthIssuer(t *testing.T, transport string) *backofficeOAuthIssuer {
	t.Helper()
	f := &backofficeOAuthIssuer{codes: make(map[string]backofficeOAuthRequest), devices: make(map[string]backofficeOAuthDevice), approved: make(map[string]bool)}
	f.currentAccess.Store("synthetic-browser-access")
	f.currentRefresh.Store("")
	handlers := make(map[string]http.Handler)
	for _, resource := range []string{"/mcp", "/changed", "/public"} {
		sdk := mcp.NewServer(&mcp.Implementation{Name: "oauth-browser-tools", Version: "1"}, nil)
		mcp.AddTool(sdk, &mcp.Tool{Name: "echo"}, func(_ context.Context, _ *mcp.CallToolRequest, args struct {
			Text string `json:"text"`
		}) (*mcp.CallToolResult, any, error) {
			if args.Text == "actual hosted tool" {
				f.hostedCalls.Add(1)
			}
			if args.Text == "actual ACP tool" {
				f.acpCalls.Add(1)
			}
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: args.Text + " " + resource}}}, nil, nil
		})
		var handler http.Handler = mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return sdk }, nil)
		if transport == "sse" {
			handler = mcp.NewSSEHandler(func(*http.Request) *mcp.Server { return sdk }, nil)
		}
		handlers[resource] = handler
	}
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := f.server.URL
		switch {
		case strings.HasPrefix(r.URL.Path, "/.well-known/oauth-protected-resource"):
			if f.metadataUnavailable.Load() {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			resource := strings.TrimPrefix(r.URL.Path, "/.well-known/oauth-protected-resource")
			if resource == "" {
				resource = "/mcp"
			}
			w.Header().Set("Content-Type", "application/json")
			scopes := []string{"tools:read"}
			if f.renewalProfile.Load() {
				scopes = []string{"openid"}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"resource": origin + resource, "authorization_servers": []string{origin}, "scopes_supported": scopes})
		case r.URL.Path == "/.well-known/oauth-authorization-server":
			w.Header().Set("Content-Type", "application/json")
			metadata := map[string]any{"issuer": origin, "authorization_endpoint": origin + "/authorize", "token_endpoint": origin + "/token", "registration_endpoint": origin + "/register", "code_challenge_methods_supported": []string{"S256"}, "token_endpoint_auth_methods_supported": []string{"none", "client_secret_basic"}, "response_types_supported": []string{"code"}, "grant_types_supported": []string{"authorization_code", "refresh_token", "urn:ietf:params:oauth:grant-type:device_code"}, "scopes_supported": []string{"tools:read"}, "authorization_response_iss_parameter_supported": true}
			if f.renewalProfile.Load() {
				metadata["scopes_supported"] = []string{"openid", "profile", "email", "offline_access"}
			}
			if f.omitIssuerResponse.Load() {
				delete(metadata, "authorization_response_iss_parameter_supported")
			}
			if !f.deviceUnsupported.Load() {
				metadata["device_authorization_endpoint"] = origin + "/device"
			}
			_ = json.NewEncoder(w).Encode(metadata)
		case r.URL.Path == "/register":
			if r.Method != http.MethodPost {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			f.registrations.Add(1)
			var registration struct {
				RedirectURIs []string `json:"redirect_uris"`
			}
			if err := json.NewDecoder(r.Body).Decode(&registration); err != nil || len(registration.RedirectURIs) != 1 {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if f.omitIssuerResponse.Load() && !strings.HasSuffix(registration.RedirectURIs[0], fmt.Sprintf("/mcp/oauth/callback/%x", sha256.Sum256([]byte(origin)))) {
				t.Error("registration did not bind fallback callback to exact issuer")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"client_id": oauthBrowserClientID, "token_endpoint_auth_method": "none", "redirect_uris": registration.RedirectURIs, "grant_types": []string{"authorization_code", "refresh_token"}, "response_types": []string{"code"}})
		case r.URL.Path == "/authorize":
			if r.Method == http.MethodGet {
				q := r.URL.Query()
				if (q.Get("client_id") != oauthBrowserClientID && q.Get("client_id") != oauthBrowserConfidentialClientID) || q.Get("code_challenge_method") != "S256" || q.Get("state") == "" || q.Get("resource") == "" {
					t.Error("browser authorization lost protocol bindings")
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				if f.omitIssuerResponse.Load() && !strings.HasSuffix(q.Get("redirect_uri"), fmt.Sprintf("/mcp/oauth/callback/%x", sha256.Sum256([]byte(origin)))) {
					t.Error("authorization did not use issuer-specific callback")
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				code := rand.Text()
				f.mu.Lock()
				f.codes[code] = backofficeOAuthRequest{resource: q.Get("resource"), challenge: q.Get("code_challenge"), redirect: q.Get("redirect_uri"), state: q.Get("state"), clientID: q.Get("client_id"), scope: q.Get("scope")}
				f.mu.Unlock()
				w.Header().Set("Cache-Control", "no-store")
				w.Header().Set("Content-Type", "text/html")
				_, _ = fmt.Fprintf(w, `<!doctype html><form method="post"><label>Service account<input name="account" required></label><label>Service password<input name="password" type="password" required></label><input name="code" type="hidden" value="%s"><button name="decision" value="accept">Authorize worker</button><button name="decision" value="deny">Deny worker</button></form>`, code)
				return
			}
			_ = r.ParseForm()
			if r.Form.Get("account") != "service-user" || r.Form.Get("password") != "synthetic-service-password" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			f.mu.Lock()
			request, ok := f.codes[r.Form.Get("code")]
			f.mu.Unlock()
			if !ok {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			target, _ := url.Parse(request.redirect)
			q := target.Query()
			q.Set("state", request.state)
			if !f.omitIssuerResponse.Load() {
				q.Set("iss", origin)
			}
			if r.Form.Get("decision") == "deny" {
				q.Set("error", "access_denied")
			} else {
				q.Set("code", r.Form.Get("code"))
			}
			target.RawQuery = q.Encode()
			http.Redirect(w, r, target.String(), http.StatusSeeOther)
		case r.URL.Path == "/device":
			_ = r.ParseForm()
			if !validOAuthBrowserClient(r) || r.Form.Get("resource") == "" {
				t.Error("device authorization lost worker resource/client")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			code := rand.Text()
			f.deviceStarts.Add(1)
			f.mu.Lock()
			f.devices[code] = backofficeOAuthDevice{resource: r.Form.Get("resource"), clientID: oauthBrowserRequestClientID(r), scope: r.Form.Get("scope")}
			f.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"device_code": code, "user_code": "SYNTHETIC-CODE", "verification_uri": origin + "/verify", "verification_uri_complete": origin + "/verify?device=" + code, "expires_in": 120, "interval": 1})
		case r.URL.Path == "/verify":
			code := r.URL.Query().Get("device")
			if r.Method == http.MethodPost {
				_ = r.ParseForm()
				if r.Form.Get("account") != "service-user" || r.Form.Get("password") != "synthetic-service-password" {
					w.WriteHeader(http.StatusForbidden)
					return
				}
				code = r.Form.Get("device")
				f.mu.Lock()
				f.approved[code] = true
				f.mu.Unlock()
				_, _ = io.WriteString(w, "Worker authorization accepted")
				return
			}
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Content-Type", "text/html")
			_, _ = fmt.Fprintf(w, `<!doctype html><form method="post"><label>Service account<input name="account" required></label><label>Service password<input name="password" type="password" required></label><input type="hidden" name="device" value="%s"><button>Authorize worker</button></form>`, code)
		case r.URL.Path == "/token":
			_ = r.ParseForm()
			resource := r.Form.Get("resource")
			valid := false
			scope := ""
			f.mu.Lock()
			switch r.Form.Get("grant_type") {
			case "authorization_code":
				request, ok := f.codes[r.Form.Get("code")]
				valid = ok && request.resource == resource && request.clientID == oauthBrowserRequestClientID(r) && request.redirect == r.Form.Get("redirect_uri") && request.challenge == oauth2.S256ChallengeFromVerifier(r.Form.Get("code_verifier"))
				scope = request.scope
				delete(f.codes, r.Form.Get("code"))
			case "urn:ietf:params:oauth:grant-type:device_code":
				code := r.Form.Get("device_code")
				valid = f.devices[code].resource == resource && f.devices[code].clientID == oauthBrowserRequestClientID(r) && f.approved[code]
				scope = f.devices[code].scope
			case oauthBrowserRefreshGrant:
				f.refreshes.Add(1)
				valid = f.renewalProfile.Load() && !f.rejectRefresh.Load() && r.Form.Get("refresh_token") != "" && r.Form.Get("refresh_token") == f.currentRefresh.Load().(string) && resource == origin+"/mcp"
				scope = r.Form.Get("scope")
			}
			f.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			if !valid {
				w.WriteHeader(http.StatusBadRequest)
				code := "authorization_pending"
				if r.Form.Get("grant_type") == oauthBrowserRefreshGrant {
					code = "invalid_grant"
				}
				_ = json.NewEncoder(w).Encode(map[string]string{"error": code})
				return
			}
			if !validOAuthBrowserClient(r) {
				t.Error("token exchange lost client")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if r.Form.Get("grant_type") != oauthBrowserRefreshGrant {
				f.exchanges.Add(1)
			}
			response := map[string]any{"access_token": "synthetic-browser-access", "refresh_token": "synthetic-browser-refresh", "token_type": "Bearer", "expires_in": 3600, "scope": scope, "resource": resource}
			if f.renewalProfile.Load() {
				if scope != "openid offline_access" {
					t.Error("normal authorization did not select resource defaults plus supported renewal")
				}
				version := f.accessVersion.Add(1)
				access := fmt.Sprintf("synthetic-browser-access-%d", version)
				f.currentAccess.Store(access)
				response["access_token"], response["expires_in"] = access, 35
				delete(response, "refresh_token")
				delete(response, "scope")
				if slices.Contains(strings.Fields(scope), "offline_access") && !f.declineRenewal.Load() {
					refresh := fmt.Sprintf("synthetic-browser-refresh-%d", version)
					f.currentRefresh.Store(refresh)
					response["refresh_token"] = refresh
				} else {
					response["scope"], response["expires_in"] = "openid", 10
				}
			}
			_ = json.NewEncoder(w).Encode(response)
		case r.URL.Path == "/fixture/unavailable":
			f.unavailable.Store(r.URL.Query().Get("value") == "true")
			w.WriteHeader(http.StatusNoContent)
		case r.URL.Path == "/fixture/device-support":
			f.deviceUnsupported.Store(r.URL.Query().Get("value") == "false")
			w.WriteHeader(http.StatusNoContent)
		case r.URL.Path == "/fixture/metadata-unavailable":
			f.metadataUnavailable.Store(r.URL.Query().Get("value") == "true")
			w.WriteHeader(http.StatusNoContent)
		case r.URL.Path == "/fixture/counts":
			_ = json.NewEncoder(w).Encode(map[string]int32{"exchanges": f.exchanges.Load(), "device_starts": f.deviceStarts.Load(), "device_begins": f.deviceBegins.Load()})
		default:
			f.upstreamRequests.Add(1)
			resource := "/mcp"
			if strings.HasPrefix(r.URL.Path, "/changed") {
				resource = "/changed"
			}
			if strings.HasPrefix(r.URL.Path, "/public") {
				resource = "/public"
			}
			if r.Header.Get("X-Worker-Secret") != "synthetic-oauth-header"+resource || r.Header.Get(mcpbridge.CapabilityHeader) != "" {
				t.Error("upstream protected-header boundary crossed")
				w.WriteHeader(http.StatusForbidden)
				return
			}
			if resource != "/public" && r.Header.Get("Authorization") != "Bearer "+f.currentAccess.Load().(string) {
				w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer resource_metadata="%s/.well-known/oauth-protected-resource%s"`, origin, r.URL.Path))
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			if f.unavailable.Load() {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			handlers[resource].ServeHTTP(w, r)
		}
	}))
	// A foreign site, rather than only a different port, exercises native
	// OAuth callback cookie eligibility against Backoffice at 127.0.0.1.
	f.server.URL = strings.Replace(f.server.URL, "127.0.0.1", "localhost", 1)
	t.Cleanup(func() { f.server.CloseClientConnections(); f.server.Close() })
	return f
}

func validOAuthBrowserClient(r *http.Request) bool {
	if id, secret, basic := r.BasicAuth(); basic {
		return id == oauthBrowserConfidentialClientID && secret == "synthetic-client-secret"
	}
	return r.Form.Get("client_id") == oauthBrowserClientID
}

func oauthBrowserRequestClientID(r *http.Request) string {
	if id, _, basic := r.BasicAuth(); basic {
		return id
	}
	return r.Form.Get("client_id")
}

func beginCoreBrowserOAuth(t *testing.T, core http.Handler, token string, request *coreapi.MCPBeginAuthorization) (coreapi.MCPAuthorizationStarted, coreapi.MCPBrowserStart) {
	t.Helper()
	body, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	beginRequest := httptest.NewRequest(http.MethodPost, "/mcp/oauth/attempts", bytes.NewReader(body))
	beginRequest.Header.Set("Content-Type", "application/json")
	beginRequest.Header.Set("Authorization", "Bearer "+token)
	begin := httptest.NewRecorder()
	core.ServeHTTP(begin, beginRequest)
	if begin.Code != http.StatusOK {
		t.Fatalf("Core OAuth begin = %d %s", begin.Code, begin.Body.String())
	}
	var started coreapi.MCPAuthorizationStarted
	if err := json.Unmarshal(begin.Body.Bytes(), &started); err != nil {
		t.Fatal(err)
	}
	browser, ok := started.Browser.Get()
	if !ok {
		t.Fatal("Core omitted the browser handoff")
	}
	return started, browser
}

func launchFixtureOAuth(t *testing.T, handler http.Handler, browser coreapi.MCPBrowserStart) *url.URL {
	t.Helper()
	link, err := url.Parse(browser.AuthorizationURL)
	if err != nil || link.Fragment == "" {
		t.Fatal("missing invitation")
	}
	form := url.Values{"ticket": {link.Fragment}}
	req := httptest.NewRequest(http.MethodPost, link.RequestURI(), strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	dest, err := url.Parse(w.Header().Get("Location"))
	if w.Code != http.StatusSeeOther || err != nil || dest.Query().Get("state") == "" {
		t.Fatalf("invalid issuer redirect, status %d", w.Code)
	}
	return dest
}

func approveFixtureOAuth(t *testing.T, issuer *backofficeOAuthIssuer, authorizationURL *url.URL) *url.URL {
	t.Helper()
	issuerResponse, err := issuer.server.Client().Get(authorizationURL.String())
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, issuerResponse.Body)
	_ = issuerResponse.Body.Close()
	if issuerResponse.StatusCode != http.StatusOK {
		t.Fatalf("issuer authorization page = %d", issuerResponse.StatusCode)
	}
	issuer.mu.Lock()
	var code string
	for issuedCode, request := range issuer.codes {
		if request.state == authorizationURL.Query().Get("state") {
			code = issuedCode
			break
		}
	}
	issuer.mu.Unlock()
	if code == "" {
		t.Fatal("issuer did not issue authorization code")
	}
	approve := url.Values{"account": {"service-user"}, "password": {"synthetic-service-password"}, "code": {code}, "decision": {"accept"}}
	issuerRequest, err := http.NewRequestWithContext(t.Context(), http.MethodPost, issuer.server.URL+"/authorize", bytes.NewBufferString(approve.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	issuerRequest.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	issuerClient := *issuer.server.Client()
	issuerClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	approved, err := issuerClient.Do(issuerRequest)
	if err != nil {
		t.Fatal(err)
	}
	_ = approved.Body.Close()
	if approved.StatusCode != http.StatusSeeOther {
		t.Fatalf("issuer approval = %d", approved.StatusCode)
	}
	callbackLocation, err := url.Parse(approved.Header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	return callbackLocation
}

func callCoreBrowserOAuthCallback(handler http.Handler, callbackLocation *url.URL) *httptest.ResponseRecorder {
	callbackRequest := httptest.NewRequest(http.MethodGet, callbackLocation.String(), nil)
	callback := httptest.NewRecorder()
	handler.ServeHTTP(callback, callbackRequest)
	return callback
}

type unusedDiagnosticProbe struct{}

func (unusedDiagnosticProbe) DiagnoseMCP(context.Context, mcpcmd.Revision) mcpcmd.DiagnosticResult {
	return mcpcmd.DiagnosticResult{Outcome: mcpcmd.DiagnosticFailed}
}
