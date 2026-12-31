//go:build integration

package balda

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"

	"os"
	"strings"
	"testing"
	"time"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"

	"github.com/baldaworks/balda/core/internal/apps/backoffice"
	"github.com/baldaworks/balda/core/internal/apps/balda/catalogapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/commandcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/httpfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/mcpbridge"
	"github.com/baldaworks/balda/core/internal/apps/balda/mcpfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/mcpmanage"
	"github.com/baldaworks/balda/core/internal/apps/balda/state"
	"github.com/baldaworks/balda/core/internal/apps/balda/statetest"
	"github.com/baldaworks/runtime/v2/agentconfig"
	"github.com/baldaworks/runtime/v2/appconfig"
	"github.com/baldaworks/runtime/v2/mcpregistry"
)

func TestBackofficeSharedHandlerContribution(t *testing.T) {
	started := time.Now()
	basePath := sharedTestBasePath
	cfg := BaldaConfig{
		Backoffice: backoffice.ServerConfig{ListenAddr: "127.0.0.1:19095", PublicURL: "https://legacy.example.test", BasePath: "/old"},
		HTTP:       HTTPConfig{ListenAddr: testHTTPListenAddr, BaseURL: "https://balda.example.com", BasePath: &basePath},
	}
	provider, err := state.NewSQLiteProvider(t.Context(), statetest.TempSQLite(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = provider.Close() })
	config, err := backofficeRuntimeConfig(cfg, appconfig.RuntimeConfig{}, "", state.DatabaseConfig{})
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := backoffice.NewRuntime(config, provider)
	if err != nil {
		t.Fatal(err)
	}
	seedBackofficeAdmin(t, provider)
	handler, err := backofficeSharedHandler(t.Context(), runtime, cfg)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := httpfx.NewRegistry(sharedTestBasePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.AddBackoffice("backoffice", handler); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("BALDA_TEST_TIMING") == "1" {
		t.Logf("BALDA_FIXTURE_READY %s", time.Since(started))
	}
	for _, check := range []struct {
		path string
		want int
	}{
		{path: "/balda/backoffice/login", want: http.StatusFound},
		{path: "/old/login", want: http.StatusNotFound},
		{path: "/balda/webhooks/orders", want: http.StatusNotFound},
	} {
		response := httptest.NewRecorder()
		registry.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, check.path, nil))
		if response.Code != check.want {
			t.Errorf("GET %s = %d, want %d", check.path, response.Code, check.want)
		}
		if check.want == http.StatusFound && response.Header().Get("Location") != "/login" {
			t.Errorf("GET %s has wrong browser mount", check.path)
		}
	}
}

func TestSharedBackofficeMCPBrowserOAuthUsesSharedCallback(t *testing.T) {
	issuer := newBackofficeOAuthIssuer(t, "http")
	t.Cleanup(issuer.server.Close)
	provider, err := state.NewSQLiteProvider(t.Context(), statetest.TempSQLite(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = provider.Close() })
	credentials, err := newMCPService(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	bridge := mcpbridge.New(nil, nil)
	if err := bridge.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = bridge.Close(context.Background()) })
	catalog, err := catalogapp.NewRuntime(t.TempDir(), "", "", provider, nil, nil, mcpregistry.New(nil), commandcmd.NewRegistry(), credentials, bridge)
	if err != nil {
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
	definitions, err := mcpmanage.NewDefinitions(credentials, mcpfx.NewDefinitionStore(provider.MCP()), mcpfx.NewConfiguredDefinitions(nil, map[string]agentconfig.Config{"hosted": {}}, "hosted", nil), catalog, probe, unusedDiagnosticProbe{})
	if err != nil {
		t.Fatal(err)
	}
	grants, err := mcpmanage.NewGrants(credentials, mcpfx.NewGrantStore(provider.MCP()), mcpfx.NewOAuthProvider(issuer.server.Client()))
	if err != nil {
		t.Fatal(err)
	}
	basePath := sharedTestBasePath
	cfg := BaldaConfig{Backoffice: backoffice.ServerConfig{ListenAddr: "127.0.0.1:19095", PublicURL: "https://legacy.example.test", BasePath: "/old"}, HTTP: HTTPConfig{ListenAddr: testHTTPListenAddr, BaseURL: "https://balda.example.com", BasePath: &basePath}}
	sharedMCP, sharedFlow, err := newSharedBackofficeMCP(cfg, grants, definitions, catalog)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sharedFlow.Close)
	runtimeConfig, err := backofficeRuntimeConfig(cfg, appconfig.RuntimeConfig{}, "", state.DatabaseConfig{})
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := backoffice.NewRuntime(runtimeConfig, provider)
	if err != nil {
		t.Fatal(err)
	}
	seedBackofficeAdmin(t, provider)
	if err := runtime.ConfigureMCPOperations(sharedMCP); err != nil {
		t.Fatal(err)
	}
	if err := runtime.ConfigureMCPAuthorizations(sharedMCP); err != nil {
		t.Fatal(err)
	}
	handler, err := backofficeSharedHandler(t.Context(), runtime, cfg)
	if err != nil {
		t.Fatal(err)
	}
	core, err := runtime.CoreHandler()
	if err != nil {
		t.Fatal(err)
	}
	token, err := runtime.CreateServiceAccount(t.Context(), "oauth-fixture", usercmd.RoleAdministrator)
	if err != nil {
		t.Fatal(err)
	}
	request := &coreapi.MCPBeginAuthorization{
		Flow: coreapi.MCPBeginAuthorizationFlowBrowser, ClientID: oauthBrowserClientID,
		ClientAuthMethod: coreapi.MCPBeginAuthorizationClientAuthMethodNone,
		Scopes:           []string{"tools:read"},
		Definition: coreapi.NewOptMCPConnectionForm(coreapi.MCPConnectionForm{
			PublicID: "worker", ExpectedVersion: "0", Transport: coreapi.MCPTransportHTTP,
			URL: issuer.server.URL + "/mcp", TargetsAll: true,
		}),
	}
	started, browser := beginCoreBrowserOAuth(t, core, token, request)
	authorizationURL := launchFixtureOAuth(t, handler, browser)
	const callbackURL = "https://balda.example.com/balda/backoffice/mcp/oauth/callback"
	if got := authorizationURL.Query().Get("redirect_uri"); got != callbackURL {
		t.Fatalf("issued OAuth redirect_uri = %q, want %q", got, callbackURL)
	}
	callbackLocation := approveFixtureOAuth(t, issuer, authorizationURL)
	if callbackLocation.Scheme+"://"+callbackLocation.Host+callbackLocation.Path != callbackURL {
		t.Fatalf("issuer callback location = %q", callbackLocation.String())
	}
	callback := callCoreBrowserOAuthCallback(handler, callbackLocation)
	if callback.Code != http.StatusSeeOther || !strings.HasPrefix(callback.Header().Get("Location"), "/mcp/oauth/return?") || !strings.Contains(callback.Header().Get("Location"), "result=authorized_pending") {
		t.Fatalf("shared OAuth callback = %d, Location %q", callback.Code, callback.Header().Get("Location"))
	}

	poll := httptest.NewRequest(http.MethodGet, "/mcp/oauth/device/"+started.ID, nil)
	poll.Header.Set("Authorization", "Bearer "+token)
	status := httptest.NewRecorder()
	core.ServeHTTP(status, poll)
	var progress coreapi.MCPDeviceStatus
	if status.Code != http.StatusOK || json.Unmarshal(status.Body.Bytes(), &progress) != nil || string(progress.Status) != "authorized" || progress.ConnectionID != started.ConnectionID {
		t.Fatalf("initiator did not see authorization, status %d", status.Code)
	}
	replay := callCoreBrowserOAuthCallback(handler, callbackLocation)
	if replay.Header().Get("Location") != "/mcp/oauth/return?result=ended" || issuer.exchanges.Load() != 1 {
		t.Fatal("callback must exchange exactly once")
	}
}
