package balda

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/baldaworks/balda/core/internal/apps/backoffice"
	"github.com/baldaworks/balda/core/internal/apps/balda/actorsfx"
	baldaagent "github.com/baldaworks/balda/core/internal/apps/balda/agent"
	"github.com/baldaworks/balda/core/internal/apps/balda/aliasbackofficeapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/aliasfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/attachment"
	"github.com/baldaworks/balda/core/internal/apps/balda/attachmentstore"
	"github.com/baldaworks/balda/core/internal/apps/balda/auth"
	"github.com/baldaworks/balda/core/internal/apps/balda/automode"
	"github.com/baldaworks/balda/core/internal/apps/balda/catalogapp"
	baldachannel "github.com/baldaworks/balda/core/internal/apps/balda/channel"
	baldamattermost "github.com/baldaworks/balda/core/internal/apps/balda/channel/mattermost"
	"github.com/baldaworks/balda/core/internal/apps/balda/channel/mattermost/mattermostfx"
	baldaslackagent "github.com/baldaworks/balda/core/internal/apps/balda/channel/slackagent"
	"github.com/baldaworks/balda/core/internal/apps/balda/channel/slackagent/slackagentfx"
	baldatelegram "github.com/baldaworks/balda/core/internal/apps/balda/channel/telegram"
	"github.com/baldaworks/balda/core/internal/apps/balda/channel/telegram/telegramfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/channel/webhook"
	baldazulip "github.com/baldaworks/balda/core/internal/apps/balda/channel/zulip"
	"github.com/baldaworks/balda/core/internal/apps/balda/channel/zulip/zulipfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/chatarchiveapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/chatarchivebackofficeapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/chatarchivefx"
	"github.com/baldaworks/balda/core/internal/apps/balda/chatfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/commandfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/commandoutboxfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/controlapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliveryfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliveryworkflow"
	natsbus "github.com/baldaworks/balda/core/internal/apps/balda/eventbus/nats"
	baldaexecution "github.com/baldaworks/balda/core/internal/apps/balda/execution"
	"github.com/baldaworks/balda/core/internal/apps/balda/handlersfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/hookbackofficeapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/hookfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/hooknative/claude"
	"github.com/baldaworks/balda/core/internal/apps/balda/hooknative/codex"
	"github.com/baldaworks/balda/core/internal/apps/balda/hooknative/opencode"
	"github.com/baldaworks/balda/core/internal/apps/balda/hooknativeapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/hooks"
	"github.com/baldaworks/balda/core/internal/apps/balda/httpfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/integrationbackofficeapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/internalmcp"
	"github.com/baldaworks/balda/core/internal/apps/balda/jobexec"
	baldajobs "github.com/baldaworks/balda/core/internal/apps/balda/jobs"
	"github.com/baldaworks/balda/core/internal/apps/balda/lifetimeapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/mcpbackofficeapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/mcpbridge"
	"github.com/baldaworks/balda/core/internal/apps/balda/mcpfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/mcpmanage"
	"github.com/baldaworks/balda/core/internal/apps/balda/memory"
	"github.com/baldaworks/balda/core/internal/apps/balda/memorybackofficeapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/modelapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/paths"
	"github.com/baldaworks/balda/core/internal/apps/balda/permissions"
	"github.com/baldaworks/balda/core/internal/apps/balda/pluginapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/pluginbackofficeapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/providerapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/providers"
	"github.com/baldaworks/balda/core/internal/apps/balda/questions"
	"github.com/baldaworks/balda/core/internal/apps/balda/schedulebackofficeapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/scheduledjobs"
	"github.com/baldaworks/balda/core/internal/apps/balda/secrets"
	baldasession "github.com/baldaworks/balda/core/internal/apps/balda/session"
	"github.com/baldaworks/balda/core/internal/apps/balda/sessionapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/sessionmemoryapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/sessionmemorymcp"
	"github.com/baldaworks/balda/core/internal/apps/balda/sessionturnapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/skillbackofficeapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/skillfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/sshconnections"
	"github.com/baldaworks/balda/core/internal/apps/balda/startupnotifyapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/startupnotifyfx"
	baldastate "github.com/baldaworks/balda/core/internal/apps/balda/state"
	"github.com/baldaworks/balda/core/internal/apps/balda/tgbotkit"
	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/webhookapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/webhookbackofficeapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/webhookfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/webhookmanagement"
	"github.com/baldaworks/balda/core/internal/apps/balda/webhookroutecmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/webhookroutefx"
	"github.com/baldaworks/balda/core/internal/apps/sessionmcp"
	"github.com/baldaworks/balda/core/internal/git"
	portableapp "github.com/baldaworks/balda/core/sessionmemory/app"
	portmcp "github.com/baldaworks/balda/core/sessionmemory/mcp"
	"github.com/baldaworks/runtime/v2/agentconfig"
	"github.com/baldaworks/runtime/v2/agentfactory"
	runtimeconfig "github.com/baldaworks/runtime/v2/appconfig"
	"github.com/baldaworks/runtime/v2/mcpregistry"
	"github.com/ipfans/fxlogger"
	"github.com/rs/zerolog/log"
	"go.uber.org/fx"
	adksession "google.golang.org/adk/v2/session"
)

type workspaceBaseBranchParams struct {
	fx.In

	WorkspaceEnabled bool `name:"balda_workspace_enabled"`
}

const bundledBaldaMCPServerID = "balda"

const (
	sessionPersistenceMemory = "memory"
	sessionPersistenceSQLite = "sqlite"
)

var configIdentifierPattern = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

const defaultWorkspaceSessionsDirName = "sessions"

type memorySnapshotReaderAdapter struct {
	store *memory.Store
}

func (a memorySnapshotReaderAdapter) Snapshot(ctx context.Context) (baldaagent.MemorySnapshot, error) {
	snapshot, err := a.store.Snapshot(ctx)
	if err != nil {
		return baldaagent.MemorySnapshot{}, err
	}
	return baldaagent.MemorySnapshot{
		Content:   snapshot.Content,
		Version:   snapshot.Version,
		UpdatedAt: snapshot.UpdatedAt,
	}, nil
}

// App creates a new fx.App for the Balda bot with the provided configuration.
func App(
	cfg Config,
	normaCfg runtimeconfig.RuntimeConfig,
	ownerToken string,
	runtimeLoadOpts runtimeconfig.RuntimeLoadOptions,
	defaultsYAML []byte,
) *fx.App {
	return fx.New(
		fx.WithLogger(
			fxlogger.WithZerolog(
				log.Logger.With().Str("component", "balda").Logger(),
			),
		),
		Module(cfg, normaCfg, ownerToken, runtimeLoadOpts, defaultsYAML),
	)
}

// Module returns the fx.Module for the Balda bot, initialized with the provided configurations.
func Module(
	cfg Config,
	normaCfg runtimeconfig.RuntimeConfig,
	ownerToken string,
	runtimeLoadOpts runtimeconfig.RuntimeLoadOptions,
	defaultsYAML []byte,
) fx.Option {
	if err := cfg.Validate(); err != nil {
		return fx.Module("balda", fx.Error(err))
	}
	acpStartupTimeout, err := cfg.Balda.ResolveACPStartupTimeout()
	if err != nil {
		return fx.Module("balda", fx.Error(err))
	}
	// Convert balda config to tgbotkit config.
	tgbotkitCfg := tgbotkit.Config{
		Token: cfg.Balda.Telegram.Token,
		Webhook: tgbotkit.WebhookConfig{
			Enabled:    cfg.Balda.Telegram.Webhook.Enabled,
			ListenAddr: cfg.Balda.Telegram.Webhook.ListenAddr,
			Path:       cfg.Balda.Telegram.Webhook.Path,
			URL:        cfg.Balda.Telegram.Webhook.URL,
			AuthToken:  cfg.Balda.Telegram.Webhook.AuthToken,
		},
	}

	logger := log.Logger.With().Str("component", "balda").Logger()
	workingDir, err := paths.ResolveWorkingDir(cfg.Balda.WorkingDir)
	if err != nil {
		return fx.Module("balda", fx.Error(fmt.Errorf("resolve balda working_dir: %w", err)))
	}
	if err := validateBaldaMCPConfiguration(normaCfg); err != nil {
		return fx.Module("balda", fx.Error(err))
	}
	if err := validateSessionInstructionsConfig(cfg.Balda.SessionInstructions); err != nil {
		return fx.Module("balda", fx.Error(err))
	}
	formattingMode, err := baldatelegram.ValidateFormattingMode(cfg.Balda.Telegram.FormattingMode)
	if err != nil {
		return fx.Module("balda", fx.Error(err))
	}
	permissionConfig, err := permissions.ParseConfig(cfg.Balda.Permissions.Mode, cfg.Balda.Permissions.Timeout)
	if err != nil {
		return fx.Module("balda", fx.Error(err))
	}
	attachmentLimits, err := cfg.Balda.Features.Attachments.Limits()
	if err != nil {
		return fx.Module("balda", fx.Error(err))
	}
	stateDir, err := paths.ResolveStateDir(workingDir, cfg.Balda.StateDir)
	if err != nil {
		return fx.Module("balda", fx.Error(err))
	}
	database, err := cfg.Balda.Database.Resolve(workingDir, stateDir)
	if err != nil {
		return fx.Module("balda", fx.Error(err))
	}
	backofficeConfig, err := backofficeRuntimeConfig(cfg.Balda, normaCfg, runtimeLoadOpts.Profile, database)
	if err != nil {
		return fx.Module("balda", fx.Error(err))
	}
	sharedHTTP, err := cfg.Balda.ResolveHTTP()
	if err != nil {
		return fx.Module("balda", fx.Error(err))
	}
	tgbotkitCfg, err = resolveTelegramWebhookConfig(tgbotkitCfg, sharedHTTP)
	if err != nil {
		return fx.Module("balda", fx.Error(err))
	}
	for _, old := range []struct{ field, address string }{
		{"balda.telegram.webhook.listen_addr", cfg.Balda.Telegram.Webhook.ListenAddr},
		{"balda.zulip.webhook.listen_addr", cfg.Balda.Zulip.Webhook.ListenAddr},
		{"balda.slack.listen_addr", cfg.Balda.Slack.ListenAddr},
		{"balda.slack.agent.listen_addr", cfg.Balda.Slack.Agent.ListenAddr},
		{"balda.mattermost.commands_listen_addr", cfg.Balda.Mattermost.CommandsListenAddr},
		{"balda.webhooks.listen_addr", cfg.Balda.Webhooks.ListenAddr},
	} {
		if strings.TrimSpace(old.address) == "" {
			continue
		}
		logger.Warn().Str("obsolete_field", old.field).Str("configured_address", old.address).
			Str("active_field", "balda.http.listen_addr").Str("active_address", sharedHTTP.ListenAddr).
			Msg("old HTTP listen address is ignored; configure balda.http.listen_addr")
	}
	if cfg.Balda.HTTP.ListenAddr != "" && cfg.Balda.Backoffice.ListenAddr != "" {
		logger.Warn().Str("obsolete_field", "balda.backoffice.listen_addr").Str("configured_address", cfg.Balda.Backoffice.ListenAddr).
			Str("active_field", "balda.http.listen_addr").Str("active_address", sharedHTTP.ListenAddr).
			Msg("old HTTP listen address is ignored; configure balda.http.listen_addr")
	}
	sessionPersistence, err := validateSessionPersistence(cfg.Balda.Sessions.Persistence)
	if err != nil {
		return fx.Module("balda", fx.Error(err))
	}
	workspaceSessionsDir, err := resolveWorkspaceSessionsDir(cfg.Balda.Workspace.SessionsDir)
	if err != nil {
		return fx.Module("balda", fx.Error(err))
	}
	scheduledJobSchedulerConfig := scheduledjobs.ScheduledJobSchedulerConfig{
		Jobs: make([]scheduledjobs.ConfiguredScheduledJob, 0, len(cfg.Balda.Scheduler.Jobs)),
	}
	for _, task := range cfg.Balda.Scheduler.Jobs {
		var reportTo *scheduledjobs.ConfiguredScheduledJobTarget
		if task.Envelope.ReportTo != nil {
			reportTo = &scheduledjobs.ConfiguredScheduledJobTarget{
				Target: strings.TrimSpace(task.Envelope.ReportTo.Target),
				Key:    strings.TrimSpace(task.Envelope.ReportTo.Key),
			}
		}
		scheduledJobSchedulerConfig.Jobs = append(scheduledJobSchedulerConfig.Jobs, scheduledjobs.ConfiguredScheduledJob{
			ID:          strings.TrimSpace(task.ID),
			Cron:        strings.TrimSpace(task.Cron),
			Target:      strings.TrimSpace(task.Envelope.Target),
			Key:         strings.TrimSpace(task.Envelope.Key),
			Content:     strings.TrimSpace(task.Envelope.Content),
			KeepSession: task.KeepSession,
			ReportTo:    reportTo,
		})
	}
	if err := validateWebhookRawConfig(cfg.Balda.Webhooks); err != nil {
		return fx.Module("balda", fx.Error(err))
	}
	inboundWebhookConfig := buildInboundWebhookConfig(cfg.Balda)
	inboundWebhookConfig.BasePath = sharedHTTP.BasePath
	executionConfig := baldaexecution.Config{
		Commands: baldaexecution.CommandConfig{
			Stream:        strings.TrimSpace(cfg.Balda.Execution.Commands.Stream),
			Consumer:      strings.TrimSpace(cfg.Balda.Execution.Commands.Consumer),
			AckWait:       strings.TrimSpace(cfg.Balda.Execution.Commands.AckWait),
			MaxDeliver:    cfg.Balda.Execution.Commands.MaxDeliver,
			MaxAckPending: cfg.Balda.Execution.Commands.MaxAckPending,
			FetchBatch:    cfg.Balda.Execution.Commands.FetchBatch,
			FetchWait:     strings.TrimSpace(cfg.Balda.Execution.Commands.FetchWait),
		},
		Events: baldaexecution.EventStreamConfig{Stream: strings.TrimSpace(cfg.Balda.Execution.Events.Stream)},
		DLQ:    baldaexecution.DLQConfig{Stream: strings.TrimSpace(cfg.Balda.Execution.DLQ.Stream)},
		Memory: sessionMemoryExecutionConfig(cfg.Balda.SessionMemory),
	}
	executionConfig, err = executionConfig.Normalized()
	if err != nil {
		return fx.Module("balda", fx.Error(err))
	}
	eventBusConfig, err := cfg.Balda.NATS.Normalized()
	if err != nil {
		return fx.Module("balda", fx.Error(err))
	}
	if err := validateExecutionConfigLint(executionConfig, sharedHTTP.ListenAddr, inboundWebhookConfig); err != nil {
		return fx.Module("balda", fx.Error(err))
	}
	if err := validateSessionMemoryConfig(cfg.Balda.SessionMemory); err != nil {
		return fx.Module("balda", fx.Error(err))
	}
	sessionMemorySearchTimeout, err := sessionMemorySearchTimeout(cfg.Balda.SessionMemory)
	if err != nil {
		return fx.Module("balda", fx.Error(err))
	}
	if err := validateZulipConfig(cfg.Balda.Zulip); err != nil {
		return fx.Module("balda", fx.Error(err))
	}
	if err := validateSlackConfig(cfg.Balda.Slack); err != nil {
		return fx.Module("balda", fx.Error(err))
	}
	if err := validateMattermostConfig(cfg.Balda.Mattermost); err != nil {
		return fx.Module("balda", fx.Error(err))
	}

	// Start with global MCP servers.
	mcpServers := make(map[string]agentconfig.MCPServerConfig, len(normaCfg.MCPServers))
	for k, v := range normaCfg.MCPServers {
		mcpServers[k] = v
	}
	mcpReg := mcpregistry.New(mcpServers)
	sessionMemoryProviderID := resolveSessionMemoryProviderID(cfg.Balda.SessionMemory)

	return fx.Module("balda",
		fx.Supply(
			cfg.Balda,
			sharedHTTP,
			tgbotkitCfg,
			logger,
			normaCfg,
			workingDir,
			mcpReg,
			scheduledJobSchedulerConfig,
			inboundWebhookConfig,
			eventBusConfig,
			executionConfig,
			permissionConfig,
		),
		fx.Provide(
			func() (*secrets.Root, error) { return secrets.NewRoot(cfg.Balda.Security.Key) },
			func(root *secrets.Root) (*mcpmanage.Service, error) {
				revisions, err := root.Protector(secrets.ScopeMCPRevision)
				if err != nil {
					return nil, err
				}
				grants, err := root.Protector(secrets.ScopeMCPGrant)
				if err != nil {
					return nil, err
				}
				return mcpmanage.New(revisions, grants)
			},
			func(credentials *mcpmanage.Service, provider baldastate.Provider) (*mcpmanage.Grants, error) {
				return mcpmanage.NewGrants(credentials, mcpfx.NewGrantStore(provider.MCP()), mcpfx.NewOAuthProvider(nil))
			},
			func(grants *mcpmanage.Grants) *mcpbridge.Bridge {
				return mcpbridge.New(mcpfx.GrantCredentials{Grants: grants}, nil)
			},
			func(credentials *mcpmanage.Service, grants *mcpmanage.Grants, provider baldastate.Provider, catalog *catalogapp.Runtime, bridge *mcpbridge.Bridge) (*mcpmanage.Definitions, error) {
				launcher := mcpfx.NewClientLauncher()
				probe, err := mcpfx.NewManagedProbe(credentials, launcher, bridge)
				if err != nil {
					return nil, err
				}
				diagnostic, err := mcpfx.NewDiagnosticProbe(credentials, grants, launcher)
				if err != nil {
					return nil, err
				}
				configured := mcpfx.NewConfiguredDefinitions(normaCfg.MCPServers, normaCfg.Providers, "", cfg.Balda.MCPServers)
				return mcpmanage.NewDefinitions(credentials, mcpfx.NewDefinitionStore(provider.MCP()), configured, catalog, probe, diagnostic)
			},
			func(grants *mcpmanage.Grants, definitions *mcpmanage.Definitions, catalog *catalogapp.Runtime) (*mcpbackofficeapp.Operations, *mcpmanage.Authorizations, error) {
				return newSharedBackofficeMCP(cfg.Balda, grants, definitions, catalog)
			},
			func() (*httpfx.Registry, error) { return httpfx.NewRegistry(sharedHTTP.BasePath) },
			fx.Annotate(func() (*httpfx.Registry, error) {
				if !externalGateway() {
					return nil, nil
				}
				if cfg.Balda.Quickstart == "simple" {
					return nil, fmt.Errorf("public gateway is unavailable in Simple")
				}
				return httpfx.NewRegistry(sharedHTTP.BasePath)
			}, fx.ResultTags(`name:"public_callbacks"`)),
			sessionmemorymcp.NewContextBroker,
			fx.Annotate(
				func() bool { return cfg.Balda.SessionMemory.Enabled },
				fx.ResultTags(`name:"balda_session_memory_enabled"`),
			),
			fx.Annotate(
				newSessionMemoryScopeResolver,
				fx.ParamTags(`group:"balda_session_memory_scope_classifier"`),
			),
			func(manager *baldaagent.RuntimeManager) (*portableapp.Runtime, error) {
				return newCanonicalSessionMemoryRuntime(cfg.Balda.SessionMemory, manager, sessionMemoryProviderID, workingDir, stateDir)
			},
			func(provider baldastate.Provider, bus *natsbus.Bus) (*sessionmemoryapp.IngressOutboxPublisher, error) {
				outboxCfg, err := sessionMemoryIngressOutboxConfig(cfg.Balda.SessionMemory)
				if err != nil {
					return nil, err
				}
				var downstream sessionmemoryapp.ExportPublisher
				if cfg.Balda.SessionMemory.Enabled {
					downstream = bus.SessionMemoryExportPublisher()
				}
				return sessionmemoryapp.NewIngressOutboxPublisher(
					provider.SessionMemoryIngressOutbox(),
					downstream,
					outboxCfg,
					logger,
				)
			},
			func(publisher *sessionmemoryapp.IngressOutboxPublisher, resolver sessionmemoryapp.ScopeResolver) (*sessionmemoryapp.TurnCapture, error) {
				if !cfg.Balda.SessionMemory.Enabled {
					return sessionmemoryapp.NewTurnCapture(nil, resolver), nil
				}
				policy, err := sessionmemoryapp.NewTrustedToolPolicy(cfg.Balda.SessionMemory.TrustedTools)
				if err != nil {
					return nil, err
				}
				return sessionmemoryapp.NewTurnCaptureWithToolPolicy(publisher, resolver, policy), nil
			},
			func(publisher *sessionmemoryapp.IngressOutboxPublisher, resolver sessionmemoryapp.ScopeResolver) *sessionmemoryapp.BoundaryCapture {
				if !cfg.Balda.SessionMemory.Enabled {
					return sessionmemoryapp.NewBoundaryCapture(nil, resolver)
				}
				return sessionmemoryapp.NewBoundaryCapture(publisher, resolver)
			},
			func(bus *natsbus.Bus, runtime *portableapp.Runtime) (*sessionmemoryapp.Worker, error) {
				workerCfg, workerErr := sessionMemoryWorkerConfig(cfg.Balda.SessionMemory)
				if workerErr != nil {
					return nil, workerErr
				}
				return sessionmemoryapp.NewCapabilityWorker(bus.SessionMemoryTransport(), runtime, runtime, workerCfg, logger)
			},
			func(runtime *portableapp.Runtime, resolver sessionmemoryapp.ScopeResolver, broker *sessionmemorymcp.ContextBroker) portmcp.Config {
				return portmcp.Config{
					Enabled:       cfg.Balda.SessionMemory.Enabled,
					Searcher:      runtime,
					Tracer:        runtime,
					ScopeResolver: sessionmemorymcp.ScopeResolverAdapter{Session: sessionmemorymcp.HeaderSessionResolver{Broker: broker}, Locator: resolver},
					Timeout:       sessionMemorySearchTimeout,
				}
			},
			fx.Annotate(
				func() string { return stateDir },
				fx.ResultTags(`name:"balda_state_dir"`),
			),
		),
		fx.Provide(
			func(lc fx.Lifecycle) (baldastate.Provider, error) {
				provider, err := openBaldaStateProvider(context.Background(), stateDir, database)
				if err != nil {
					return nil, err
				}
				lc.Append(fx.Hook{
					OnStop: func(ctx context.Context) error {
						return provider.Close()
					},
				})
				return provider, nil
			},
			newIntegrationCredentials,
			newSSHConnections,
			provideSSHRuntime(acpStartupTimeout),
			func(root *secrets.Root) (*secrets.Protector, error) {
				return root.Protector(secrets.ScopeProviderRevision)
			},
			func(provider baldastate.Provider, protector *secrets.Protector) *providers.Service {
				return providers.New(normaCfg.Providers, provider.ProviderManagement(), protector)
			},
			func(lc fx.Lifecycle, provider baldastate.Provider, invitations *auth.BindingInvitations, channels *auth.BindingChannels, mcp *mcpbackofficeapp.Operations, providerOperations *providers.Service, sshConnections *sshconnections.Service, schedules *schedulebackofficeapp.Operations, aliases *aliasbackofficeapp.Operations, connections *integrationbackofficeapp.Operations, webhooks *webhookbackofficeapp.Operations, facts *memorybackofficeapp.Operations, plugins *pluginbackofficeapp.Operations, hooks *hookbackofficeapp.Operations, skills *skillbackofficeapp.Operations, archive *chatarchivebackofficeapp.Operations) (*backoffice.Runtime, error) {
				runtime, err := backoffice.NewRuntime(backofficeConfig, provider)
				if err != nil {
					return nil, err
				}
				if err := runtime.ConfigureBindingInvitations(invitations, channels); err != nil {
					return nil, err
				}
				if err := runtime.ConfigureMCPOperations(mcp); err != nil {
					return nil, err
				}
				if err := runtime.ConfigureSSHConnections(sshConnections); err != nil {
					return nil, err
				}
				probes := providers.NewProbes(providerOperations, sshConnections, workingDir)
				runtime.ConfigureProviderProbes(probes)
				lc.Append(fx.Hook{OnStop: func(context.Context) error { probes.Close(); return nil }})
				if err := runtime.ConfigureProvidersOperations(providerOperations); err != nil {
					return nil, err
				}
				if err := runtime.ConfigureSchedulesOperations(schedules); err != nil {
					return nil, err
				}
				if err := runtime.ConfigureWebhooksOperations(webhooks); err != nil {
					return nil, err
				}
				if err := runtime.ConfigureIntegrations(connections); err != nil {
					return nil, err
				}
				if err := runtime.ConfigureAliasesOperations(aliases); err != nil {
					return nil, err
				}
				if err := runtime.ConfigureSkillsOperations(skills); err != nil {
					return nil, err
				}
				if err := runtime.ConfigurePluginsOperations(plugins); err != nil {
					return nil, err
				}
				if err := runtime.ConfigureHookOperations(hooks); err != nil {
					return nil, err
				}
				if err := runtime.ConfigureChatArchiveOperations(archive); err != nil {
					return nil, err
				}
				if err := runtime.ConfigureFactMemoryOperations(facts); err != nil {
					return nil, err
				}
				if err := runtime.ConfigureMCPAuthorizations(mcp); err != nil {
					return nil, err
				}
				return runtime, nil
			},
			func(provider baldastate.Provider) tgbotkit.OffsetStore {
				return provider.PollingOffsetStore()
			},
			func(provider baldastate.Provider) sessionmcp.Store {
				return provider.SessionMCPKV()
			},
			func(provider baldastate.Provider) baldastate.SessionStore {
				return provider.Sessions()
			},
			func(provider baldastate.Provider) baldastate.RuntimeOperationStore {
				return provider.RuntimeOperations()
			},
			func(provider baldastate.Provider) baldastate.ScheduledJobStore {
				return provider.ScheduledJobs()
			},
			func(provider baldastate.Provider) baldastate.ScheduleManagementStore {
				return provider.ScheduleManagement()
			},
			func(provider baldastate.Provider) baldastate.ScheduleRunStore {
				return provider.ScheduleRuns()
			},
			func(provider baldastate.Provider) baldastate.JobLifecycleStore {
				return provider.Jobs()
			},
			func(provider baldastate.Provider) baldastate.DeliveryStore {
				return provider.Jobs()
			},
			func(provider baldastate.Provider) jobexec.WebhookRunStore {
				return provider.Jobs()
			},
			func(provider baldastate.Provider) jobexec.WebhookAdmissionReader {
				return provider.WebhookAdmissions()
			},
			func(provider baldastate.Provider) jobexec.WebhookFinalDeliveryReader {
				return provider.Jobs()
			},
			func(manager *baldasession.Manager) jobexec.WebhookRunSessionCloser {
				return manager
			},
			skillbackofficeapp.New,
			schedulebackofficeapp.New,
			webhookbackofficeapp.New,
			aliasbackofficeapp.New,
			memorybackofficeapp.New,
			func(provider baldastate.Provider) *chatarchivebackofficeapp.Operations {
				return chatarchivebackofficeapp.New(chatarchiveapp.NewReader(provider.ChatArchive()))
			},
			func(plugins *pluginapp.Service, catalog *catalogapp.Runtime) *pluginbackofficeapp.Operations {
				return pluginbackofficeapp.New(plugins, pluginbackofficeapp.CatalogHealth{Catalog: catalog})
			},
			func(store *memory.Store, provider baldastate.Provider) *memory.Management {
				return memory.NewManagement(store, provider.MemoryManagement())
			},
			func(provider baldastate.Provider) baldastate.QuestionStore {
				return provider.Questions()
			},
			func(provider baldastate.Provider) *memory.Store {
				return memory.NewStore(provider.AppKV(), stateDir, cfg.Balda.Memory.Enabled)
			},
			func() (attachmentstore.Store, error) {
				return attachmentstore.New(attachmentstore.Config{
					Engine:   cfg.Balda.Features.Attachments.Store.Engine,
					StateDir: stateDir,
				})
			},
			func(store attachmentstore.Store) baldaslackagent.BlobStore { return store },
			fx.Annotate(
				func(store *memory.Store) bool {
					return store != nil && store.MemoryEnabled()
				},
				fx.ResultTags(`name:"balda_memory_enabled"`),
			),
			func(store *memory.Store) baldaagent.MemorySnapshotReader {
				if store == nil {
					return nil
				}
				return memorySnapshotReaderAdapter{store: store}
			},
			func(provider baldastate.Provider) baldajobs.ServiceStore {
				return provider.Jobs()
			},
			func(provider baldastate.Provider) baldajobs.ProjectionStore {
				return provider.Jobs()
			},
			func(provider baldastate.Provider) baldajobs.OutboxStore {
				return provider.Jobs()
			},
			func(s *baldajobs.JobLifecycleService) baldaexecution.DeadLetterRecorder {
				return s
			},
		),
		fx.Provide(
			func() attachment.Limits {
				return attachmentLimits
			},
		),
		fx.Provide(
			fx.Annotate(
				func(provider baldastate.Provider) adksession.Service {
					if sessionPersistence == sessionPersistenceSQLite {
						return provider.RuntimeSessions()
					}
					return adksession.InMemoryService()
				},
				fx.ResultTags(`name:"balda_runtime_session_service"`),
			),
		),
		fx.Provide(
			fx.Annotate(
				func() bool {
					return sessionPersistence == sessionPersistenceSQLite
				},
				fx.ResultTags(`name:"balda_sessions_persistent"`),
			),
		),
		fx.Provide(
			fx.Annotate(
				func() (bool, error) {
					mode, enabled, err := resolveWorkspaceEnabledForApp(
						context.Background(),
						cfg.Balda.Workspace.Mode,
						workingDir,
						cfg.Balda.Workspace.BaseBranch,
						git.Available,
					)
					if err != nil {
						return false, err
					}
					logger.Info().
						Str("workspace_mode", string(mode)).
						Bool("workspace_enabled", enabled).
						Str("working_dir", workingDir).
						Str("state_dir", stateDir).
						Msg("balda workspace mode resolved")
					return enabled, nil
				},
				fx.ResultTags(`name:"balda_workspace_enabled"`),
			),
		),
		fx.Provide(
			fx.Annotate(
				func() string { return workspaceSessionsDir },
				fx.ResultTags(`name:"balda_workspace_sessions_dir"`),
			),
		),
		fx.Provide(
			fx.Annotate(
				func(p workspaceBaseBranchParams) (string, error) {
					baseBranch, source, err := resolveWorkspaceBaseBranch(
						context.Background(),
						workingDir,
						cfg.Balda.Workspace.BaseBranch,
						p.WorkspaceEnabled,
					)
					if err != nil {
						return "", err
					}
					logger.Info().
						Str("workspace_base_branch", baseBranch).
						Str("workspace_base_branch_source", source).
						Bool("workspace_enabled", p.WorkspaceEnabled).
						Msg("balda workspace base branch resolved")
					return baseBranch, nil
				},
				fx.ResultTags(`name:"balda_workspace_base_branch"`),
			),
		),
		fx.Provide(
			fx.Annotate(
				func() []string { return append([]string(nil), cfg.Balda.MCPServers...) },
				fx.ResultTags(`name:"balda_mcp_servers"`),
			),
		),
		fx.Provide(
			fx.Annotate(
				func() []string {
					if len(normaCfg.MCPServers) == 0 {
						return nil
					}
					ids := make([]string, 0, len(normaCfg.MCPServers))
					for id := range normaCfg.MCPServers {
						trimmed := strings.TrimSpace(id)
						if trimmed == "" {
							continue
						}
						ids = append(ids, trimmed)
					}
					sort.Strings(ids)
					return ids
				},
				fx.ResultTags(`name:"balda_runtime_mcp_server_ids"`),
			),
		),
		fx.Provide(
			fx.Annotate(
				func() string {
					return strings.TrimSpace(cfg.Balda.GlobalInstruction)
				},
				fx.ResultTags(`name:"balda_global_instruction"`),
			),
		),
		fx.Provide(
			fx.Annotate(
				func() int {
					return cfg.Balda.SessionInstructions.MaxTotalBytes
				},
				fx.ResultTags(`name:"balda_session_instruction_max_total_bytes"`),
			),
		),
		fx.Provide(
			fx.Annotate(
				func() string {
					return formattingMode
				},
				fx.ResultTags(`name:"balda_telegram_formatting_mode"`),
			),
		),
		fx.Provide(
			fx.Annotate(
				func() bool {
					return cfg.Balda.Telegram.PlanUpdates
				},
				fx.ResultTags(`name:"balda_telegram_plan_updates"`),
			),
		),
		fx.Provide(
			fx.Annotate(
				func() bool {
					return strings.TrimSpace(cfg.Balda.Telegram.Token) != ""
				},
				fx.ResultTags(`name:"balda_telegram_enabled"`),
			),
		),
		fx.Provide(
			fx.Annotate(
				func() int {
					return cfg.Balda.Goal.MaxIterations
				},
				fx.ResultTags(`name:"balda_goal_max_iterations"`),
			),
		),
		fx.Provide(
			fx.Annotate(
				func() int {
					return automode.NormalizeMaxTurns(cfg.Balda.Features.AutoMode.MaxTurns)
				},
				fx.ResultTags(`name:"balda_automode_max_turns"`),
			),
		),
		fx.Provide(
			fx.Annotate(
				func() string { return strings.TrimSpace(ownerToken) },
				fx.ResultTags(`name:"balda_auth_token"`),
			),
		),
		fx.Provide(
			fx.Annotate(
				func() string {
					return cfg.Balda.Provider
				},
				fx.ResultTags(`name:"balda_provider"`),
			),
		),
		fx.Provide(
			fx.Annotate(
				func() string { return sessionMemoryProviderID },
				fx.ResultTags(`name:"balda_session_memory_provider"`),
			),
		),
		// Zulip transport
		fx.Provide(func() *baldazulip.Client {
			return baldazulip.NewClient(
				cfg.Balda.Zulip.ServerURL,
				cfg.Balda.Zulip.BotEmail,
				cfg.Balda.Zulip.APIKey,
			)
		}),
		fx.Provide(
			fx.Annotate(
				func() bool { return cfg.Balda.Zulip.Webhook.Enabled },
				fx.ResultTags(`name:"balda_zulip_webhook_enabled"`),
			),
		),
		fx.Provide(
			fx.Annotate(
				func() string { return strings.TrimSpace(cfg.Balda.Zulip.Webhook.ListenAddr) },
				fx.ResultTags(`name:"balda_zulip_listen_addr"`),
			),
		),
		fx.Provide(
			fx.Annotate(
				func() string { return strings.TrimSpace(cfg.Balda.Zulip.Webhook.Path) },
				fx.ResultTags(`name:"balda_zulip_webhook_path"`),
			),
		),
		fx.Provide(
			fx.Annotate(
				func() string { return strings.TrimSpace(cfg.Balda.Zulip.WebhookToken) },
				fx.ResultTags(`name:"balda_zulip_webhook_token"`),
			),
		),
		// Mattermost transport
		fx.Provide(
			fx.Annotate(
				func() bool { return cfg.Balda.Mattermost.Enabled },
				fx.ResultTags(`name:"balda_mattermost_enabled"`),
			),
		),
		fx.Provide(
			fx.Annotate(
				func() string { return strings.TrimSpace(cfg.Balda.Mattermost.ServerURL) },
				fx.ResultTags(`name:"balda_mattermost_server_url"`),
			),
		),
		fx.Provide(
			fx.Annotate(
				func() string { return strings.TrimSpace(cfg.Balda.Mattermost.Token) },
				fx.ResultTags(`name:"balda_mattermost_token"`),
			),
		),
		fx.Provide(
			fx.Annotate(
				func() string { return strings.TrimSpace(cfg.Balda.Mattermost.BotUserID) },
				fx.ResultTags(`name:"balda_mattermost_bot_user_id"`),
			),
		),
		fx.Provide(
			fx.Annotate(
				func() string { return strings.TrimSpace(cfg.Balda.Mattermost.BotUsername) },
				fx.ResultTags(`name:"balda_mattermost_bot_username"`),
			),
		),
		fx.Provide(
			fx.Annotate(
				func() bool { return cfg.Balda.Mattermost.CommandsEnabled },
				fx.ResultTags(`name:"balda_mattermost_commands_enabled"`),
			),
		),
		fx.Provide(
			fx.Annotate(
				func() string { return strings.TrimSpace(cfg.Balda.Mattermost.CommandsListenAddr) },
				fx.ResultTags(`name:"balda_mattermost_commands_listen_addr"`),
			),
		),
		fx.Provide(
			fx.Annotate(
				func() string { return strings.TrimSpace(cfg.Balda.Mattermost.CommandsPath) },
				fx.ResultTags(`name:"balda_mattermost_commands_path"`),
			),
		),
		fx.Provide(
			fx.Annotate(
				func() string { return strings.TrimSpace(cfg.Balda.Mattermost.CommandsToken) },
				fx.ResultTags(`name:"balda_mattermost_commands_token"`),
			),
		),
		fx.Provide(func() *baldaslackagent.Client {
			return baldaslackagent.NewClient(cfg.Balda.Slack.BotToken)
		}),
		fx.Provide(func() baldaslackagent.Config {
			return baldaslackagent.Config{
				Enabled:       cfg.Balda.Slack.Agent.Enabled,
				ListenAddr:    strings.TrimSpace(cfg.Balda.Slack.Agent.ListenAddr),
				EventsPath:    strings.TrimSpace(cfg.Balda.Slack.Agent.EventsPath),
				CommandsPath:  strings.TrimSpace(cfg.Balda.Slack.CommandsPath),
				SigningSecret: strings.TrimSpace(cfg.Balda.Slack.SigningSecret),
			}
		}),
		fx.Provide(func() baldaslackagent.AdapterConfig {
			return baldaslackagent.AdapterConfig{
				EnableStreaming:  cfg.Balda.Slack.Agent.EnableStreaming,
				SuggestedPrompts: cfg.Balda.Slack.Agent.SuggestedPrompts,
			}
		}),
		fx.Provide(func(provider baldastate.Provider) (*auth.OwnerStore, error) {
			return auth.NewCanonicalOwnerStore(provider.Users())
		}),
		fx.Provide(func(provider baldastate.Provider) *auth.TelegramProfileService {
			return auth.NewTelegramProfileService(provider.Users())
		}),
		fx.Provide(func(provider baldastate.Provider) (*auth.BindingInvitations, error) {
			store, ok := provider.Users().(usercmd.InvitationStore)
			if !ok {
				return nil, fmt.Errorf("binding invitation store is unavailable")
			}
			return auth.NewBindingInvitations(store)
		}),
		fx.Provide(func() *auth.BindingChannels {
			var channels []string
			if strings.TrimSpace(cfg.Balda.Telegram.Token) != "" {
				channels = append(channels, "telegram")
			}
			if cfg.Balda.Slack.Agent.Enabled {
				channels = append(channels, "slackagent")
			}
			if cfg.Balda.Zulip.Webhook.Enabled {
				channels = append(channels, "zulip")
			}
			if cfg.Balda.Mattermost.Enabled {
				channels = append(channels, "mattermost")
			}
			return auth.NewBindingChannels(channels)
		}),
		fx.Provide(func(provider baldastate.Provider) (*auth.DestinationStore, error) {
			return auth.NewDestinationStore(provider.AppKV())
		}),
		fx.Provide(aliasfx.NewService, aliasfx.NewDestinationResolver),
		fx.Provide(func(provider baldastate.Provider) webhook.DeliveryReceipts {
			return provider.Jobs()
		}),
		fx.Provide(func(provider baldastate.Provider) webhookapp.AdmissionStore {
			return provider.WebhookAdmissions()
		}),
		fx.Provide(func(provider baldastate.Provider) baldastate.WebhookAdmissionStore {
			return provider.WebhookAdmissions()
		}),
		fx.Provide(func(provider baldastate.Provider) *webhookmanagement.Service {
			return webhookmanagement.New(webhookroutefx.NewStore(provider))
		}),
		fx.Provide(func(provider baldastate.Provider) (*auth.InviteStore, error) {
			return auth.NewInviteStore(provider.AppKV())
		}),
		fx.Provide(func(provider baldastate.Provider) (*auth.ChannelTokenStore, error) {
			return auth.NewChannelTokenStore(provider.AppKV())
		}),
		fx.Provide(auth.NewChannelAuthService),
		fx.Provide(func(provider baldastate.Provider) *auth.CollaboratorStore {
			// Wrap the state.CollaboratorStore interface in *auth.CollaboratorStore
			// The wrapper delegates to the underlying store implementation
			return auth.NewCanonicalCollaboratorStore(provider.Users())
		}),
		fx.Provide(func(reg *mcpregistry.MapRegistry, reviewer *permissions.Service) *agentfactory.Factory {
			return agentfactory.New(
				normaCfg.Providers,
				reg,
				agentfactory.WithPermissionHandlerV3(baldaagent.NewPermissionHandler(reviewer, logger)),
				agentfactory.WithAvailabilityIndependentMCP(),
				agentfactory.WithACPInitializeTimeout(acpStartupTimeout),
			)
		}),
		fx.Provide(func(lifecycle fx.Lifecycle, runner *hooks.Runner, reader *pluginapp.HookReader, selection *providers.Service) (*hooknativeapp.Service, error) {
			native, err := hooknativeapp.New(runner, reader, "", nil,
				claude.New,
				codex.New,
				opencode.New,
			)
			if err != nil {
				return nil, err
			}
			native.ConfigureDefault(func(ctx context.Context) (string, agentconfig.Config, error) {
				graph, err := selection.CompileDefault(ctx, cfg.Balda.Provider)
				if err != nil {
					return "", agentconfig.Config{}, err
				}
				id := graph.Binding.RootProviderID
				if _, remote := graph.SSH(id); remote {
					return id, agentconfig.Config{}, nil
				}
				return id, graph.Configs[id], nil
			})
			lifecycle.Append(fx.Hook{OnStop: func(context.Context) error { return native.Close() }})
			return native, nil
		}),
		fx.Provide(func(reg *mcpregistry.MapRegistry, reviewer *permissions.Service, native *hooknativeapp.Service) baldaagent.ScopedRuntimeFactory {
			factory := catalogapp.NewProviderFactory(normaCfg.Providers, reg,
				agentfactory.WithPermissionHandlerV3(baldaagent.NewPermissionHandler(reviewer, logger)),
				agentfactory.WithACPInitializeTimeout(acpStartupTimeout))
			factory.ConfigureNativeHooks(native)
			return factory
		}),
		tgbotkit.Module,
		natsbus.Module,
		baldaexecution.Module,
		baldajobs.Module,
		questions.Module,
		permissions.Module,
		pluginapp.Module,
		skillfx.Module,
		chatarchivefx.Module,
		sessionapp.Module,
		lifetimeapp.Module,
		modelapp.Module,
		providerapp.Module,
		sessionturnapp.Module,
		fx.Provide(func(provider baldastate.Provider, plugins *pluginapp.Service) *pluginapp.HookReader {
			managed := hooks.ManagedExecutionSnapshotReader(provider.HookManagement())
			return plugins.NewHookReader(managed)
		}),
		fx.Provide(func(reader *pluginapp.HookReader) *hooks.Runner {
			return hooks.NewRunner(reader)
		}),
		hookfx.Module,
		controlapp.Module,
		managedTransportModule,
		deliveryfx.Module,
		startupnotifyapp.Module,
		startupnotifyfx.Module,
		slackagentfx.Module,
		telegramfx.Module,
		zulipfx.Module,
		mattermostfx.Module,
		catalogapp.Module,
		deliveryworkflow.Module,
		commandoutboxfx.Module,
		commandfx.Module,
		chatfx.Module,
		fx.Provide(fx.Annotate(
			func(service *questions.Service) deliveryworkflow.QuestionDeliveryBinder { return service },
		)),
		fx.Provide(
			func(provider baldastate.Provider) startupnotifyapp.UserReader { return provider.Users() },
			func(router *baldachannel.Router) startupnotifyapp.Sender { return router },
		),
		jobexec.Module,
		actorsfx.Module,
		scheduledjobs.Module,
		handlersfx.Module,
		webhookfx.Module,
		fx.Invoke(func(manager *webhookmanagement.Service) error {
			return manager.ReconcileConfig(context.Background(), configuredWebhookRoutes(inboundWebhookConfig))
		}),
		fx.Provide(
			internalmcp.NewInternalMCPManager,
		),
		fx.Invoke(func(runtime *backoffice.Runtime, manager *baldasession.Manager) error {
			return runtime.ConfigureProviderInspector(manager)
		}),
		fx.Invoke(registerApplicationLifecycle),
	)
}

func validateSessionInstructionsConfig(cfg SessionInstructionsConfig) error {
	if cfg.MaxTotalBytes < 0 {
		return fmt.Errorf("balda.session_instructions.max_total_bytes must not be negative")
	}
	return nil
}

func validateBaldaMCPConfiguration(normaCfg runtimeconfig.RuntimeConfig) error {
	errs := make([]string, 0)

	for id := range normaCfg.MCPServers {
		if id == bundledBaldaMCPServerID {
			errs = append(errs, `runtime.mcp_servers.balda is reserved for the built-in balda MCP server`)
		}
	}

	if len(errs) == 0 {
		return nil
	}
	sort.Strings(errs)
	return fmt.Errorf("invalid balda MCP configuration: %s", strings.Join(errs, "; "))
}

func openBaldaStateProvider(ctx context.Context, stateDir string, database baldastate.DatabaseConfig) (baldastate.Provider, error) {
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		return nil, fmt.Errorf("create balda state dir: %w", err)
	}
	provider, err := baldastate.Open(ctx, database)
	if err != nil {
		return nil, fmt.Errorf("open balda state provider: %w", err)
	}
	return provider, nil
}

func resolveWorkspaceSessionsDir(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return defaultWorkspaceSessionsDirName, nil
	}
	if strings.Contains(trimmed, "/") || strings.Contains(trimmed, "\\") || filepath.IsAbs(trimmed) {
		return "", fmt.Errorf("invalid balda.workspace.sessions_dir %q: expected a single directory name", raw)
	}
	if !configIdentifierPattern.MatchString(trimmed) {
		return "", fmt.Errorf("invalid balda.workspace.sessions_dir %q: must match %q", raw, configIdentifierPattern.String())
	}
	return trimmed, nil
}

func resolveWorkspaceBaseBranch(
	ctx context.Context,
	workingDir string,
	configuredBranch string,
	workspaceEnabled bool,
) (branch string, source string, err error) {
	configured := strings.TrimSpace(configuredBranch)
	if !workspaceEnabled {
		if configured == "" {
			return "", "disabled", nil
		}
		return configured, "config", nil
	}

	if configured != "" {
		ref := "refs/heads/" + configured
		if err := git.GitRunCmdErr(ctx, workingDir, "git", "show-ref", "--verify", "--quiet", ref); err == nil {
			return configured, "config", nil
		}
	}

	headBranch, err := git.CurrentBranch(ctx, workingDir)
	if err != nil {
		return "", "", fmt.Errorf("resolve balda.workspace.base_branch: %w", err)
	}
	return headBranch, "head", nil
}

func resolveWorkspaceEnabledForApp(
	ctx context.Context,
	modeRaw string,
	workingDir string,
	configuredBaseBranch string,
	isGitRepo func(context.Context, string) bool,
) (WorkspaceMode, bool, error) {
	mode, enabled, err := ResolveWorkspaceEnabled(ctx, modeRaw, workingDir, isGitRepo)
	if err != nil {
		return "", false, err
	}

	// In auto mode, keep startup safe: if base branch can't be resolved yet
	// (for example unborn HEAD), run without git workspaces.
	if mode == WorkspaceModeAuto && enabled {
		if _, _, err := resolveWorkspaceBaseBranch(ctx, workingDir, configuredBaseBranch, true); err != nil {
			return mode, false, nil
		}
	}

	return mode, enabled, nil
}

func validateSessionPersistence(raw string) (string, error) {
	mode := strings.ToLower(strings.TrimSpace(raw))
	if mode == "" {
		mode = sessionPersistenceSQLite
	}
	switch mode {
	case sessionPersistenceMemory, sessionPersistenceSQLite:
		return mode, nil
	default:
		return "", fmt.Errorf("invalid balda.sessions.persistence %q: supported values are %q and %q", raw, sessionPersistenceMemory, sessionPersistenceSQLite)
	}
}

func validateExecutionConfigLint(executionCfg baldaexecution.Config, sharedListenAddr string, webhookCfg webhook.Config) error {
	errs := make([]string, 0)

	streamNames := map[string]string{
		"balda.execution.commands.stream": executionCfg.Commands.Stream,
		"balda.execution.events.stream":   executionCfg.Events.Stream,
		"balda.execution.dlq.stream":      executionCfg.DLQ.Stream,
	}
	if executionCfg.Memory.Enabled {
		streamNames["balda.session_memory.stream"] = executionCfg.Memory.Stream
	}
	for field, value := range streamNames {
		if err := validateIdentifierValue(field, value); err != nil {
			errs = append(errs, err.Error())
		}
	}
	seenStreamNames := make(map[string]struct{}, len(streamNames))
	for _, value := range streamNames {
		normalized := strings.ToLower(strings.TrimSpace(value))
		if _, ok := seenStreamNames[normalized]; ok {
			if executionCfg.Memory.Enabled {
				errs = append(errs, "configured JetStream stream names must be distinct")
			} else {
				errs = append(errs, "balda.execution.commands.stream, balda.execution.events.stream, and balda.execution.dlq.stream must be distinct")
			}
			break
		}
		seenStreamNames[normalized] = struct{}{}
	}

	consumerNames := map[string]string{
		"balda.execution.commands.consumer": executionCfg.Commands.Consumer,
		"balda.execution.events.consumer":   baldaexecution.DefaultEventProjectorConsumer,
	}
	if executionCfg.Memory.Enabled {
		consumerNames["balda.session_memory.consumer"] = executionCfg.Memory.Consumer
	}
	for field, value := range consumerNames {
		if err := validateIdentifierValue(field, value); err != nil {
			errs = append(errs, err.Error())
		}
	}
	if strings.EqualFold(strings.TrimSpace(executionCfg.Commands.Consumer), strings.TrimSpace(baldaexecution.DefaultEventProjectorConsumer)) {
		errs = append(errs, "balda.execution.commands.consumer must differ from balda.execution.events.consumer")
	}
	if executionCfg.Memory.Enabled {
		if strings.EqualFold(strings.TrimSpace(executionCfg.Memory.Consumer), strings.TrimSpace(executionCfg.Commands.Consumer)) ||
			strings.EqualFold(strings.TrimSpace(executionCfg.Memory.Consumer), baldaexecution.DefaultEventProjectorConsumer) {
			errs = append(errs, "balda.session_memory.consumer must differ from runtime consumers")
		}
	}

	if webhookCfg.Enabled {
		host := strings.TrimSpace(sharedListenAddr)
		publicListenAddress := false
		if host != "" {
			if parsedHost, _, err := net.SplitHostPort(host); err == nil {
				host = strings.TrimSpace(parsedHost)
			}
			host = strings.Trim(host, "[]")
			switch {
			case host == "", host == "0.0.0.0", host == "::":
				publicListenAddress = true
			case strings.EqualFold(host, "localhost"):
				publicListenAddress = false
			default:
				ip := net.ParseIP(host)
				publicListenAddress = ip == nil || !ip.IsLoopback()
			}
		}
		if publicListenAddress {
			unsecuredRoutes := make([]string, 0)
			for routeName, route := range webhookCfg.Routes {
				authType := strings.ToLower(strings.TrimSpace(route.Auth.Type))
				authValue := strings.TrimSpace(route.Auth.Value)
				if authType == "header" && authValue != "" {
					continue
				}
				unsecuredRoutes = append(unsecuredRoutes, routeName)
			}
			if len(unsecuredRoutes) > 0 {
				sort.Strings(unsecuredRoutes)
				errs = append(errs, fmt.Sprintf(
					"balda.http.listen_addr %q is publicly reachable; routes %s must configure auth.type=header with a non-empty auth value",
					sharedListenAddr,
					strings.Join(unsecuredRoutes, ", "),
				))
			}
		}
	}

	if len(errs) == 0 {
		return nil
	}
	return fmt.Errorf("invalid runtime configuration: %s", strings.Join(errs, "; "))
}

func validateZulipConfig(cfg ZulipConfig) error {
	if !cfg.Webhook.Enabled {
		return nil
	}
	if strings.TrimSpace(cfg.WebhookToken) == "" {
		return fmt.Errorf("balda.zulip.webhook_token is required when Zulip webhook is enabled")
	}
	if path := strings.TrimSpace(cfg.Webhook.Path); path != "" && !strings.HasPrefix(path, "/") {
		return fmt.Errorf("balda.zulip.webhook.path must start with /")
	}
	if err := baldazulip.ValidateConfig(cfg.ServerURL, cfg.BotEmail, cfg.APIKey); err != nil {
		return err
	}
	return nil
}

func validateSlackConfig(cfg SlackConfig) error {
	if !cfg.Enabled && !cfg.Agent.Enabled {
		return nil
	}
	if strings.TrimSpace(cfg.BotToken) == "" {
		return fmt.Errorf("balda.slack.bot_token is required when Slack transports are enabled")
	}
	if strings.TrimSpace(cfg.SigningSecret) == "" {
		return fmt.Errorf("balda.slack.signing_secret is required when Slack transports are enabled")
	}
	if path := strings.TrimSpace(cfg.EventsPath); path != "" && !strings.HasPrefix(path, "/") {
		return fmt.Errorf("balda.slack.events_path must start with /")
	}
	if path := strings.TrimSpace(cfg.CommandsPath); path != "" && !strings.HasPrefix(path, "/") {
		return fmt.Errorf("balda.slack.commands_path must start with /")
	}
	if cfg.Agent.Enabled {
		if path := strings.TrimSpace(cfg.Agent.EventsPath); path != "" && !strings.HasPrefix(path, "/") {
			return fmt.Errorf("balda.slack.agent.events_path must start with /")
		}
		if strings.TrimSpace(cfg.Agent.EventsPath) != "" && strings.TrimSpace(cfg.Agent.EventsPath) == strings.TrimSpace(cfg.EventsPath) {
			return fmt.Errorf("balda.slack.agent.events_path must differ from balda.slack.events_path")
		}
		commandsPath := strings.TrimSpace(cfg.CommandsPath)
		if commandsPath == "" {
			commandsPath = "/slack/commands"
		}
		agentEventsPath := strings.TrimSpace(cfg.Agent.EventsPath)
		if agentEventsPath == "" {
			agentEventsPath = "/slack/agent/events"
		}
		if commandsPath == agentEventsPath {
			return fmt.Errorf("balda.slack.commands_path must differ from balda.slack.agent.events_path")
		}
	}
	return nil
}

func validateMattermostConfig(cfg MattermostConfig) error {
	if cfg.CommandsEnabled && !cfg.Enabled {
		return fmt.Errorf("balda.mattermost.commands_enabled requires balda.mattermost.enabled")
	}
	if !cfg.Enabled {
		return nil
	}
	if err := baldamattermost.ValidateConfig(cfg.ServerURL, cfg.Token); err != nil {
		return err
	}
	if strings.TrimSpace(cfg.BotUserID) == "" {
		return fmt.Errorf("balda.mattermost.bot_user_id is required when the Mattermost transport is enabled")
	}
	if strings.TrimSpace(cfg.BotUsername) == "" {
		return fmt.Errorf("balda.mattermost.bot_username is required when the Mattermost transport is enabled")
	}
	if cfg.CommandsEnabled && strings.TrimSpace(cfg.CommandsToken) == "" {
		return fmt.Errorf("balda.mattermost.commands_token is required when slash commands are enabled")
	}
	return nil
}

func validateIdentifierValue(field, value string) error {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return fmt.Errorf("%s is required", field)
	}
	if !configIdentifierPattern.MatchString(trimmed) {
		return fmt.Errorf("%s must match %q", field, configIdentifierPattern.String())
	}
	return nil
}

func buildInboundWebhookConfig(cfg BaldaConfig) webhook.Config {
	routes := make(map[string]webhook.RouteConfig, len(cfg.Webhooks.Routes))
	for routeName, route := range cfg.Webhooks.Routes {
		var reportTo *webhook.RouteTargetConfig
		if route.Envelope.ReportTo != nil {
			reportTo = &webhook.RouteTargetConfig{
				Target: strings.TrimSpace(route.Envelope.ReportTo.Target),
				Key:    strings.TrimSpace(route.Envelope.ReportTo.Key),
			}
		}
		authValue := strings.TrimSpace(route.Auth.Value)
		if authValue == "" {
			if envKey := strings.TrimSpace(route.Auth.SecretEnv); envKey != "" {
				authValue = strings.TrimSpace(os.Getenv(envKey))
			}
		}
		routes[strings.TrimSpace(routeName)] = webhook.RouteConfig{
			PromptTemplate: strings.TrimSpace(route.PromptTemplate),
			Envelope: webhook.RouteEnvelopeConfig{
				ReportTo:      reportTo,
				AckOnDelivery: route.Envelope.AckOnDelivery,
			},
			Auth: webhook.RouteAuthConfig{
				Type:   strings.TrimSpace(route.Auth.Type),
				Header: strings.TrimSpace(route.Auth.Header),
				Value:  authValue,
			},
			Dedupe: webhook.RouteDedupeConfig{
				Source: strings.TrimSpace(route.Dedupe.Source),
				Header: strings.TrimSpace(route.Dedupe.Header),
			},
		}
	}

	return webhook.Config{
		Enabled:    cfg.Webhooks.Enabled,
		ListenAddr: strings.TrimSpace(cfg.Webhooks.ListenAddr),
		Routes:     routes,
	}
}

func validateWebhookRawConfig(cfg WebhooksConfig) error {
	for name, route := range cfg.Routes {
		if !webhookroutecmd.ValidName(name) {
			return fmt.Errorf("balda.webhooks.routes.%s: invalid route slug", name)
		}
		if _, exists := route.Unsupported["path"]; exists {
			return fmt.Errorf("balda.webhooks.routes.%s.path is obsolete; use the route name as slug", name)
		}
		if len(route.Envelope.Unsupported) > 0 {
			return fmt.Errorf("balda.webhooks.routes envelope contains unsupported fields; use optional report_to and ack_on_delivery")
		}
		if route.Envelope.ReportTo != nil && len(route.Envelope.ReportTo.Unsupported) > 0 {
			return fmt.Errorf("balda.webhooks.routes envelope.report_to contains unsupported fields; use target and key")
		}
	}
	return nil
}

func newSessionMemoryScopeResolver(contributions []sessionmemoryapp.ScopeClassifierContribution, provider baldastate.Provider) sessionmemoryapp.ScopeResolver {
	return sessionmemoryapp.NewScopeResolverFromContributions(contributions).WithOrigins(func(ctx context.Context, channel string) (string, bool, error) {
		set, err := provider.Integrations().Destinations(ctx, channel)
		return set.OriginID, set.Imported || len(set.Connections) > 0, err
	})
}
