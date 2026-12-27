package balda

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"github.com/baldaworks/balda/internal/apps/balda/usercmd"

	"github.com/baldaworks/balda/internal/apps/backoffice"
	"github.com/baldaworks/balda/internal/apps/balda/catalogapp"
	"github.com/baldaworks/balda/internal/apps/balda/commandcmd"
	"github.com/baldaworks/balda/internal/apps/balda/httpfx"
	"github.com/baldaworks/balda/internal/apps/balda/mcpbridge"
	"github.com/baldaworks/balda/internal/apps/balda/mcpfx"
	"github.com/baldaworks/balda/internal/apps/balda/mcpmanage"
	"github.com/baldaworks/balda/internal/apps/balda/state"
	"github.com/baldaworks/balda/internal/apps/balda/statetest"
	"github.com/baldaworks/runtime/v2/agentconfig"
	"github.com/baldaworks/runtime/v2/appconfig"
	"github.com/baldaworks/runtime/v2/mcpregistry"
	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
)

const sharedTestBasePath = "/balda"

// These HTTP fixtures need a ready administrator. Login and password policy
// have separate coverage in Backoffice and userpassword.
func seedBackofficeAdmin(t *testing.T, provider state.Provider) string {
	t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte("correct horse battery staple"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	user := usercmd.User{
		ID: uuid.NewString(), DisplayName: usercmd.PrimaryUsername, Username: usercmd.PrimaryUsername,
		NormalizedUsername: usercmd.PrimaryUsername, Status: usercmd.StatusActive, Role: usercmd.RoleAdministrator,
		Credential: usercmd.Credential{State: usercmd.CredentialStateActive, Version: 1},
		Primary:    true, Version: 1, CreatedAt: now, UpdatedAt: now,
	}
	audit := usercmd.AuditEvent{
		ID: uuid.NewString(), Action: usercmd.AuditActionCredentialChanged, Outcome: usercmd.AuditOutcomeSucceeded,
		TargetType: usercmd.AuditTargetUser, TargetID: user.ID, Source: "test", OccurredAt: now,
	}
	secret := usercmd.CredentialSecret{UserID: user.ID, PasswordHash: string(hash)}
	if err := provider.Users().CreateUser(t.Context(), user, secret, audit); err != nil {
		t.Fatal(err)
	}
	return user.ID
}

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

func TestBackofficeRuntimeConfigRejectsInvalidSharedHTTPBeforeStartup(t *testing.T) {
	cfg := BaldaConfig{HTTP: HTTPConfig{BaseURL: "https://balda.example.com/extra"}}
	_, err := backofficeRuntimeConfig(cfg, appconfig.RuntimeConfig{}, "", state.DatabaseConfig{})
	if err == nil || !strings.Contains(err.Error(), "balda.http.base_url") {
		t.Fatalf("invalid shared origin error = %v", err)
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
	_, browser := beginCoreBrowserOAuth(t, core, token, request)
	authorizationURL, err := url.Parse(browser.AuthorizationURL)
	if err != nil {
		t.Fatal(err)
	}
	const callbackURL = "https://balda.example.com/balda/backoffice/mcp/oauth/callback"
	if got := authorizationURL.Query().Get("redirect_uri"); got != callbackURL {
		t.Fatalf("issued OAuth redirect_uri = %q, want %q", got, callbackURL)
	}
	callbackLocation := approveFixtureOAuth(t, issuer, browser)
	if callbackLocation.Scheme+"://"+callbackLocation.Host+callbackLocation.Path != callbackURL {
		t.Fatalf("issuer callback location = %q", callbackLocation.String())
	}
	callback := callCoreBrowserOAuthCallback(handler, callbackLocation, browser)
	if callback.Code != http.StatusSeeOther || !strings.HasPrefix(callback.Header().Get("Location"), "/mcp/oauth/return?") || !strings.Contains(callback.Header().Get("Location"), "result=authorized_pending") {
		t.Fatalf("shared OAuth callback = %d, Location %q", callback.Code, callback.Header().Get("Location"))
	}
}

func TestBackofficeRuntimeConfigUsesSharedDatabaseAndSafeCapabilities(t *testing.T) {
	database := state.DatabaseConfig{Type: "sqlite", SQLite: state.SQLiteConfig{Path: "/tmp/balda-test.db"}}
	cfg := BaldaConfig{}
	cfg.Telegram.Token = "secret-telegram-token"
	cfg.Webhooks.Enabled = true
	cfg.Webhooks.Routes = map[string]WebhookRouteConfig{"example": {PromptTemplate: "secret prompt"}}
	cfg.Mattermost = MattermostConfig{Enabled: true, ServerURL: "https://mattermost.example", Token: "secret-mattermost-token", CommandsEnabled: true, CommandsListenAddr: "127.0.0.1:8094", CommandsPath: "/mattermost/commands", CommandsToken: "secret-command-token"}
	resolved, err := backofficeRuntimeConfig(cfg, appconfig.RuntimeConfig{}, "", database)
	if err != nil {
		t.Fatal(err)
	}
	if resolved.Database.SQLite.Path != database.SQLite.Path {
		t.Fatalf("database path = %q, want %q", resolved.Database.SQLite.Path, database.SQLite.Path)
	}
	if !resolved.Balda.Telegram.Enabled || resolved.Balda.Webhooks.RouteCount != 1 {
		t.Fatalf("capability projection = %+v", resolved.Balda)
	}
	if !resolved.Balda.Mattermost.Enabled || !resolved.Balda.Mattermost.CommandsEnabled || resolved.Balda.Mattermost.ServerURL != cfg.Mattermost.ServerURL {
		t.Fatalf("Mattermost capability projection = %+v", resolved.Balda.Mattermost)
	}
}

func TestBackofficeRuntimeConfigProjectsOperationalConfig(t *testing.T) {
	t.Parallel()
	basePath := sharedTestBasePath
	runtimeCfg := appconfig.RuntimeConfig{Providers: map[string]agentconfig.Config{
		"primary": {
			Type:     agentconfig.AgentTypeCodexACP,
			CodexACP: &agentconfig.ACPConfig{Model: "gpt-6-sol", ReasoningEffort: "high"},
		},
		"fallback": {
			Type:       agentconfig.AgentTypePool,
			PoolConfig: &agentconfig.PoolConfig{Members: []string{"primary"}},
		},
	}}
	tests := []struct {
		name           string
		provider       string
		baseURL        string
		callbacks      bool
		wantProvider   backoffice.AgentConfig
		wantTelegram   string
		wantSlack      string
		wantMattermost string
	}{
		{
			name:     "explicit public origin",
			provider: "primary", baseURL: "https://bots.example.test", callbacks: true,
			wantProvider:   backoffice.AgentConfig{ProviderID: "primary", ProviderType: "codex_acp", Profile: "production", Model: "gpt-6-sol", ReasoningEffort: "high", GlobalInstruction: "operate safely"},
			wantTelegram:   "https://bots.example.test/balda/gateway/telegram/webhook",
			wantSlack:      "https://bots.example.test/balda/gateway/slack/events",
			wantMattermost: "https://bots.example.test/balda/gateway/mattermost/commands",
		},
		{
			name:     "root relative without explicit origin",
			provider: "primary", callbacks: true,
			wantProvider:   backoffice.AgentConfig{ProviderID: "primary", ProviderType: "codex_acp", Profile: "production", Model: "gpt-6-sol", ReasoningEffort: "high", GlobalInstruction: "operate safely"},
			wantTelegram:   "/balda/gateway/telegram/webhook",
			wantSlack:      "/balda/gateway/slack/events",
			wantMattermost: "/balda/gateway/mattermost/commands",
		},
		{
			name:         "pool and disabled callbacks",
			provider:     "fallback",
			wantProvider: backoffice.AgentConfig{ProviderID: "fallback", ProviderType: "pool", Profile: "production", GlobalInstruction: "operate safely"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := BaldaConfig{
				Provider: tt.provider, GlobalInstruction: "operate safely",
				HTTP:       HTTPConfig{BaseURL: tt.baseURL, BasePath: &basePath},
				Telegram:   TelegramConfig{Token: "secret", FormattingMode: "markdown", Webhook: WebhookConfig{Enabled: tt.callbacks}},
				Zulip:      ZulipConfig{Webhook: ZulipWebhookConfig{Enabled: tt.callbacks}},
				Slack:      SlackConfig{IncludePrivateChannels: true, Agent: SlackAgentConfig{Enabled: tt.callbacks, EnableStreaming: false, SuggestedPrompts: true}},
				Mattermost: MattermostConfig{Enabled: true, ServerURL: "https://user:secret@mattermost.example/team?token=secret#fragment", CommandsEnabled: tt.callbacks},
			}
			resolved, err := backofficeRuntimeConfig(cfg, runtimeCfg, "production", state.DatabaseConfig{})
			if err != nil {
				t.Fatal(err)
			}
			if resolved.Agent != tt.wantProvider {
				t.Fatalf("agent projection = %+v, want %+v", resolved.Agent, tt.wantProvider)
			}
			if resolved.Balda.Telegram.Webhook.CallbackURL != tt.wantTelegram || resolved.Balda.Slack.Agent.EventsCallbackURL != tt.wantSlack || resolved.Balda.Mattermost.CommandsCallbackURL != tt.wantMattermost {
				t.Fatalf("callback projection = telegram %q, slack %q, mattermost %q", resolved.Balda.Telegram.Webhook.CallbackURL, resolved.Balda.Slack.Agent.EventsCallbackURL, resolved.Balda.Mattermost.CommandsCallbackURL)
			}
			if got := resolved.Balda.Mattermost.ServerURL; got != "https://mattermost.example/team" {
				t.Fatalf("sanitized Mattermost URL = %q", got)
			}
			if !resolved.Balda.Slack.Agent.IncludePrivateChannels || !resolved.Balda.Slack.Agent.SuggestedPrompts || resolved.Balda.Slack.Agent.EnableStreaming {
				t.Fatalf("Slack Agent behavior = %+v", resolved.Balda.Slack.Agent)
			}
		})
	}
}

func TestBackofficeRuntimeConfigDefersManagedAgentProviderResolution(t *testing.T) {
	resolved, err := backofficeRuntimeConfig(BaldaConfig{Provider: "managed"}, appconfig.RuntimeConfig{}, "default", state.DatabaseConfig{})
	if err != nil {
		t.Fatalf("backofficeRuntimeConfig() error = %v", err)
	}
	if resolved.Agent.ProviderID != "managed" || resolved.Agent.ProviderType != "" {
		t.Fatalf("agent projection = %+v, want unresolved managed provider", resolved.Agent)
	}
}
