package balda

import (
	"context"
	"errors"
	"fmt"
	"strings"

	baldaagent "github.com/baldaworks/balda/core/internal/apps/balda/agent"
	"github.com/baldaworks/balda/core/internal/apps/balda/catalogapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/channel/mattermost"
	baldaslackagent "github.com/baldaworks/balda/core/internal/apps/balda/channel/slackagent"
	baldatelegram "github.com/baldaworks/balda/core/internal/apps/balda/channel/telegram"
	"github.com/baldaworks/balda/core/internal/apps/balda/channel/zulip"
	natsbus "github.com/baldaworks/balda/core/internal/apps/balda/eventbus/nats"
	baldaexecution "github.com/baldaworks/balda/core/internal/apps/balda/execution"
	"github.com/baldaworks/balda/core/internal/apps/balda/integrations"
	"github.com/baldaworks/balda/core/internal/apps/balda/internalmcp"
	"github.com/baldaworks/balda/core/internal/apps/balda/mcpmanage"
	"github.com/baldaworks/balda/core/internal/apps/balda/memory"
	"github.com/baldaworks/balda/core/internal/apps/balda/paths"
	"github.com/baldaworks/balda/core/internal/apps/balda/permissionfmt"
	"github.com/baldaworks/balda/core/internal/apps/balda/permissions"
	"github.com/baldaworks/balda/core/internal/apps/balda/providers"
	"github.com/baldaworks/balda/core/internal/apps/balda/questions"
	"github.com/baldaworks/balda/core/internal/apps/balda/secrets"
	"github.com/baldaworks/balda/core/internal/apps/balda/session"
	"github.com/baldaworks/balda/core/internal/apps/balda/sessionapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/sessionmemoryapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/sessionmemorymcp"
	"github.com/baldaworks/balda/core/internal/apps/balda/sshconnections"
	baldastate "github.com/baldaworks/balda/core/internal/apps/balda/state"
	"github.com/baldaworks/balda/core/internal/apps/sessionmcp"
	"github.com/baldaworks/balda/core/internal/git"
	portableapp "github.com/baldaworks/balda/core/sessionmemory/app"
	portmcp "github.com/baldaworks/balda/core/sessionmemory/mcp"
	actortransport "github.com/baldaworks/go-actorlayer/transport"
	"github.com/baldaworks/runtime/v2/agentconfig"
	"github.com/baldaworks/runtime/v2/agentfactory"
	runtimeconfig "github.com/baldaworks/runtime/v2/appconfig"
	"github.com/baldaworks/runtime/v2/mcpregistry"
	"github.com/ipfans/fxlogger"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"go.uber.org/fx"
	adksession "google.golang.org/adk/v2/session"
)

// PreflightRuntime validates Balda app wiring and base runtime lifecycle without
// resolving or launching the selected agent provider or channel loops.
func PreflightRuntime(
	ctx context.Context,
	cfg Config,
	normaCfg runtimeconfig.RuntimeConfig,
	runtimeLoadOpts runtimeconfig.RuntimeLoadOptions,
) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	acpStartupTimeout, err := cfg.Balda.ResolveACPStartupTimeout()
	if err != nil {
		return err
	}
	logger := log.Logger.With().Str("component", "balda.preflight").Logger()
	workingDir, err := paths.ResolveWorkingDir(cfg.Balda.WorkingDir)
	if err != nil {
		return fmt.Errorf("resolve balda working_dir: %w", err)
	}
	if err := validateBaldaMCPConfiguration(normaCfg); err != nil {
		return err
	}
	if err := validateSessionInstructionsConfig(cfg.Balda.SessionInstructions); err != nil {
		return err
	}
	formattingMode, err := baldatelegram.ValidateFormattingMode(cfg.Balda.Telegram.FormattingMode)
	if err != nil {
		return err
	}
	permissionConfig, err := permissions.ParseConfig(cfg.Balda.Permissions.Mode, cfg.Balda.Permissions.Timeout)
	if err != nil {
		return err
	}
	permissionStructured, err := permissionfmt.NewStructuredRegistry()
	if err != nil {
		return fmt.Errorf("build permission structured registry: %w", err)
	}
	permissionReviewer := permissions.New(permissionConfig, nil, nil, permissionStructured, logger)
	stateDir, err := paths.ResolveStateDir(workingDir, cfg.Balda.StateDir)
	if err != nil {
		return fmt.Errorf("resolve balda state_dir: %w", err)
	}
	database, err := cfg.Balda.Database.Resolve(workingDir, stateDir)
	if err != nil {
		return err
	}
	sessionPersistence, err := validateSessionPersistence(cfg.Balda.Sessions.Persistence)
	if err != nil {
		return err
	}
	workspaceSessionsDir, err := resolveWorkspaceSessionsDir(cfg.Balda.Workspace.SessionsDir)
	if err != nil {
		return err
	}
	inboundWebhookConfig := buildInboundWebhookConfig(cfg.Balda)
	executionConfig := executionConfigFromBalda(cfg.Balda)
	sharedHTTP, err := cfg.Balda.ResolveHTTP()
	if err != nil {
		return err
	}
	if err := validateExecutionConfigLint(executionConfig, sharedHTTP.ListenAddr, inboundWebhookConfig); err != nil {
		return err
	}
	if err := validateSessionMemoryConfig(cfg.Balda.SessionMemory); err != nil {
		return err
	}
	sessionMemorySearchTimeout, err := sessionMemorySearchTimeout(cfg.Balda.SessionMemory)
	if err != nil {
		return err
	}
	eventBusConfig, err := cfg.Balda.NATS.Normalized()
	if err != nil {
		return err
	}
	if err := validateZulipConfig(cfg.Balda.Zulip); err != nil {
		return err
	}
	if err := validateSlackConfig(cfg.Balda.Slack); err != nil {
		return err
	}
	logSlackModeDiagnostics(logger, cfg.Balda.Slack)

	workspaceMode, workspaceEnabled, err := resolveWorkspaceEnabledForApp(
		ctx,
		cfg.Balda.Workspace.Mode,
		workingDir,
		cfg.Balda.Workspace.BaseBranch,
		git.Available,
	)
	if err != nil {
		return err
	}
	baseBranch, _, err := resolveWorkspaceBaseBranch(ctx, workingDir, cfg.Balda.Workspace.BaseBranch, workspaceEnabled)
	if err != nil {
		return err
	}
	logger.Info().
		Str("workspace_mode", string(workspaceMode)).
		Bool("workspace_enabled", workspaceEnabled).
		Str("workspace_base_branch", baseBranch).
		Msg("balda preflight workspace resolved")

	mcpServers := make(map[string]agentconfig.MCPServerConfig, len(normaCfg.MCPServers))
	for k, v := range normaCfg.MCPServers {
		mcpServers[k] = v
	}
	mcpReg := mcpregistry.New(mcpServers)
	sessionMemoryProviderID, err := resolveSessionMemoryProviderID(cfg.Balda.SessionMemory, cfg.Balda.Provider)
	if err != nil {
		return err
	}

	var runtimeManager *baldaagent.RuntimeManager
	var mcpManager *internalmcp.InternalMCPManager

	app := fx.New(
		fx.WithLogger(
			fxlogger.WithZerolog(
				logger,
			),
		),
		fx.Supply(logger, normaCfg, workingDir, mcpReg, eventBusConfig, executionConfig),
		fx.Provide(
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
			func(publisher *sessionmemoryapp.IngressOutboxPublisher, resolver sessionmemoryapp.ScopeResolver) *sessionmemoryapp.TurnCapture {
				if !cfg.Balda.SessionMemory.Enabled {
					return sessionmemoryapp.NewTurnCapture(nil, resolver)
				}
				return sessionmemoryapp.NewTurnCapture(publisher, resolver)
			},
			func(publisher *sessionmemoryapp.IngressOutboxPublisher, resolver sessionmemoryapp.ScopeResolver) *sessionmemoryapp.BoundaryCapture {
				if !cfg.Balda.SessionMemory.Enabled {
					return sessionmemoryapp.NewBoundaryCapture(nil, resolver)
				}
				return sessionmemoryapp.NewBoundaryCapture(publisher, resolver)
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
			func(lc fx.Lifecycle) (baldastate.Provider, error) {
				provider, openErr := openBaldaStateProvider(ctx, stateDir, database)
				if openErr != nil {
					return nil, openErr
				}
				lc.Append(fx.Hook{OnStop: func(context.Context) error { return provider.Close() }})
				return provider, nil
			},
			func() (*secrets.Root, error) {
				return secrets.NewRoot(cfg.Balda.Security.Key)
			},
			newIntegrationCredentials,
			newSSHConnections,
			provideSSHRuntime(acpStartupTimeout),
			func(root *secrets.Root) (*secrets.Protector, error) {
				return root.Protector(secrets.ScopeProviderRevision)
			},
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
			func(provider baldastate.Provider, protector *secrets.Protector) *providers.Service {
				return providers.New(normaCfg.Providers, provider.ProviderManagement(), protector)
			},
			func(provider baldastate.Provider) *memory.Store {
				return memory.NewStore(provider.AppKV(), stateDir, cfg.Balda.Memory.Enabled)
			},
			func() session.ArchiveLifecycle {
				// Preflight admits no conversations and must not reconcile memory
				// lifetimes as though this provider check were a new application boot.
				return nil
			},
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
			func(provider baldastate.Provider) baldastate.QuestionStore {
				return provider.Questions()
			},
			fx.Annotate(
				func(provider baldastate.Provider) adksession.Service {
					if sessionPersistence == sessionPersistenceSQLite {
						return provider.RuntimeSessions()
					}
					return adksession.InMemoryService()
				},
				fx.ResultTags(`name:"balda_runtime_session_service"`),
			),
			fx.Annotate(
				func() bool { return sessionPersistence == sessionPersistenceSQLite },
				fx.ResultTags(`name:"balda_sessions_persistent"`),
			),
			fx.Annotate(
				func() bool { return workspaceEnabled },
				fx.ResultTags(`name:"balda_workspace_enabled"`),
			),
			fx.Annotate(
				func() string { return workspaceSessionsDir },
				fx.ResultTags(`name:"balda_workspace_sessions_dir"`),
			),
			fx.Annotate(
				func() string { return baseBranch },
				fx.ResultTags(`name:"balda_workspace_base_branch"`),
			),
			fx.Annotate(
				func() string { return strings.TrimSpace(cfg.Balda.Provider) },
				fx.ResultTags(`name:"balda_provider"`),
			),
			fx.Annotate(
				func() []string { return append([]string(nil), cfg.Balda.MCPServers...) },
				fx.ResultTags(`name:"balda_mcp_servers"`),
			),
			fx.Annotate(
				func() string { return strings.TrimSpace(cfg.Balda.GlobalInstruction) },
				fx.ResultTags(`name:"balda_global_instruction"`),
			),
			fx.Annotate(
				func() int { return cfg.Balda.SessionInstructions.MaxTotalBytes },
				fx.ResultTags(`name:"balda_session_instruction_max_total_bytes"`),
			),
			fx.Annotate(
				func() string { return formattingMode },
				fx.ResultTags(`name:"balda_telegram_formatting_mode"`),
			),
			func(reg *mcpregistry.MapRegistry) *agentfactory.Factory {
				return agentfactory.New(
					normaCfg.Providers,
					reg,
					agentfactory.WithPermissionHandlerV3(baldaagent.NewPermissionHandler(permissionReviewer, logger)),
					agentfactory.WithAvailabilityIndependentMCP(),
					agentfactory.WithACPInitializeTimeout(acpStartupTimeout),
				)
			},
			func(reg *mcpregistry.MapRegistry) baldaagent.ScopedRuntimeFactory {
				return catalogapp.NewProviderFactory(
					normaCfg.Providers,
					reg,
					agentfactory.WithPermissionHandlerV3(baldaagent.NewPermissionHandler(permissionReviewer, logger)),
					agentfactory.WithACPInitializeTimeout(acpStartupTimeout),
				)
			},
			baldaagent.NewRunnerFactory,
			baldaagent.NewBuilder,
			baldaagent.NewRuntimeManager,
			func(builder *baldaagent.Builder) session.AgentBuilder {
				return sessionapp.SessionAgentBuilderAdapter{Builder: builder}
			},
			func(manager *baldaagent.RuntimeManager) session.RuntimeManager {
				return sessionapp.SessionRuntimeManagerAdapter{Manager: manager}
			},
			fx.Annotate(
				func(workingDir string, stateDir string, baseBranch string, sessionsDir string) session.WorkspaceManager {
					return sessionapp.SessionWorkspaceManagerAdapter{
						Manager: baldaagent.NewWorkspaceManagerWithSessionsDir(workingDir, stateDir, baseBranch, sessionsDir),
					}
				},
				fx.ParamTags(``, `name:"balda_state_dir"`, `name:"balda_workspace_base_branch"`, `name:"balda_workspace_sessions_dir"`),
			),
			fx.Annotate(
				func(capture *sessionmemoryapp.BoundaryCapture) session.BoundaryObserver {
					return sessionapp.SessionBoundaryObserverAdapter{Capture: capture}
				},
				fx.As(new(session.BoundaryObserver)),
			),
			session.NewManager,
			func(manager *session.Manager, dispatcher actortransport.Dispatcher, logger zerolog.Logger) *sessionapp.ProgressService {
				return sessionapp.NewProgressService(manager, dispatcher, nil, logger)
			},
			internalmcp.NewInternalMCPManager,
		),
		natsbus.Module,
		questions.Module,
		preflightScopeClassifiers(),
		fx.Populate(&runtimeManager, &mcpManager),
		fx.Invoke(func(lc fx.Lifecycle, manager *internalmcp.InternalMCPManager, runtimeManager *baldaagent.RuntimeManager, memoryRuntime *portableapp.Runtime, provider baldastate.Provider, mcpCredentials *mcpmanage.Service, providerCredentials *providers.Service, integrationCredentials *integrations.Credentials, sshCredentials *sshconnections.Service) {
			lc.Append(fx.Hook{OnStart: func(ctx context.Context) error {
				if err := mcpCredentials.ValidateCredentials(ctx, provider.MCP()); err != nil {
					return fmt.Errorf("validate retained MCP credentials: %w", err)
				}
				if err := providerCredentials.ValidateCredentials(ctx); err != nil {
					return fmt.Errorf("validate retained provider credentials: %w", err)
				}
				if err := sshCredentials.ValidateCredentials(ctx); err != nil {
					return fmt.Errorf("validate retained SSH credentials: %w", err)
				}
				if err := integrationCredentials.ValidateCredentials(ctx, provider.Integrations()); err != nil {
					return fmt.Errorf("validate retained integration credentials: %w", err)
				}
				if err := manager.EnsureStarted(ctx); err != nil {
					_ = manager.Stop(context.Background())
					return fmt.Errorf("start bundled internal MCP servers: %w", err)
				}
				if err := startSessionMemoryRuntime(ctx, memoryRuntime); err != nil {
					_ = manager.Stop(context.Background())
					return fmt.Errorf("start session-memory runtime: %w", err)
				}
				return nil
			}, OnStop: func(ctx context.Context) error {
				return errors.Join(runtimeManager.Stop(ctx), closeSessionMemoryRuntime(ctx, memoryRuntime), manager.Stop(ctx))
			}})
		}),
	)
	if err := app.Err(); err != nil {
		return err
	}
	if runtimeManager == nil || mcpManager == nil {
		return fmt.Errorf("balda preflight wiring incomplete")
	}
	if err := app.Start(ctx); err != nil {
		return err
	}
	if err := app.Stop(ctx); err != nil {
		return err
	}
	return nil
}

// Preflight needs locator classification, without transport clients or ingress.
func preflightScopeClassifiers() fx.Option {
	return fx.Supply(fx.Annotate([]sessionmemoryapp.ScopeClassifierContribution{
		{ChannelType: baldatelegram.ChannelType, Classifier: baldatelegram.ClassifyLocatorScope},
		{ChannelType: zulip.ChannelType, Classifier: zulip.ClassifyLocatorScope},
		{ChannelType: mattermost.ChannelType, Classifier: mattermost.ClassifyLocatorScope},
		{ChannelType: baldaslackagent.ChannelType, Classifier: baldaslackagent.ClassifyLocatorScope},
	}, fx.ResultTags(`group:"balda_session_memory_scope_classifier,flatten"`)))
}

func logSlackModeDiagnostics(logger zerolog.Logger, cfg SlackConfig) {
	capabilities := normalizedSlackAgentCapabilities(cfg)
	logger.Info().
		Bool("slack_enabled", cfg.Enabled).
		Bool("slack_agent_enabled", capabilities.Enabled).
		Bool("slack_agent_http_events", capabilities.HTTPEvents).
		Str("slack_agent_endpoint", slackAgentEndpoint(cfg.Agent)).
		Bool("slack_agent_status", capabilities.Status).
		Bool("slack_agent_questions", capabilities.Questions).
		Bool("slack_agent_wait", capabilities.Wait).
		Bool("slack_agent_streaming", capabilities.Streaming).
		Bool("slack_agent_suggested_prompts", capabilities.SuggestedPrompts).
		Msg("balda preflight slack mode diagnostics")
}

func normalizedSlackAgentCapabilities(cfg SlackConfig) baldaslackagent.Capabilities {
	ready := cfg.Agent.Enabled && strings.TrimSpace(cfg.BotToken) != "" && strings.TrimSpace(cfg.SigningSecret) != ""
	if path := strings.TrimSpace(cfg.Agent.EventsPath); path != "" && !strings.HasPrefix(path, "/") {
		ready = false
	}
	return baldaslackagent.Capabilities{
		Enabled:          cfg.Agent.Enabled,
		HTTPEvents:       ready,
		Status:           ready,
		Questions:        ready,
		Wait:             ready,
		Streaming:        ready && cfg.Agent.EnableStreaming,
		SuggestedPrompts: ready && cfg.Agent.SuggestedPrompts,
	}
}

func slackAgentEndpoint(cfg SlackAgentConfig) string {
	address := strings.TrimSpace(cfg.ListenAddr)
	if address == "" {
		address = ":8092"
	}
	path := strings.TrimSpace(cfg.EventsPath)
	if path == "" {
		path = "/slack/agent/events"
	}
	return address + path
}

func executionConfigFromBalda(cfg BaldaConfig) baldaexecution.Config {
	executionConfig := baldaexecution.Config{
		Commands: baldaexecution.CommandConfig{
			Stream:        strings.TrimSpace(cfg.Execution.Commands.Stream),
			Consumer:      strings.TrimSpace(cfg.Execution.Commands.Consumer),
			AckWait:       strings.TrimSpace(cfg.Execution.Commands.AckWait),
			MaxDeliver:    cfg.Execution.Commands.MaxDeliver,
			MaxAckPending: cfg.Execution.Commands.MaxAckPending,
			FetchBatch:    cfg.Execution.Commands.FetchBatch,
			FetchWait:     strings.TrimSpace(cfg.Execution.Commands.FetchWait),
		},
		Events: baldaexecution.EventStreamConfig{Stream: strings.TrimSpace(cfg.Execution.Events.Stream)},
		DLQ:    baldaexecution.DLQConfig{Stream: strings.TrimSpace(cfg.Execution.DLQ.Stream)},
		Memory: sessionMemoryExecutionConfig(cfg.SessionMemory),
	}
	normalized, err := executionConfig.Normalized()
	if err != nil {
		return executionConfig
	}
	return normalized
}
