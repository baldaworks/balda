//go:build unit || (!integration && !e2e)

package balda

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/channel/webhook"
	baldaexecution "github.com/baldaworks/balda/core/internal/apps/balda/execution"
	"github.com/baldaworks/balda/core/internal/apps/balda/paths"
	"github.com/baldaworks/runtime/v2/agentconfig"
	runtimeconfig "github.com/baldaworks/runtime/v2/appconfig"
)

var (
	_ = os.Getwd
	_ = filepath.Clean
	_ = paths.ConfigPath
)

func TestValidateBaldaMCPConfiguration_AllowsCurrentBuiltInServerUsage(t *testing.T) {
	normaCfg := runtimeconfig.RuntimeConfig{
		Providers: map[string]agentconfig.Config{
			"root": {MCPServers: []string{"balda"}},
		},
		MCPServers: map[string]agentconfig.MCPServerConfig{
			"custom": {Type: agentconfig.MCPServerTypeHTTP, URL: "http://example.com/mcp"},
		},
	}

	if err := validateBaldaMCPConfiguration(normaCfg); err != nil {
		t.Fatalf("validateBaldaMCPConfiguration() error = %v, want nil", err)
	}
}

func TestValidateSessionInstructionsConfig(t *testing.T) {
	t.Parallel()

	if err := validateSessionInstructionsConfig(SessionInstructionsConfig{}); err != nil {
		t.Fatalf("validateSessionInstructionsConfig() default error = %v", err)
	}
	if err := validateSessionInstructionsConfig(SessionInstructionsConfig{MaxTotalBytes: 1024}); err != nil {
		t.Fatalf("validateSessionInstructionsConfig() configured error = %v", err)
	}
	err := validateSessionInstructionsConfig(SessionInstructionsConfig{MaxTotalBytes: -1})
	if err == nil || !strings.Contains(err.Error(), "max_total_bytes must not be negative") {
		t.Fatalf("validateSessionInstructionsConfig() error = %v, want negative limit rejection", err)
	}
}

func TestValidateBaldaMCPConfiguration_RejectsReservedCustomServerIDs(t *testing.T) {
	normaCfg := runtimeconfig.RuntimeConfig{
		Providers: map[string]agentconfig.Config{
			"root": {},
		},
		MCPServers: map[string]agentconfig.MCPServerConfig{
			"balda": {Type: agentconfig.MCPServerTypeHTTP, URL: "http://example.com/mcp"},
		},
	}

	err := validateBaldaMCPConfiguration(normaCfg)
	if err == nil {
		t.Fatal("validateBaldaMCPConfiguration() error = nil, want non-nil")
	}
	if !strings.Contains(err.Error(), "runtime.mcp_servers.balda is reserved for the built-in balda MCP server") {
		t.Fatalf("missing reserved balda error: %v", err)
	}
}

func TestValidateSessionPersistence(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		in      string
		want    string
		wantErr bool
	}{
		{name: "default empty", in: "", want: sessionPersistenceSQLite},
		{name: "trimmed memory", in: "  MEMORY ", want: sessionPersistenceMemory},
		{name: "sqlite", in: "sqlite", want: sessionPersistenceSQLite},
		{name: "invalid", in: "gorm", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := validateSessionPersistence(tt.in)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("validateSessionPersistence(%q) error = nil, want non-nil", tt.in)
				}
				return
			}
			if err != nil {
				t.Fatalf("validateSessionPersistence(%q) error = %v", tt.in, err)
			}
			if got != tt.want {
				t.Fatalf("validateSessionPersistence(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestValidateRuntimeConfigLint_AllowsAlwaysOnRuntimeConfig(t *testing.T) {
	t.Parallel()

	if err := validateExecutionConfigLint(baldaexecution.Config{
		Commands: baldaexecution.CommandConfig{
			Stream:   "BALDA_COMMANDS",
			Consumer: "BALDA_WORKER_COMMANDS",
		},
		Events: baldaexecution.EventStreamConfig{Stream: "BALDA_EVENTS"},
		DLQ:    baldaexecution.DLQConfig{Stream: "BALDA_DLQ"},
	}, "127.0.0.1:8095", webhook.Config{}); err != nil {
		t.Fatalf("validateExecutionConfigLint() error = %v, want nil", err)
	}
}

func TestValidateRuntimeConfigLint_RejectsInvalidAndDuplicateRuntimeNames(t *testing.T) {
	t.Parallel()

	err := validateExecutionConfigLint(baldaexecution.Config{
		Commands: baldaexecution.CommandConfig{
			Stream:   "BALDA COMMANDS",
			Consumer: "BALDA_EVENT_PROJECTOR",
		},
		Events: baldaexecution.EventStreamConfig{Stream: "BALDA_EVENTS"},
		DLQ:    baldaexecution.DLQConfig{Stream: "BALDA_EVENTS"},
	}, "127.0.0.1:8095", webhook.Config{})
	if err == nil {
		t.Fatal("validateExecutionConfigLint() error = nil, want non-nil")
	}
	markers := []string{
		`balda.execution.commands.stream must match "^[A-Za-z0-9_-]+$"`,
		"balda.execution.commands.stream, balda.execution.events.stream, and balda.execution.dlq.stream must be distinct",
		"balda.execution.commands.consumer must differ from balda.execution.events.consumer",
	}
	for _, marker := range markers {
		if !strings.Contains(err.Error(), marker) {
			t.Fatalf("validateExecutionConfigLint() error = %v, want marker %q", err, marker)
		}
	}
}

func TestValidateRuntimeConfigLint_RejectsPublicWebhookWithoutRouteAuth(t *testing.T) {
	t.Parallel()

	err := validateExecutionConfigLint(baldaexecution.Config{
		Commands: baldaexecution.CommandConfig{
			Stream:   "BALDA_COMMANDS",
			Consumer: "BALDA_WORKER_COMMANDS",
		},
		Events: baldaexecution.EventStreamConfig{Stream: "BALDA_EVENTS"},
		DLQ:    baldaexecution.DLQConfig{Stream: "BALDA_DLQ"},
	}, "0.0.0.0:8095", webhook.Config{
		Enabled:    true,
		ListenAddr: "127.0.0.1:8090",
		Routes: map[string]webhook.RouteConfig{
			"release": {
				Auth: webhook.RouteAuthConfig{Type: "none"},
			},
		},
	})
	if err == nil {
		t.Fatal("validateExecutionConfigLint() error = nil, want non-nil")
	}
	if !strings.Contains(err.Error(), "balda.http.listen_addr") || !strings.Contains(err.Error(), "must configure auth.type=header") {
		t.Fatalf("validateExecutionConfigLint() error = %v, want auth marker", err)
	}
}

func TestValidateRuntimeConfigLint_AllowsLoopbackWebhookWithoutRouteAuth(t *testing.T) {
	t.Parallel()

	err := validateExecutionConfigLint(baldaexecution.Config{
		Commands: baldaexecution.CommandConfig{
			Stream:   "BALDA_COMMANDS",
			Consumer: "BALDA_WORKER_COMMANDS",
		},
		Events: baldaexecution.EventStreamConfig{Stream: "BALDA_EVENTS"},
		DLQ:    baldaexecution.DLQConfig{Stream: "BALDA_DLQ"},
	}, "127.0.0.1:8095", webhook.Config{
		Enabled:    true,
		ListenAddr: "127.0.0.1:8090",
		Routes: map[string]webhook.RouteConfig{
			"release": {
				Auth: webhook.RouteAuthConfig{Type: "none"},
			},
		},
	})
	if err != nil {
		t.Fatalf("validateExecutionConfigLint() error = %v, want nil", err)
	}
}

func TestValidateZulipConfigRequiresWebhookAuthAndReplyCredentials(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		cfg       ZulipConfig
		wantError string
	}{
		{
			name:      "disabled",
			cfg:       ZulipConfig{},
			wantError: "",
		},
		{
			name: "missing token",
			cfg: ZulipConfig{
				ServerURL: "https://zulip.example.com",
				BotEmail:  "bot@example.com",
				APIKey:    "key",
				Webhook:   ZulipWebhookConfig{Enabled: true},
			},
			wantError: "webhook_token",
		},
		{
			name: "missing reply credentials",
			cfg: ZulipConfig{
				WebhookToken: "token",
				Webhook:      ZulipWebhookConfig{Enabled: true},
			},
			wantError: "server_url",
		},
		{
			name: "invalid webhook path",
			cfg: ZulipConfig{
				ServerURL:    "https://zulip.example.com",
				BotEmail:     "bot@example.com",
				APIKey:       "key",
				WebhookToken: "token",
				Webhook: ZulipWebhookConfig{
					Enabled: true,
					Path:    "zulip/webhook",
				},
			},
			wantError: "webhook.path",
		},
		{
			name: "valid",
			cfg: ZulipConfig{
				ServerURL:    "https://zulip.example.com",
				BotEmail:     "bot@example.com",
				APIKey:       "key",
				WebhookToken: "token",
				Webhook:      ZulipWebhookConfig{Enabled: true},
			},
			wantError: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := validateZulipConfig(tt.cfg)
			if tt.wantError == "" {
				if err != nil {
					t.Fatalf("validateZulipConfig() error = %v, want nil", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("validateZulipConfig() error = nil, want marker %q", tt.wantError)
			}
			if !strings.Contains(err.Error(), tt.wantError) {
				t.Fatalf("validateZulipConfig() error = %v, want marker %q", err, tt.wantError)
			}
		})
	}
}

func TestValidateMattermostConfig(t *testing.T) {
	valid := MattermostConfig{
		Enabled:         true,
		ServerURL:       "https://mattermost.example.test",
		Token:           "bot-token",
		BotUserID:       "bot-user",
		BotUsername:     "balda",
		CommandsEnabled: true,
		CommandsToken:   "command-token",
	}
	if err := validateMattermostConfig(valid); err != nil {
		t.Fatalf("validateMattermostConfig(valid) error = %v", err)
	}

	withoutTransport := valid
	withoutTransport.Enabled = false
	if err := validateMattermostConfig(withoutTransport); err == nil {
		t.Fatal("validateMattermostConfig() error = nil when commands are enabled without the transport")
	}

	withoutCommandToken := valid
	withoutCommandToken.CommandsToken = ""
	if err := validateMattermostConfig(withoutCommandToken); err == nil {
		t.Fatal("validateMattermostConfig() error = nil when commands token is empty")
	}

	withoutBotUsername := valid
	withoutBotUsername.BotUsername = ""
	if err := validateMattermostConfig(withoutBotUsername); err == nil {
		t.Fatal("validateMattermostConfig() error = nil when bot username is empty")
	}
}

func TestValidateSlackConfig(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		cfg       SlackConfig
		wantError string
	}{
		{name: "disabled", cfg: SlackConfig{}, wantError: ""},
		{name: "missing bot token", cfg: SlackConfig{Enabled: true, SigningSecret: "secret"}, wantError: "bot_token"},
		{name: "missing signing secret", cfg: SlackConfig{Enabled: true, BotToken: "xoxb-token"}, wantError: "signing_secret"},
		{
			name: "valid slack agent without app token",
			cfg: SlackConfig{
				BotToken:      "xoxb-token",
				SigningSecret: "secret",
				Agent: SlackAgentConfig{
					Enabled: true,
				},
			},
			wantError: "",
		},
		{
			name: "invalid slack agent events path",
			cfg: SlackConfig{
				BotToken:      "xoxb-token",
				SigningSecret: "secret",
				Agent: SlackAgentConfig{
					Enabled:    true,
					EventsPath: "slack/agent/events",
				},
			},
			wantError: "agent.events_path",
		},
		{
			name: "slack agent path must differ from legacy slack path",
			cfg: SlackConfig{
				Enabled:       true,
				BotToken:      "xoxb-token",
				SigningSecret: "secret",
				EventsPath:    "/slack/events",
				Agent: SlackAgentConfig{
					Enabled:    true,
					EventsPath: "/slack/events",
				},
			},
			wantError: "must differ",
		},
		{
			name: "slack agent command path must differ from agent events path",
			cfg: SlackConfig{
				BotToken:      "xoxb-token",
				SigningSecret: "secret",
				CommandsPath:  "/same",
				Agent: SlackAgentConfig{
					Enabled:    true,
					EventsPath: "/same",
				},
			},
			wantError: "must differ",
		},
		{
			name: "invalid events path",
			cfg: SlackConfig{
				Enabled:       true,
				BotToken:      "xoxb-token",
				SigningSecret: "secret",
				EventsPath:    "slack/events",
			},
			wantError: "events_path",
		},
		{
			name: "invalid commands path",
			cfg: SlackConfig{
				Enabled:       true,
				BotToken:      "xoxb-token",
				SigningSecret: "secret",
				CommandsPath:  "slack/commands",
			},
			wantError: "commands_path",
		},
		{
			name: "valid legacy slack configuration",
			cfg: SlackConfig{
				Enabled:       true,
				BotToken:      "xoxb-token",
				SigningSecret: "secret",
			},
			wantError: "",
		},
		{
			name: "valid slack agent only",
			cfg: SlackConfig{
				BotToken:      "xoxb-token",
				SigningSecret: "secret",
				Agent: SlackAgentConfig{
					Enabled:    true,
					EventsPath: "/slack/agent/events",
				},
			},
			wantError: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := validateSlackConfig(tt.cfg)
			if tt.wantError == "" {
				if err != nil {
					t.Fatalf("validateSlackConfig() error = %v, want nil", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("validateSlackConfig() error = nil, want marker %q", tt.wantError)
			}
			if !strings.Contains(err.Error(), tt.wantError) {
				t.Fatalf("validateSlackConfig() error = %v, want marker %q", err, tt.wantError)
			}
		})
	}
}

func TestNormalizedSlackAgentCapabilitiesReflectHTTPReadiness(t *testing.T) {
	t.Parallel()
	ready := normalizedSlackAgentCapabilities(SlackConfig{
		BotToken:      "xoxb-token",
		SigningSecret: "secret",
		Agent: SlackAgentConfig{
			Enabled:          true,
			EventsPath:       "/slack/agent/events",
			EnableStreaming:  true,
			SuggestedPrompts: true,
		},
	})
	if !ready.Enabled || !ready.HTTPEvents || !ready.Status || !ready.Streaming || !ready.Questions || !ready.Wait || !ready.SuggestedPrompts {
		t.Fatalf("ready capabilities = %+v", ready)
	}
	notReady := normalizedSlackAgentCapabilities(SlackConfig{Agent: SlackAgentConfig{Enabled: true, EnableStreaming: true}})
	if !notReady.Enabled || notReady.HTTPEvents || notReady.Status || notReady.Streaming {
		t.Fatalf("not-ready capabilities = %+v", notReady)
	}
	if got, want := slackAgentEndpoint(SlackAgentConfig{}), ":8092/slack/agent/events"; got != want {
		t.Fatalf("slackAgentEndpoint() = %q, want %q", got, want)
	}
}

func TestBuildInboundWebhookConfig(t *testing.T) {
	t.Parallel()

	cfg := BaldaConfig{
		Webhooks: WebhooksConfig{
			Enabled:    true,
			ListenAddr: " 127.0.0.1:8091 ",
			Routes: map[string]WebhookRouteConfig{
				"webhook1": {

					PromptTemplate: " {{.RawBody}} ",
					Envelope: WebhookRouteEnvelopeConfig{
						ReportTo: &WebhookRouteEnvelopeTargetConfig{
							Target: " managed_alias ",
							Key:    " main_chat ",
						},
					},
					Auth: WebhookRouteAuthConfig{
						Type:   " header ",
						Header: " X-Test-Auth ",
						Value:  " s3cr3t ",
					},
					Dedupe: WebhookRouteDedupeConfig{
						Source: " header ",
						Header: " X-Event-ID ",
					},
				},
			},
		},
	}

	got := buildInboundWebhookConfig(cfg)
	want := webhook.Config{
		Enabled:    true,
		ListenAddr: "127.0.0.1:8091",
		Routes: map[string]webhook.RouteConfig{
			"webhook1": {

				PromptTemplate: "{{.RawBody}}",
				Envelope: webhook.RouteEnvelopeConfig{
					ReportTo: &webhook.RouteTargetConfig{
						Target: "managed_alias",
						Key:    "main_chat",
					},
				},
				Auth: webhook.RouteAuthConfig{
					Type:   "header",
					Header: "X-Test-Auth",
					Value:  "s3cr3t",
				},
				Dedupe: webhook.RouteDedupeConfig{
					Source: "header",
					Header: "X-Event-ID",
				},
			},
		},
	}

	if got.Enabled != want.Enabled {
		t.Fatalf("Enabled = %t, want %t", got.Enabled, want.Enabled)
	}
	if got.ListenAddr != want.ListenAddr {
		t.Fatalf("ListenAddr = %q, want %q", got.ListenAddr, want.ListenAddr)
	}
	if len(got.Routes) != len(want.Routes) {
		t.Fatalf("len(routes) = %d, want %d", len(got.Routes), len(want.Routes))
	}
	if !reflect.DeepEqual(got.Routes["webhook1"], want.Routes["webhook1"]) {
		t.Fatalf("route mismatch: got %+v want %+v", got.Routes["webhook1"], want.Routes["webhook1"])
	}
}

func TestBuildInboundWebhookConfig_UsesSecretEnvAuthValue(t *testing.T) {
	t.Setenv("BALDA_WEBHOOK_AUTH_VALUE", "from-env")
	cfg := BaldaConfig{
		Webhooks: WebhooksConfig{
			Enabled: true,
			Routes: map[string]WebhookRouteConfig{
				"webhook1": {

					PromptTemplate: "{{.RawBody}}",
					Auth: WebhookRouteAuthConfig{
						Type:      "header",
						Header:    "X-Auth",
						SecretEnv: "BALDA_WEBHOOK_AUTH_VALUE",
					},
				},
			},
		},
	}

	got := buildInboundWebhookConfig(cfg)
	route := got.Routes["webhook1"]
	if route.Auth.Value != "from-env" {
		t.Fatalf("auth value = %q, want from-env", route.Auth.Value)
	}
}

func TestResolveWorkspaceBaseBranch_EnabledRequiresResolvableBranch(t *testing.T) {
	ctx := context.Background()
	workingDir := t.TempDir()
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(workingDir))

	if _, _, err := resolveWorkspaceBaseBranch(ctx, workingDir, "", true); err == nil {
		t.Fatal("resolveWorkspaceBaseBranch returned nil error for non-git workspace-enabled config")
	}
}

func TestResolveWorkspaceSessionsDir_DefaultWhenEmpty(t *testing.T) {
	got, err := resolveWorkspaceSessionsDir("")
	if err != nil {
		t.Fatalf("resolveWorkspaceSessionsDir() error = %v", err)
	}
	if got != "sessions" {
		t.Fatalf("resolveWorkspaceSessionsDir() = %q, want sessions", got)
	}
}

func TestResolveWorkspaceSessionsDir_RejectsInvalidPath(t *testing.T) {
	if _, err := resolveWorkspaceSessionsDir("custom/sessions"); err == nil {
		t.Fatal("resolveWorkspaceSessionsDir() error = nil, want non-nil")
	}
}

func TestResolveWorkspaceSessionsDir_AcceptsIdentifier(t *testing.T) {
	got, err := resolveWorkspaceSessionsDir("balda_sessions")
	if err != nil {
		t.Fatalf("resolveWorkspaceSessionsDir() error = %v", err)
	}
	if got != "balda_sessions" {
		t.Fatalf("resolveWorkspaceSessionsDir() = %q, want balda_sessions", got)
	}
}
