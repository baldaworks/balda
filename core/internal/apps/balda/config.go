package balda

import (
	"errors"
	"fmt"
	"math"
	"reflect"
	"strings"

	"github.com/baldaworks/balda/core/internal/apps/backoffice"
	"github.com/baldaworks/balda/core/internal/apps/balda/attachment"
	baldaeventbus "github.com/baldaworks/balda/core/internal/apps/balda/eventbus"
	"github.com/baldaworks/balda/core/internal/apps/balda/secrets"
	"github.com/baldaworks/balda/core/internal/apps/balda/state"
	"github.com/go-playground/validator/v10"
)

const (
	defaultAttachmentMaxFilesPerMessage = 10
	defaultAttachmentMaxFileBytes       = 25 << 20
	defaultAttachmentMaxTotalBytes      = 50 << 20
)

// Config holds the configuration for the Balda bot.
type Config struct {
	Balda BaldaConfig `mapstructure:"balda"`
}

// SecurityConfig owns application-wide security material. Features receive scoped
// protectors and must not add their own configured encryption roots.
type SecurityConfig struct {
	Key string `mapstructure:"key" json:"-" validate:"omitempty,encryption_key"`
}

// BaldaConfig holds the balda-specific configuration.
type BaldaConfig struct {
	Quickstart          string                    `mapstructure:"-"`
	Security            SecurityConfig            `mapstructure:"security"`
	Provider            string                    `mapstructure:"provider"`
	ACPStartupTimeout   string                    `mapstructure:"acp_startup_timeout"`
	HTTP                HTTPConfig                `mapstructure:"http"`
	Telegram            TelegramConfig            `mapstructure:"telegram"`
	Zulip               ZulipConfig               `mapstructure:"zulip"`
	Mattermost          MattermostConfig          `mapstructure:"mattermost"`
	Slack               SlackConfig               `mapstructure:"slack"`
	Webhooks            WebhooksConfig            `mapstructure:"webhooks"`
	Logger              LoggerConfig              `mapstructure:"logger"`
	WorkingDir          string                    `mapstructure:"working_dir"`
	StateDir            string                    `mapstructure:"state_dir"`
	Database            state.DatabaseConfig      `mapstructure:"database"`
	Backoffice          backoffice.ServerConfig   `mapstructure:"backoffice"`
	Sessions            SessionsConfig            `mapstructure:"sessions"`
	Memory              MemoryConfig              `mapstructure:"memory"`
	SessionMemory       SessionMemoryConfig       `mapstructure:"session_memory"`
	Permissions         PermissionsConfig         `mapstructure:"permissions"`
	Features            FeaturesConfig            `mapstructure:"features"`
	Goal                GoalConfig                `mapstructure:"goal"`
	NATS                baldaeventbus.Config      `mapstructure:"nats"`
	Execution           ExecutionConfig           `mapstructure:"execution"`
	Scheduler           SchedulerConfig           `mapstructure:"scheduler"`
	Workspace           WorkspaceConfig           `mapstructure:"workspace"`
	MCPServers          []string                  `mapstructure:"mcp_servers"`
	MCPManagement       MCPManagementConfig       `mapstructure:"mcp_management"`
	GlobalInstruction   string                    `mapstructure:"global_instruction"`
	SessionInstructions SessionInstructionsConfig `mapstructure:"session_instructions"`
}

// MCPManagementConfig retains the obsolete field only so configuration can
// reject a second configured root. It is never an active key source.
type MCPManagementConfig struct {
	CredentialKey string `mapstructure:"credential_key" json:"-" validate:"isdefault"`
}

var configValidator = newConfigValidator()

func newConfigValidator() *validator.Validate {
	v := validator.New()
	v.RegisterTagNameFunc(func(field reflect.StructField) string {
		name, _, _ := strings.Cut(field.Tag.Get("mapstructure"), ",")
		return name
	})
	if err := v.RegisterValidation("encryption_key", func(field validator.FieldLevel) bool {
		_, err := secrets.NewRoot(field.Field().String())
		return err == nil
	}); err != nil {
		panic(err)
	}
	return v
}

// Validate checks the field constraints on the resolved application configuration.
func (c Config) Validate() error {
	err := configValidator.Struct(c)
	if err == nil {
		return nil
	}
	var violations validator.ValidationErrors
	if !errors.As(err, &violations) {
		return fmt.Errorf("validate Balda configuration: %w", err)
	}
	field := violations[0]
	path := strings.TrimPrefix(field.Namespace(), "Config.")
	return fmt.Errorf("%s failed validation rule %s", path, field.Tag())
}

// SessionInstructionsConfig controls trusted host instruction contributions.
type SessionInstructionsConfig struct {
	MaxTotalBytes int `mapstructure:"max_total_bytes"`
}

// TelegramConfig holds the Telegram bot configuration.
type TelegramConfig struct {
	Token          string        `mapstructure:"token"`
	FormattingMode string        `mapstructure:"formatting_mode"`
	PlanUpdates    bool          `mapstructure:"plan_updates"`
	Webhook        WebhookConfig `mapstructure:"webhook"`
}

// WebhookConfig holds Telegram webhook receiver settings.
type WebhookConfig struct {
	Enabled    bool   `mapstructure:"enabled"`
	ListenAddr string `mapstructure:"listen_addr"`
	Path       string `mapstructure:"path"`
	URL        string `mapstructure:"url"`
	AuthToken  string `mapstructure:"auth_token"`
}

// ZulipConfig holds the Zulip bot configuration.
type ZulipConfig struct {
	BotEmail     string             `mapstructure:"bot_email"`
	APIKey       string             `mapstructure:"api_key"`
	ServerURL    string             `mapstructure:"server_url"`
	WebhookToken string             `mapstructure:"webhook_token"`
	Webhook      ZulipWebhookConfig `mapstructure:"webhook"`
}

// MattermostConfig holds the Mattermost bot configuration.
//
// Mattermost is a websocket transport: Enabled turns on the bot-account
// connection, ServerURL is the absolute http(s) base URL, and Token is the
// bot account personal access token. BotUserID/BotUsername identify the bot
// so inbound posts authored by it are not answered.
//
// A non-loopback ServerURL is required for real deployments because the
// websocket event stream is only reachable over the network.
type MattermostConfig struct {
	Enabled     bool   `mapstructure:"enabled"`
	ServerURL   string `mapstructure:"server_url"`
	Token       string `mapstructure:"token"`
	BotUserID   string `mapstructure:"bot_user_id"`
	BotUsername string `mapstructure:"bot_username"`

	// Slash commands are delivered as HTTP requests, not posts, so they need a
	// separate receiver. It is independent from the websocket ingress.
	CommandsEnabled    bool   `mapstructure:"commands_enabled"`
	CommandsListenAddr string `mapstructure:"commands_listen_addr"`
	CommandsPath       string `mapstructure:"commands_path"`
	CommandsToken      string `mapstructure:"commands_token"`
}

// ZulipWebhookConfig holds Zulip webhook receiver settings.
type ZulipWebhookConfig struct {
	Enabled    bool   `mapstructure:"enabled"`
	ListenAddr string `mapstructure:"listen_addr"`
	Path       string `mapstructure:"path"`
}

// SlackConfig holds Slack app configuration.
type SlackConfig struct {
	Enabled                bool             `mapstructure:"enabled"`
	BotToken               string           `mapstructure:"bot_token"`
	SigningSecret          string           `mapstructure:"signing_secret"`
	ListenAddr             string           `mapstructure:"listen_addr"`
	EventsPath             string           `mapstructure:"events_path"`
	CommandsPath           string           `mapstructure:"commands_path"`
	IncludePrivateChannels bool             `mapstructure:"include_private_channels"`
	Agent                  SlackAgentConfig `mapstructure:"agent"`
}

// SlackAgentConfig holds Slackagent-specific ingress and capability settings.
// It is intentionally nested under balda.slack so the public config surface
// stays intact while Balda exposes slackagent mode.
type SlackAgentConfig struct {
	Enabled          bool   `mapstructure:"enabled"`
	ListenAddr       string `mapstructure:"listen_addr"`
	EventsPath       string `mapstructure:"events_path"`
	EnableStreaming  bool   `mapstructure:"enable_streaming"`
	SuggestedPrompts bool   `mapstructure:"suggested_prompts"`
}

// WebhooksConfig controls Balda-owned external webhook ingestion.
type WebhooksConfig struct {
	Enabled    bool                          `mapstructure:"enabled"`
	ListenAddr string                        `mapstructure:"listen_addr"`
	Routes     map[string]WebhookRouteConfig `mapstructure:"routes"`
}

// WebhookRouteConfig binds a webhook slug to route envelope/auth/dedupe policy.
type WebhookRouteConfig struct {
	Unsupported    map[string]any             `mapstructure:",remain"`
	PromptTemplate string                     `mapstructure:"prompt_template"`
	Envelope       WebhookRouteEnvelopeConfig `mapstructure:"envelope"`
	Auth           WebhookRouteAuthConfig     `mapstructure:"auth"`
	Dedupe         WebhookRouteDedupeConfig   `mapstructure:"dedupe"`
}

// WebhookRouteEnvelopeConfig configures optional final report delivery.
type WebhookRouteEnvelopeConfig struct {
	ReportTo      *WebhookRouteEnvelopeTargetConfig `mapstructure:"report_to"`
	AckOnDelivery bool                              `mapstructure:"ack_on_delivery"`
	Unsupported   map[string]any                    `mapstructure:",remain"`
}

// WebhookRouteEnvelopeTargetConfig defines a route report_to address.
type WebhookRouteEnvelopeTargetConfig struct {
	Target      string         `mapstructure:"target"`
	Key         string         `mapstructure:"key"`
	Unsupported map[string]any `mapstructure:",remain"`
}

// WebhookRouteAuthConfig configures route-level request authentication.
type WebhookRouteAuthConfig struct {
	Type      string `mapstructure:"type"`
	Header    string `mapstructure:"header"`
	Value     string `mapstructure:"value"`
	SecretEnv string `mapstructure:"secret_env"`
}

// WebhookRouteDedupeConfig configures dedupe key extraction for one route.
type WebhookRouteDedupeConfig struct {
	Source string `mapstructure:"source"`
	Header string `mapstructure:"header"`
}

// LoggerConfig holds the logger configuration.
type LoggerConfig struct {
	Level  string `mapstructure:"level"`
	Pretty bool   `mapstructure:"pretty"`
}

// WorkspaceConfig controls balda Git workspace behavior.
type WorkspaceConfig struct {
	Mode        string `mapstructure:"mode"`
	BaseBranch  string `mapstructure:"base_branch"`
	SessionsDir string `mapstructure:"sessions_dir"`
}

type SessionsConfig struct {
	Persistence string `mapstructure:"persistence"`
}

type MemoryConfig struct {
	Enabled bool `mapstructure:"enabled"`
}

// SessionMemoryConfig controls the optional durable conversation-memory
// integration. It is separate from MemoryConfig, which remains Balda's
// existing global fact KV capability.
type SessionMemoryConfig struct {
	Enabled bool `mapstructure:"enabled"`
	// Provider selects the runtime provider used for isolated fact extraction.
	// When empty, the configured balda.provider is used for compatibility.
	Provider            string                        `mapstructure:"provider"`
	Derivation          SessionMemoryDerivationConfig `mapstructure:"derivation"`
	Stream              string                        `mapstructure:"stream"`
	Consumer            string                        `mapstructure:"consumer"`
	AckWait             string                        `mapstructure:"ack_wait"`
	FetchWait           string                        `mapstructure:"fetch_wait"`
	PublishTimeout      string                        `mapstructure:"publish_timeout"`
	PublishAttempts     int                           `mapstructure:"publish_attempts"`
	MaxAge              string                        `mapstructure:"max_age"`
	MaxBytes            string                        `mapstructure:"max_bytes"`
	MaxMsgSize          string                        `mapstructure:"max_msg_size"`
	MaxConcurrentScopes int                           `mapstructure:"max_concurrent_scopes"`
	MaxQueuedPerScope   int                           `mapstructure:"max_queued_per_scope"`
	TrustedTools        []string                      `mapstructure:"trusted_tools"`
	Retry               SessionMemoryRetryConfig      `mapstructure:"retry"`
	SearchTimeout       string                        `mapstructure:"search_timeout"`
}

// SessionMemoryDerivationConfig controls the dedicated Norma derivation call.
type SessionMemoryDerivationConfig struct {
	Timeout        string `mapstructure:"timeout"`
	MaxOutputBytes int    `mapstructure:"max_output_bytes"`
}

// SessionMemoryRetryConfig controls the serialized background consumer.
type SessionMemoryRetryConfig struct {
	MaxAttempts      int    `mapstructure:"max_attempts"`
	BaseDelay        string `mapstructure:"base_delay"`
	MaxDelay         string `mapstructure:"max_delay"`
	ProgressInterval string `mapstructure:"progress_interval"`
	FetchErrorDelay  string `mapstructure:"fetch_error_delay"`
	ShutdownTimeout  string `mapstructure:"shutdown_timeout"`
}

type PermissionsConfig struct {
	Mode    string `mapstructure:"mode"`
	Timeout string `mapstructure:"timeout"`
}

type FeaturesConfig struct {
	AutoMode    AutoModeConfig    `mapstructure:"automode"`
	Attachments AttachmentsConfig `mapstructure:"attachments"`
}

type AutoModeConfig struct {
	MaxTurns int `mapstructure:"max_turns"`
}

type AttachmentsConfig struct {
	MaxFilesPerMessage int                    `mapstructure:"max_files_per_message"`
	MaxFileBytes       int64                  `mapstructure:"max_file_bytes"`
	MaxTotalBytes      int64                  `mapstructure:"max_total_bytes"`
	Store              AttachmentsStoreConfig `mapstructure:"store"`
}

type AttachmentsStoreConfig struct {
	Engine string `mapstructure:"engine"`
}

// Limits validates and returns the effective attachment resource limits.
func (c AttachmentsConfig) Limits() (attachment.Limits, error) {
	limits := attachment.Limits{
		MaxFilesPerMessage: c.MaxFilesPerMessage,
		MaxFileBytes:       c.MaxFileBytes,
		MaxTotalBytes:      c.MaxTotalBytes,
	}
	if limits.MaxFilesPerMessage <= 0 {
		return attachment.Limits{}, fmt.Errorf("balda.features.attachments.max_files_per_message must be positive")
	}
	if limits.MaxFileBytes <= 0 {
		return attachment.Limits{}, fmt.Errorf("balda.features.attachments.max_file_bytes must be positive")
	}
	if limits.MaxFileBytes == math.MaxInt64 {
		return attachment.Limits{}, fmt.Errorf("balda.features.attachments.max_file_bytes must be less than %d", int64(math.MaxInt64))
	}
	if limits.MaxTotalBytes <= 0 {
		return attachment.Limits{}, fmt.Errorf("balda.features.attachments.max_total_bytes must be positive")
	}
	if limits.MaxTotalBytes < limits.MaxFileBytes {
		return attachment.Limits{}, fmt.Errorf("balda.features.attachments.max_total_bytes must be at least max_file_bytes")
	}
	return limits, nil
}

// GoalConfig controls /goalkeeper command execution behavior.
type GoalConfig struct {
	MaxIterations int `mapstructure:"max_iterations"`
}

// ExecutionConfig controls Balda's durable actor execution layer.
type ExecutionConfig struct {
	Commands ExecutionCommandConfig `mapstructure:"commands"`
	Events   ExecutionEventConfig   `mapstructure:"events"`
	DLQ      ExecutionDLQConfig     `mapstructure:"dlq"`
}

type ExecutionCommandConfig struct {
	Stream        string `mapstructure:"stream"`
	Consumer      string `mapstructure:"consumer"`
	AckWait       string `mapstructure:"ack_wait"`
	MaxDeliver    int    `mapstructure:"max_deliver"`
	MaxAckPending int    `mapstructure:"max_ack_pending"`
	FetchBatch    int    `mapstructure:"fetch_batch"`
	FetchWait     string `mapstructure:"fetch_wait"`
}

type ExecutionEventConfig struct {
	Stream string `mapstructure:"stream"`
}

type ExecutionDLQConfig struct {
	Stream string `mapstructure:"stream"`
}

// SchedulerConfig controls startup-managed recurring jobs.
type SchedulerConfig struct {
	Jobs []ScheduledJobConfig `mapstructure:"jobs"`
}

// ScheduledJobConfig defines a config-managed recurring job.
type ScheduledJobConfig struct {
	ID          string                     `mapstructure:"id"`
	Cron        string                     `mapstructure:"cron"`
	KeepSession bool                       `mapstructure:"keep_session"`
	Envelope    ScheduledJobEnvelopeConfig `mapstructure:"envelope"`
}

// ScheduledJobEnvelopeConfig defines the job envelope produced by a schedule.
type ScheduledJobEnvelopeConfig struct {
	Target   string                            `mapstructure:"target"`
	Key      string                            `mapstructure:"key"`
	Content  string                            `mapstructure:"content"`
	ReportTo *ScheduledJobEnvelopeTargetConfig `mapstructure:"report_to"`
}

// ScheduledJobEnvelopeTargetConfig defines a scheduler envelope address.
type ScheduledJobEnvelopeTargetConfig struct {
	Target string `mapstructure:"target"`
	Key    string `mapstructure:"key"`
}
