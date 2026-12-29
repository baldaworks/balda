//go:build e2e

package balda

import (
	"encoding/base64"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	baldaagent "github.com/baldaworks/balda/core/internal/apps/balda/agent"
	"github.com/baldaworks/balda/core/internal/apps/balda/catalogapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/mcpbackofficeapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/mcpfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/mcpmanage"
	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
	"github.com/baldaworks/runtime/v2/agentconfig"
	runtimeconfig "github.com/baldaworks/runtime/v2/appconfig"
	"github.com/baldaworks/runtime/v2/mcpregistry"
	"go.uber.org/fx"

	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"github.com/baldaworks/balda/core/internal/apps/balda/state"
	"github.com/baldaworks/balda/core/internal/apps/balda/statetest"

	"github.com/baldaworks/balda/core/internal/apps/backoffice"
	"github.com/baldaworks/balda/core/internal/apps/balda/mcpbridge"
	"github.com/baldaworks/balda/core/internal/apps/balda/mcpcmd"
)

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
			p, err := state.NewSQLiteProvider(t.Context(), statetest.SeedSQLite(t, filepath.Join(dir, "state.db")))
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
			seedBackofficeAdmin(t, p)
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
				callback := callCoreBrowserOAuthCallback(handler, approveFixtureOAuth(t, issuer, launchFixtureOAuth(t, handler, browser)))
				location, err := url.Parse(callback.Header().Get("Location"))
				if err != nil || callback.Code != http.StatusSeeOther || location.Path != "/mcp/oauth/return" || location.Query().Get("result") != "authorized_pending" {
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
