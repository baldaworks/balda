package balda

import (
	"encoding/base64"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	baldaagent "github.com/baldaworks/balda/internal/apps/balda/agent"
	"github.com/baldaworks/balda/internal/apps/balda/catalogapp"
	"github.com/baldaworks/balda/internal/apps/balda/mcpbackofficeapp"
	"github.com/baldaworks/balda/internal/apps/balda/mcpfx"
	"github.com/baldaworks/balda/internal/apps/balda/mcpmanage"
	"github.com/baldaworks/balda/internal/apps/balda/usercmd"
	"github.com/baldaworks/runtime/v2/agentconfig"
	runtimeconfig "github.com/baldaworks/runtime/v2/appconfig"
	"github.com/baldaworks/runtime/v2/mcpregistry"
	"go.uber.org/fx"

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
	"github.com/baldaworks/balda/internal/apps/balda/state"

	"github.com/baldaworks/balda/internal/apps/backoffice"
	"github.com/baldaworks/balda/internal/apps/balda/mcpbridge"
	"github.com/baldaworks/balda/internal/apps/balda/mcpcmd"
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

func approveFixtureOAuth(t *testing.T, issuer *backofficeOAuthIssuer, browser coreapi.MCPBrowserStart) *url.URL {
	t.Helper()
	authorizationURL, err := url.Parse(browser.AuthorizationURL)
	if err != nil {
		t.Fatal(err)
	}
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

func callCoreBrowserOAuthCallback(handler http.Handler, callbackLocation *url.URL, browser coreapi.MCPBrowserStart) *httptest.ResponseRecorder {
	callbackRequest := httptest.NewRequest(http.MethodGet, callbackLocation.String(), nil)
	callbackRequest.AddCookie(&http.Cookie{Name: "balda_v2_mcp_callback", Value: browser.CallbackTicket})
	callback := httptest.NewRecorder()
	handler.ServeHTTP(callback, callbackRequest)
	return callback
}

func oauthBrowserConnectionRevision(t *testing.T, p state.Provider, publicID string) mcpcmd.Revision {
	t.Helper()
	connections, err := p.MCP().ListMCPConnections(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var selected mcpcmd.Connection
	count := 0
	for _, connection := range connections {
		if connection.PublicID == publicID {
			selected = connection
			count++
		}
	}
	if count != 1 {
		t.Fatal("native onboarding did not retain exactly one connection")
	}
	revision, found, err := p.MCP().GetMCPRevision(t.Context(), selected.ID, selected.CurrentRevisionID)
	if err != nil || !found {
		t.Fatal("current native authorization revision unavailable")
	}
	return revision
}

func sameOAuthBrowserRevision(a, b mcpcmd.Revision) bool {
	first, _ := json.Marshal(a)
	second, _ := json.Marshal(b)
	return bytes.Equal(first, second)
}

func TestCoreMCPOAuthWorkerLifecycle(t *testing.T) {
	for _, scenario := range []string{"renewal", oauthBrowserRenewalDeclined, "reset", "new"} {
		t.Run(scenario, func(t *testing.T) {
			dir := t.TempDir()
			t.Cleanup(func() {
				_ = filepath.WalkDir(dir, func(path string, e fs.DirEntry, err error) error {
					if err != nil {
						return err
					}
					if e.IsDir() {
						return os.Chmod(path, 0700)
					}
					return os.Chmod(path, 0600)
				})
			})
			p, err := state.NewSQLiteProvider(t.Context(), filepath.Join(dir, "state.db"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = p.Close() })
			issuer := newBackofficeOAuthIssuer(t, "http")
			issuer.omitIssuerResponse.Store(true)
			issuer.renewalProfile.Store(true)
			issuer.declineRenewal.Store(scenario == oauthBrowserRenewalDeclined)
			credentials, err := newMCPService(base64.StdEncoding.EncodeToString(make([]byte, 32)))
			if err != nil {
				t.Fatal(err)
			}
			leaseStore := &oauthControlledExpiryStore{GrantStore: mcpfx.NewGrantStore(p.MCP()), lease: 35 * time.Second}
			if scenario == oauthBrowserRenewalDeclined {
				leaseStore.lease = 10 * time.Second
			}
			grants, err := mcpmanage.NewGrants(credentials, leaseStore, mcpfx.NewOAuthProvider(issuer.server.Client()))
			if err != nil {
				t.Fatal(err)
			}
			bridge := mcpbridge.New(mcpfx.GrantCredentials{Grants: grants}, nil)
			if err := bridge.Start(t.Context()); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = bridge.Close(context.Background()) })
			providers := oauthBrowserProviders(t)
			for _, id := range []string{"hosted", "acp"} {
				provider := providers[id]
				provider.MCPServers = nil
				providers["managed-"+id] = provider
			}
			registry := mcpregistry.New(nil)
			config := runtimeconfig.RuntimeConfig{
				Providers: providers,
				MCPServers: map[string]agentconfig.MCPServerConfig{
					"worker-tools": {Type: agentconfig.MCPServerTypeHTTP, URL: issuer.server.URL + "/mcp",
						Headers: map[string]string{"X-Worker-Secret": "synthetic-oauth-header/mcp"}},
				},
			}
			var catalog *catalogapp.Runtime
			var binder baldaagent.SessionCapabilityBinder
			container := fx.New(catalogapp.Module, fx.NopLogger, fx.Supply(config, registry, credentials, bridge), fx.Provide(func() state.Provider { return p }, fx.Annotate(func() string { return dir }, fx.ResultTags(`name:"balda_state_dir"`)), fx.Annotate(func() string { return "hosted" }, fx.ResultTags(`name:"balda_provider"`)), fx.Annotate(func() []string { return nil }, fx.ResultTags(`name:"balda_mcp_servers"`))), fx.Populate(&catalog, &binder))
			if err := container.Err(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = catalog.MCP().Shutdown(context.Background()) })
			candidate, err := catalog.PreparePluginCandidate(t.Context(), nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			if err := catalog.PublishCandidate(t.Context(), candidate); err != nil {
				t.Fatal(err)
			}
			probe, err := mcpfx.NewManagedProbe(credentials, mcpfx.NewClientLauncher(), bridge)
			if err != nil {
				t.Fatal(err)
			}
			definitions, err := mcpmanage.NewDefinitions(credentials, mcpfx.NewDefinitionStore(p.MCP()), mcpfx.NewConfiguredDefinitions(config.MCPServers, providers, "hosted", nil), catalog, probe, unusedDiagnosticProbe{})
			if err != nil {
				t.Fatal(err)
			}
			const appOrigin = "https://balda.example.test"
			flows, err := mcpmanage.NewAuthorizations(grants, appOrigin+"/backoffice/mcp/oauth/callback", definitions)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(flows.Close)
			operations := mcpbackofficeapp.New(definitions, catalog)
			if err := operations.ConfigureAuthorizations(flows); err != nil {
				t.Fatal(err)
			}
			configured := backoffice.ResolvedServerConfig{BasePath: "/backoffice", PublicURL: appOrigin, AccessTokenTTL: 15 * time.Minute, RefreshTokenTTL: time.Hour}
			runtime, err := backoffice.NewRuntime(backoffice.ResolvedConfig{Server: configured}, p)
			if err != nil {
				t.Fatal(err)
			}
			if err := runtime.ConfigureMCPOperations(operations); err != nil {
				t.Fatal(err)
			}
			if err := runtime.ConfigureMCPAuthorizations(operations); err != nil {
				t.Fatal(err)
			}
			if _, err := runtime.BootstrapAdmin(t.Context(), backoffice.BootstrapInput{
				Username: "superuser", Password: []byte("correct-horse-battery"),
			}); err != nil {
				t.Fatal(err)
			}
			handler, err := runtime.Handler(t.Context(), configured)
			if err != nil {
				t.Fatal(err)
			}
			core, err := runtime.CoreHandler()
			if err != nil {
				t.Fatal(err)
			}
			token, err := runtime.CreateServiceAccount(t.Context(), "worker-lifecycle", usercmd.RoleAdministrator)
			if err != nil {
				t.Fatal(err)
			}
			authorize := func(request *coreapi.MCPBeginAuthorization) {
				t.Helper()
				started, browser := beginCoreBrowserOAuth(t, core, token, request)
				callback := callCoreBrowserOAuthCallback(handler, approveFixtureOAuth(t, issuer, browser), browser)
				location, err := url.Parse(callback.Header().Get("Location"))
				if err != nil || callback.Code != http.StatusSeeOther || location.Path != "/v2/mcp/oauth/return" || location.Query().Get("result") != "authorized_pending" {
					t.Fatalf("OAuth callback = %d %q", callback.Code, callback.Header().Get("Location"))
				}
				revision := oauthBrowserConnectionRevision(t, p, "managed-tools")
				payload := &coreapi.MCPRetryAuthorization{ExpectedRevision: revision.ID}
				body, err := json.Marshal(payload)
				if err != nil {
					t.Fatal(err)
				}
				retry := httptest.NewRequest(http.MethodPost, "/mcp/connections/"+started.ConnectionID+"/oauth/retry", bytes.NewReader(body))
				retry.Header.Set("Authorization", "Bearer "+token)
				retry.Header.Set("Content-Type", "application/json")
				result := httptest.NewRecorder()
				core.ServeHTTP(result, retry)
				if result.Code != http.StatusNoContent {
					t.Fatalf("OAuth selection = %d %s", result.Code, result.Body.String())
				}
			}
			authorize(&coreapi.MCPBeginAuthorization{
				Flow: coreapi.MCPBeginAuthorizationFlowBrowser, ClientID: oauthBrowserClientID,
				ClientAuthMethod: coreapi.MCPBeginAuthorizationClientAuthMethodNone,
				Definition: coreapi.NewOptMCPConnectionForm(coreapi.MCPConnectionForm{
					PublicID: "managed-tools", ExpectedVersion: "0", Transport: coreapi.MCPTransportHTTP,
					URL: issuer.server.URL + "/mcp", Providers: []string{"managed-acp", "managed-hosted"},
					Headers: []coreapi.MCPValueEdit{{
						Key: "X-Worker-Secret", Kind: coreapi.MCPValueKindProtected,
						Operation: coreapi.MCPValueEditOperationSet, Value: "synthetic-oauth-header/mcp",
					}},
				}),
			})
			if scenario == "reset" || scenario == "new" {
				verifyOAuthBrowserFreshLifetime(t, catalog, registry, binder, providers, p, credentials, leaseStore, issuer, dir, scenario, func(connectionID string) {
					authorize(&coreapi.MCPBeginAuthorization{
						Flow: coreapi.MCPBeginAuthorizationFlowBrowser, ConnectionID: coreapi.NewOptString(connectionID),
						ClientID: oauthBrowserConfidentialClientID, ClientSecret: "synthetic-client-secret",
						ClientAuthMethod: coreapi.MCPBeginAuthorizationClientAuthMethodClientSecretBasic,
					})
				})
				return
			}
			verifyOAuthBrowserRenewal(t, catalog, registry, binder, providers, p, credentials, leaseStore, issuer, scenario == oauthBrowserRenewalDeclined)
		})
	}
}

type unusedDiagnosticProbe struct{}

func (unusedDiagnosticProbe) DiagnoseMCP(context.Context, mcpcmd.Revision) mcpcmd.DiagnosticResult {
	return mcpcmd.DiagnosticResult{Outcome: mcpcmd.DiagnosticFailed}
}
