package agent

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"text/template"

	"github.com/baldaworks/balda/core/internal/apps/balda/chatarchivecmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/paths"
	"github.com/baldaworks/balda/core/internal/apps/balda/sessioncmd"
	"github.com/baldaworks/balda/core/internal/git"
	"github.com/baldaworks/runtime/v2/agentconfig"
	"github.com/baldaworks/runtime/v2/agentfactory"
	"github.com/baldaworks/runtime/v2/agentproduct"
	runtimeconfig "github.com/baldaworks/runtime/v2/appconfig"
	"github.com/baldaworks/runtime/v2/sessionstate"
	acpagent "github.com/metalagman/go-adk-acpagent/v3"
	"go.uber.org/fx"
	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/runner"
	adksession "google.golang.org/adk/v2/session"
)

//go:embed system_instruction.gotmpl
var baldaInstructionTmpl string

const (
	defaultRuntimeAppName = "norma-balda"

	workspaceBranchUnknown = "unknown"
	workspaceBranchNA      = "n/a"

	BaldaSessionIDStateKey         = "balda_session_id"
	BaldaSessionBranchStateKey     = "balda_session_branch"
	BaldaRepoBranchAtStartStateKey = "balda_repo_branch_at_start"

	baldaSessionIDPlaceholder         = "{" + BaldaSessionIDStateKey + "}"
	baldaSessionBranchPlaceholder     = "{" + BaldaSessionBranchStateKey + "}"
	baldaRepoBranchAtStartPlaceholder = "{" + BaldaRepoBranchAtStartStateKey + "}"

	baldaMemoryStateKey        = "balda_memory"
	baldaMemoryVersionStateKey = "balda_memory_version"
	baldaMemoryUpdatedAtKey    = "balda_memory_updated_at"
)

type Builder struct {
	ssh                      *sshBinding
	sshRuntime               SSHRuntime
	acpOptions               map[string][]acpagent.SessionConfigValue
	providerMCPSelections    map[string][]string
	factory                  runtimeFactory
	scopedFactory            ScopedRuntimeFactory
	dedicatedFactory         dedicatedRuntimeFactory
	normaCfg                 runtimeconfig.RuntimeConfig
	workingDir               string
	workspaceEnabled         bool
	workspaceBaseBranch      string
	baldaGlobalInstruction   string
	sessionSvc               adksession.Service
	memoryEnabled            bool
	memorySnapshotReader     MemorySnapshotReader
	instructionContributors  []SessionInstructionContributor
	instructionMaxTotalBytes int
	runnerFactory            *RunnerFactory
}

// runtimeFactory is the provider-factory boundary used by chat runtimes.
type runtimeFactory interface {
	Build(ctx context.Context, req agentfactory.BuildRequest) (agent.Agent, error)
}

// dedicatedRuntimeFactory is the narrow provider-factory port used only by
// the isolated session-memory runtime. The production composition root wires
// runtime/v2's concrete Factory; keeping the port local lets boundary tests
// observe the request without starting an external provider.
type dedicatedRuntimeFactory interface {
	Build(ctx context.Context, req agentfactory.BuildRequest) (agent.Agent, error)
}

type RuntimeSessionContext struct {
	ArchiveID      string
	BaldaSessionID string
	SessionBranch  string
}

type MemorySnapshot struct {
	Content   string
	Version   int64
	UpdatedAt string
}

type MemorySnapshotReader interface {
	Snapshot(ctx context.Context) (MemorySnapshot, error)
}

type baldaPromptData struct {
	SessionID         string
	ChannelType       string
	ConfigPath        string
	WorkspaceDir      string
	WorkspaceEnabled  bool
	SessionBranch     string
	WorkspaceMode     string
	BaseBranch        string
	RepoBranchAtStart string
	MemoryEnabled     bool
	GlobalInstruction string
	Instruction       string
	SkillSnapshot     string
	Skills            []SkillPromptMetadata
	OmittedSkills     int
}

func (b *Builder) buildBaldaInstruction(
	sessionID,
	channelType,
	agentName,
	sessionBranch,
	workspaceDir,
	repoBranchAtStart string,
) string {
	return b.buildBaldaInstructionWithSkills(
		sessionID,
		channelType,
		agentName,
		sessionBranch,
		workspaceDir,
		repoBranchAtStart,
		SkillMetadataProjection{},
	)
}

func (b *Builder) buildBaldaInstructionWithSkills(
	sessionID,
	channelType,
	agentName,
	sessionBranch,
	workspaceDir,
	repoBranchAtStart string,
	projection SkillMetadataProjection,
) string {
	normalizedAgentName := strings.TrimSpace(agentName)
	repoBranch := strings.TrimSpace(repoBranchAtStart)
	if !b.workspaceEnabled {
		repoBranch = workspaceBranchNA
	} else if repoBranch == "" {
		repoBranch = workspaceBranchUnknown
	}

	baseBranch := strings.TrimSpace(b.workspaceBaseBranch)
	if b.workspaceEnabled && baseBranch == "" {
		if repoBranch != "" && repoBranch != workspaceBranchUnknown {
			baseBranch = repoBranch
		} else {
			baseBranch = workspaceBranchUnknown
		}
	}
	if !b.workspaceEnabled && baseBranch == "" {
		baseBranch = workspaceBranchNA
	}

	workspaceMode := "direct"
	if b.workspaceEnabled {
		workspaceMode = "git-worktree"
	}

	data := baldaPromptData{
		SessionID:         sessionID,
		ChannelType:       strings.TrimSpace(channelType),
		ConfigPath:        paths.ConfigPath(b.workingDir),
		WorkspaceDir:      workspaceDir,
		WorkspaceEnabled:  b.workspaceEnabled,
		SessionBranch:     sessionBranch,
		WorkspaceMode:     workspaceMode,
		BaseBranch:        baseBranch,
		RepoBranchAtStart: repoBranch,
		MemoryEnabled:     b.memoryEnabled,
		SkillSnapshot:     string(projection.Snapshot),
		Skills:            append([]SkillPromptMetadata(nil), projection.Skills...),
		OmittedSkills:     projection.Omitted,
	}
	agentInstruction := ""
	if agentCfg, ok := b.normaCfg.Providers[normalizedAgentName]; ok {
		agentInstruction = agentCfg.SystemInstructions
	}
	data.GlobalInstruction = strings.TrimSpace(b.baldaGlobalInstruction)
	data.Instruction = strings.TrimSpace(agentInstruction)
	var buf bytes.Buffer
	tmpl := template.Must(template.New("balda").Parse(baldaInstructionTmpl))
	if err := tmpl.Execute(&buf, data); err != nil {
		return baldaInstructionTmpl
	}
	return buf.String()
}

type BuilderParams struct {
	fx.In

	SSHRuntime               SSHRuntime `optional:"true"`
	Factory                  *agentfactory.Factory
	ScopedFactory            ScopedRuntimeFactory `optional:"true"`
	NormaCfg                 runtimeconfig.RuntimeConfig
	WorkingDir               string
	WorkspaceEnabled         bool               `name:"balda_workspace_enabled"`
	WorkspaceBaseBranch      string             `name:"balda_workspace_base_branch"`
	BaldaGlobalInstruction   string             `name:"balda_global_instruction"`
	SessionService           adksession.Service `name:"balda_runtime_session_service"`
	MemoryEnabled            bool               `name:"balda_memory_enabled"`
	MemorySnapshotReader     MemorySnapshotReader
	InstructionContributors  []SessionInstructionContributor `group:"balda_session_instruction_contributors"`
	InstructionMaxTotalBytes int                             `name:"balda_session_instruction_max_total_bytes" optional:"true"`
	RunnerFactory            *RunnerFactory                  `optional:"true"`
}

// NewBuilder creates a Builder with the given factory and config.
func NewBuilder(params BuilderParams) *Builder {
	var factory runtimeFactory
	var dedicatedFactory dedicatedRuntimeFactory
	if params.Factory != nil {
		factory = params.Factory
		dedicatedFactory = params.Factory
	}
	return &Builder{
		sshRuntime:               params.SSHRuntime,
		factory:                  factory,
		scopedFactory:            params.ScopedFactory,
		dedicatedFactory:         dedicatedFactory,
		normaCfg:                 params.NormaCfg,
		workingDir:               strings.TrimSpace(params.WorkingDir),
		workspaceEnabled:         params.WorkspaceEnabled,
		workspaceBaseBranch:      strings.TrimSpace(params.WorkspaceBaseBranch),
		baldaGlobalInstruction:   strings.TrimSpace(params.BaldaGlobalInstruction),
		sessionSvc:               params.SessionService,
		memoryEnabled:            params.MemoryEnabled,
		memorySnapshotReader:     params.MemorySnapshotReader,
		instructionContributors:  append([]SessionInstructionContributor(nil), params.InstructionContributors...),
		instructionMaxTotalBytes: params.InstructionMaxTotalBytes,
		runnerFactory:            params.RunnerFactory,
	}
}

type BuiltRuntime struct {
	Agent          agent.Agent
	SessionControl agentproduct.SessionControl
	Runner         *runner.Runner
	SessionSvc     adksession.Service
	AppName        string
	// RuntimeSnapshotID identifies the catalog capabilities bound to this runtime.
	RuntimeSnapshotID string
	// ProviderBindingJSON identifies the exact provider graph bound to this runtime.
	ProviderBindingJSON string
	// RecipeModel is the bounded model selection used by this exact bound
	// construction. It is metadata-only and does not imply provider attachment.
	RecipeModel string
	// ConfirmedModel is populated only for a hosted replacement after the
	// control plane confirms the exact effective target. It is distinct from
	// the immutable pinned construction recipe.
	ConfirmedModel string
	// ProviderID is the exact bound root provider identity used for this build.
	ProviderID string
	// PublicRuntimeMetadata is the allowlisted receipt captured from the exact
	// provider graph and capability snapshot used for this build.
	PublicRuntimeMetadata sessioncmd.PublicRuntimeMetadata
	// RuntimeBaseToken is an opaque process-local token for the exact runtime
	// base registered for child-runtime lookup. Zero means unregistered.
	RuntimeBaseToken uint64
	// Close releases all resources owned by this adapted runtime product.
	// RuntimeManager composes it with resources acquired by outer layers.
	Close func() error

	productClose             func() error
	runnerScope              ToolHookScope
	newRunner                func(runner.Config, ToolHookScope) (*runner.Runner, error)
	scopedID                 string
	baseBuilder              *Builder
	baseProviderID           string
	baseWorkingDir           string
	baseMCPServerIDs         []string
	childReplacementPromoter func(*BuiltRuntime) error
	promoteReplacement       func(*BuiltRuntime) error
	completeReplacement      func(*BuiltRuntime) error
	replacementMu            sync.Mutex
	replacementPromoted      bool
	replacementCompleted     bool
	replacementClosed        bool
	replacementCloseOnce     sync.Once
	replacementCloseErr      error
	scopedOwner              *scopedRuntimeOwner
}

// PromoteReplacementBase transfers the exact published child-runtime base to
// this hosted replacement without changing its process-local base token.
func (b *BuiltRuntime) PromoteReplacementBase() error {
	if b == nil || b.promoteReplacement == nil {
		return nil
	}
	return b.promoteReplacement(b)
}

// CompleteReplacementBase releases the child-lookup barrier only after the
// matching RuntimeSlot and terminal model journal are both authoritative.
func (b *BuiltRuntime) CompleteReplacementBase() error {
	if b == nil || b.completeReplacement == nil {
		return nil
	}
	return b.completeReplacement(b)
}

func (b *BuiltRuntime) closeReplacement() error {
	if b == nil {
		return nil
	}
	b.replacementMu.Lock()
	if b.replacementPromoted && !b.replacementCompleted {
		b.replacementMu.Unlock()
		return ErrProviderUnavailable
	}
	b.replacementClosed = true
	b.replacementMu.Unlock()
	b.replacementCloseOnce.Do(func() {
		if b.productClose != nil {
			b.replacementCloseErr = b.productClose()
		}
		if b.scopedOwner != nil {
			b.replacementCloseErr = errors.Join(b.replacementCloseErr, b.scopedOwner.closeOuter(b))
		}
	})
	return b.replacementCloseErr
}

// RuntimeSessionService returns the process-local ADK session store without
// constructing or contacting a provider runtime.
func (b *Builder) RuntimeSessionService() adksession.Service {
	if b == nil {
		return nil
	}
	return b.sessionSvc
}

// CreateFreshLocalSession creates only the durable local ADK lifetime. It does
// not construct, configure, or contact a provider runtime.
func (b *Builder) CreateFreshLocalSession(
	ctx context.Context,
	agentName string,
	userID string,
	sessionID string,
	workspaceDir string,
	sessionCtx RuntimeSessionContext,
) (adksession.Session, error) {
	if b == nil || b.sessionSvc == nil {
		return nil, fmt.Errorf("session service is required")
	}
	if strings.TrimSpace(agentName) == "" {
		return nil, fmt.Errorf("agent name is required")
	}
	if strings.TrimSpace(userID) == "" {
		return nil, fmt.Errorf("user id is required")
	}
	if strings.TrimSpace(sessionID) == "" {
		return nil, fmt.Errorf("session id is required")
	}
	state, err := b.buildLocalSessionState(ctx, workspaceDir, sessionCtx)
	if err != nil {
		return nil, err
	}
	response, err := b.sessionSvc.Create(ctx, &adksession.CreateRequest{
		AppName: defaultRuntimeAppName, UserID: strings.TrimSpace(userID),
		SessionID: strings.TrimSpace(sessionID), State: state,
	})
	if err != nil {
		return nil, fmt.Errorf("creating local session: %w", err)
	}
	if response == nil || response.Session == nil {
		return nil, fmt.Errorf("creating local session: empty response")
	}
	return response.Session, nil
}

type AgentMetadata struct {
	Type            string
	Model           string
	ReasoningEffort string
	MCPServers      []string
}

func (b *Builder) BuildRuntimeWithMCPServerIDs(
	ctx context.Context,
	agentName, workspaceDir string,
	bundledMCPServerIDs []string,
	extraMCPServerIDs []string,
) (*BuiltRuntime, error) {
	return b.buildRuntimeWithCapabilities(ctx, agentName, workspaceDir, bundledMCPServerIDs, extraMCPServerIDs, SkillMetadataProjection{}, SessionInstructionContext{}, nil)
}

// BuildRuntimeWithCapabilities builds a runtime from one immutable session capability binding.
func (b *Builder) BuildRuntimeWithCapabilities(
	ctx context.Context,
	agentName, workspaceDir string,
	bundledMCPServerIDs []string,
	extraMCPServerIDs []string,
	skills SkillMetadataProjection,
	instructionContext SessionInstructionContext,
) (*BuiltRuntime, error) {
	return b.buildRuntimeWithCapabilities(ctx, agentName, workspaceDir, bundledMCPServerIDs, extraMCPServerIDs, skills, instructionContext, nil)
}

// BuildRuntimeWithCapabilitiesAndModelOverride constructs a runtime from the
// same pinned binding while optionally replacing only recipe model selection.
func (b *Builder) BuildRuntimeWithCapabilitiesAndModelOverride(
	ctx context.Context,
	agentName, workspaceDir string,
	bundledMCPServerIDs []string,
	extraMCPServerIDs []string,
	skills SkillMetadataProjection,
	instructionContext SessionInstructionContext,
	modelOverride *string,
) (*BuiltRuntime, error) {
	return b.buildRuntimeWithCapabilities(
		ctx, agentName, workspaceDir, bundledMCPServerIDs, extraMCPServerIDs, skills, instructionContext, modelOverride,
	)
}

func (b *Builder) buildRuntimeWithCapabilities(
	ctx context.Context,
	agentName, workspaceDir string,
	bundledMCPServerIDs []string,
	extraMCPServerIDs []string,
	skills SkillMetadataProjection,
	instructionContext SessionInstructionContext,
	modelOverride *string,
) (*BuiltRuntime, error) {
	if b.ssh != nil {
		if len(bundledMCPServerIDs) > 0 || len(extraMCPServerIDs) > 0 {
			return nil, ErrSSHLocalPolicy
		}
		return b.buildSSHRuntime(agentName, modelOverride)
	}

	instructionContext.ProviderID = strings.TrimSpace(agentName)
	instructionContext.WorkspaceDir = strings.TrimSpace(workspaceDir)
	instructionContext.Skills = skills
	if instructionContext.SnapshotID == "" {
		instructionContext.SnapshotID = skills.Snapshot
	}
	instruction, err := b.buildRootRuntimeInstruction(ctx, agentName, workspaceDir, skills, instructionContext)
	if err != nil {
		return nil, err
	}
	req := agentfactory.BuildRequest{
		AgentID:          agentName,
		Name:             agentName,
		Description:      b.buildAgentDescription(agentName),
		WorkingDirectory: workspaceDir,
		Instruction:      instruction,
		MCPServerIDs:     b.buildAgentMCPServerIDs(agentName, bundledMCPServerIDs, extraMCPServerIDs),
		ModelOverride:    modelOverride,
	}
	constructionModel := b.GetAgentMetadata(agentName).Model
	if modelOverride != nil {
		constructionModel = strings.TrimSpace(*modelOverride)
	}

	product, err := b.buildRuntimeProduct(ctx, req, instructionContext.SessionID)
	if err != nil {
		return nil, fmt.Errorf("creating agent %q: %w", agentName, err)
	}

	return b.runtimeFromProduct(product, constructionModel, ToolHookScope{
		Enabled: true, Provider: strings.TrimSpace(agentName), CWD: strings.TrimSpace(workspaceDir),
	})
}

func (b *Builder) runtimeFromProduct(product *RuntimeProduct, constructionModel string, scope ToolHookScope) (*BuiltRuntime, error) {
	const appName = defaultRuntimeAppName
	sessionSvc := b.sessionSvc
	if sessionSvc == nil {
		sessionSvc = adksession.InMemoryService()
	}

	r, err := b.newRunner(runner.Config{
		AppName:        appName,
		Agent:          product.Agent,
		SessionService: sessionSvc,
	}, scope)
	if err != nil {
		return nil, errors.Join(fmt.Errorf("creating runner: %w", err), closeRuntimeProduct(product))
	}

	runtime := &BuiltRuntime{
		Agent:          product.Agent,
		SessionControl: product.Control,
		Runner:         r,
		SessionSvc:     sessionSvc,
		AppName:        appName,
		RecipeModel:    constructionModel,
		productClose:   product.Close,
		runnerScope:    scope,
		newRunner:      b.newRunner,
	}
	runtime.Close = runtime.closeProduct
	return runtime, nil
}

func (b *Builder) buildRuntimeProduct(ctx context.Context, req agentfactory.BuildRequest, sessionID string) (*RuntimeProduct, error) {
	req.ACPOptions = b.acpOptions
	if sessionID != "" {
		if factory, ok := b.scopedFactory.(SessionProductRuntimeFactory); ok {
			return factory.BuildSessionProduct(ctx, req, b.providerMCPSelections, sessionID)
		}
		if factory, ok := b.scopedFactory.(SessionRuntimeFactory); ok {
			ag, err := factory.BuildSession(ctx, req, b.providerMCPSelections, sessionID)
			if err != nil {
				return nil, err
			}
			product, err := agentproduct.New(ag, nil)
			if err != nil {
				return nil, err
			}
			return adaptProduct(product)
		}
	}
	if factory, ok := b.scopedFactory.(ScopedProductRuntimeFactory); ok {
		return factory.BuildScopedProduct(ctx, req, b.providerMCPSelections)
	}
	if factory, ok := b.factory.(runtimeProductFactory); ok {
		product, err := factory.BuildProduct(ctx, req)
		if err != nil {
			return nil, err
		}
		return adaptProduct(product)
	}
	ag, err := b.factory.Build(ctx, req)
	if err != nil {
		return nil, err
	}
	product, err := agentproduct.New(ag, nil)
	if err != nil {
		return nil, err
	}
	return adaptProduct(product)
}

func (r *BuiltRuntime) closeProduct() error {
	if r == nil || r.productClose == nil {
		return nil
	}
	return r.productClose()
}

func (b *Builder) newRunner(cfg runner.Config, scope ToolHookScope) (*runner.Runner, error) {
	if b != nil && b.runnerFactory != nil {
		return b.runnerFactory.New(cfg, scope)
	}
	return runner.New(cfg)
}

// BuildDedicatedRuntime creates an isolated provider runtime for internal
// structured jobs such as session-memory derivation. The runtime has its own
// in-memory session service and deliberately receives no MCP servers; callers
// must not use it as a user-facing chat runtime.
func (b *Builder) BuildDedicatedRuntime(
	ctx context.Context,
	agentName string,
	workspaceDir string,
	instruction string,
) (*BuiltRuntime, error) {
	if b == nil || (b.factory == nil && b.dedicatedFactory == nil) {
		return nil, fmt.Errorf("agent builder is required")
	}
	req, err := dedicatedRuntimeBuildRequest(agentName, workspaceDir, instruction)
	if err != nil {
		return nil, err
	}
	dedicatedFactory := b.dedicatedFactory
	if dedicatedFactory == nil {
		dedicatedFactory = b.factory
	}
	ag, err := dedicatedFactory.Build(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("creating dedicated agent %q: %w", agentName, err)
	}
	sessionSvc := adksession.InMemoryService()
	r, err := runner.New(runner.Config{
		AppName:        defaultRuntimeAppName + "-session-memory",
		Agent:          ag,
		SessionService: sessionSvc,
	})
	if err != nil {
		if closer, ok := ag.(io.Closer); ok {
			_ = closer.Close()
		}
		return nil, fmt.Errorf("creating dedicated runtime runner: %w", err)
	}
	return &BuiltRuntime{
		Agent:      ag,
		Runner:     r,
		SessionSvc: sessionSvc,
		AppName:    defaultRuntimeAppName + "-session-memory",
	}, nil
}

// CreateRuntimeSession retains the get-or-create behavior used by private
// child runtimes whose lifecycle does not restore persistent chat sessions.
func (b *Builder) CreateRuntimeSession(
	ctx context.Context,
	runtime *BuiltRuntime,
	agentName string,
	userID string,
	sessionID string,
	workspaceDir string,
	sessionCtx RuntimeSessionContext,
) (adksession.Session, error) {
	req, err := b.runtimeSessionRequest(runtime, agentName, userID, sessionID, workspaceDir)
	if err != nil {
		return nil, err
	}
	state, err := b.buildSessionState(ctx, agentName, workspaceDir, sessionCtx)
	if err != nil {
		return nil, err
	}
	req.State = state
	getResp, getErr := runtime.SessionSvc.Get(ctx, &adksession.GetRequest{
		AppName: req.AppName, UserID: req.UserID, SessionID: req.SessionID,
	})
	if getErr == nil {
		if updater, ok := runtime.SessionSvc.(interface {
			UpdateSessionState(
				ctx context.Context,
				appName, userID, sessionID string,
				state map[string]any,
			) (adksession.Session, error)
		}); ok {
			return updater.UpdateSessionState(ctx, req.AppName, req.UserID, req.SessionID, state)
		}
		return getResp.Session, nil
	}
	resp, err := runtime.SessionSvc.Create(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("creating session: %w", err)
	}
	return resp.Session, nil
}

// OpenExistingRuntimeSession opens an existing ADK session without creating one.
func (b *Builder) OpenExistingRuntimeSession(
	ctx context.Context,
	runtime *BuiltRuntime,
	agentName string,
	userID string,
	sessionID string,
	workspaceDir string,
	sessionCtx RuntimeSessionContext,
) (adksession.Session, error) {
	req, err := b.runtimeSessionRequest(runtime, agentName, userID, sessionID, workspaceDir)
	if err != nil {
		return nil, err
	}
	resp, err := runtime.SessionSvc.Get(ctx, &adksession.GetRequest{
		AppName:   req.AppName,
		UserID:    req.UserID,
		SessionID: req.SessionID,
	})
	if err != nil {
		return nil, fmt.Errorf("opening existing session: %w", err)
	}
	if resp == nil || resp.Session == nil {
		return nil, fmt.Errorf("opening existing session: empty response")
	}
	expectedCWD, err := resolveSessionWorkspaceDir(workspaceDir)
	if err != nil {
		return nil, err
	}
	expected := map[string]string{
		sessionstate.CWDKey:        expectedCWD,
		BaldaSessionIDStateKey:     strings.TrimSpace(sessionCtx.BaldaSessionID),
		BaldaSessionBranchStateKey: b.normalizedSessionBranch(sessionCtx.SessionBranch),
	}
	if sessionCtx.ArchiveID != "" {
		expected[chatarchivecmd.EpochStateKey] = sessionCtx.ArchiveID
	}
	for key, want := range expected {
		got, err := sessionStateString(resp.Session, key)
		if err != nil {
			return nil, fmt.Errorf("opening existing session: %w", err)
		}
		if got != want {
			return nil, fmt.Errorf("opening existing session: state %q = %q, want %q", key, got, want)
		}
	}
	if _, err := sessionStateString(resp.Session, BaldaRepoBranchAtStartStateKey); err != nil {
		return nil, fmt.Errorf("opening existing session: %w", err)
	}
	return resp.Session, nil
}

func sessionStateString(sess adksession.Session, key string) (string, error) {
	value, err := sess.State().Get(key)
	if err != nil {
		return "", fmt.Errorf("required state %q: %w", key, err)
	}
	stringValue, ok := value.(string)
	if !ok {
		return "", fmt.Errorf("required state %q has type %T, want string", key, value)
	}
	return stringValue, nil
}

// CreateFreshRuntimeSession creates a new ADK session without opening an existing one.
func (b *Builder) CreateFreshRuntimeSession(
	ctx context.Context,
	runtime *BuiltRuntime,
	agentName string,
	userID string,
	sessionID string,
	workspaceDir string,
	sessionCtx RuntimeSessionContext,
) (adksession.Session, error) {
	req, err := b.runtimeSessionRequest(runtime, agentName, userID, sessionID, workspaceDir)
	if err != nil {
		return nil, err
	}
	state, err := b.buildSessionState(ctx, agentName, workspaceDir, sessionCtx)
	if err != nil {
		return nil, err
	}
	if len(state) > 0 {
		req.State = state
	}
	sess, err := runtime.SessionSvc.Create(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("creating session: %w", err)
	}
	if sess == nil || sess.Session == nil {
		return nil, fmt.Errorf("creating session: empty response")
	}
	return sess.Session, nil
}

func (b *Builder) runtimeSessionRequest(
	runtime *BuiltRuntime,
	agentName string,
	userID string,
	sessionID string,
	workspaceDir string,
) (*adksession.CreateRequest, error) {
	if runtime == nil {
		return nil, fmt.Errorf("runtime is required")
	}
	if strings.TrimSpace(userID) == "" {
		return nil, fmt.Errorf("user id is required")
	}
	if strings.TrimSpace(sessionID) == "" {
		return nil, fmt.Errorf("session id is required")
	}
	if strings.TrimSpace(agentName) == "" {
		return nil, fmt.Errorf("agent name is required")
	}
	if runtime.SessionSvc == nil {
		return nil, fmt.Errorf("session service is required")
	}
	if strings.TrimSpace(workspaceDir) == "" {
		return nil, fmt.Errorf("workspace dir is required")
	}

	appName := strings.TrimSpace(runtime.AppName)
	if appName == "" {
		appName = defaultRuntimeAppName
	}
	return &adksession.CreateRequest{
		AppName:   appName,
		UserID:    strings.TrimSpace(userID),
		SessionID: strings.TrimSpace(sessionID),
	}, nil
}

func (b *Builder) currentRepoBranch(ctx context.Context) string {
	if !b.workspaceEnabled {
		return workspaceBranchNA
	}
	if strings.TrimSpace(b.workingDir) == "" {
		return workspaceBranchUnknown
	}
	branch, err := git.CurrentBranch(ctx, b.workingDir)
	if err != nil {
		return workspaceBranchUnknown
	}
	trimmed := strings.TrimSpace(branch)
	if trimmed == "" {
		return workspaceBranchUnknown
	}
	return trimmed
}

// buildAgentDescription returns a human-readable description of the agent.
func (b *Builder) buildAgentDescription(agentName string) string {
	agentCfg, ok := b.normaCfg.Providers[agentName]
	if !ok {
		return agentName
	}
	return agentCfg.Description(agentName)
}

// GetAgentMetadata returns provider type/model and provider-scoped MCP server IDs.
func (b *Builder) GetAgentMetadata(agentName string) AgentMetadata {
	if b.ssh != nil && b.ssh.transport.ProviderID == agentName {
		return AgentMetadata{Type: b.ssh.transport.DriverType}
	}
	agentCfg, ok := b.normaCfg.Providers[agentName]
	if !ok {
		return AgentMetadata{}
	}
	resolved, err := agentconfig.NormalizeConfig(agentCfg, "")
	if err != nil {
		return AgentMetadata{
			Type:       strings.TrimSpace(agentCfg.Type),
			MCPServers: mergeMCPServerIDsWithBase([]string{"balda"}, agentCfg.MCPServers, nil),
		}
	}

	return AgentMetadata{
		Type:            resolved.ConfiguredType,
		Model:           resolved.Model,
		ReasoningEffort: resolved.ReasoningEffort,
		MCPServers:      mergeMCPServerIDsWithBase([]string{"balda"}, resolved.MCPServers, nil),
	}
}

func dedicatedRuntimeBuildRequest(agentName, workspaceDir, instruction string) (agentfactory.BuildRequest, error) {
	providerID := strings.TrimSpace(agentName)
	if providerID == "" {
		return agentfactory.BuildRequest{}, fmt.Errorf("dedicated runtime agent is required")
	}
	workingDir := strings.TrimSpace(workspaceDir)
	if workingDir == "" {
		return agentfactory.BuildRequest{}, fmt.Errorf("dedicated runtime workspace is required")
	}
	return agentfactory.BuildRequest{
		AgentID:          providerID,
		Name:             providerID + "-session-memory",
		Description:      "Dedicated session-memory structured derivation runtime",
		WorkingDirectory: workingDir,
		Instruction:      strings.TrimSpace(instruction),
		MCPServerIDs:     []string{},
	}, nil
}

func (b *Builder) buildAgentMCPServerIDs(agentName string, bundled, extra []string) []string {
	base := []string{"balda"}
	if bundled != nil {
		base = append([]string(nil), bundled...)
	}
	agentCfg, ok := b.normaCfg.Providers[agentName]
	if !ok {
		return mergeMCPServerIDsWithBase(base, nil, extra)
	}
	return mergeMCPServerIDsWithBase(base, agentCfg.MCPServers, extra)
}

func mergeMCPServerIDsWithBase(base, explicit, extra []string) []string {
	out := make([]string, 0, len(base)+len(explicit)+len(extra))
	seen := make(map[string]struct{}, len(base)+len(explicit)+len(extra))

	appendUnique := func(id string) {
		trimmed := strings.TrimSpace(id)
		if trimmed == "" {
			return
		}
		if _, ok := seen[trimmed]; ok {
			return
		}
		seen[trimmed] = struct{}{}
		out = append(out, trimmed)
	}

	for _, id := range base {
		appendUnique(id)
	}
	for _, id := range explicit {
		appendUnique(id)
	}
	for _, id := range extra {
		appendUnique(id)
	}

	return out
}

func (b *Builder) buildSessionState(ctx context.Context, agentName, workspaceDir string, sessionCtx RuntimeSessionContext) (map[string]any, error) {
	if strings.TrimSpace(agentName) == "" {
		return nil, fmt.Errorf("agent name is required")
	}
	return b.buildLocalSessionState(ctx, workspaceDir, sessionCtx)
}

func (b *Builder) buildLocalSessionState(ctx context.Context, workspaceDir string, sessionCtx RuntimeSessionContext) (map[string]any, error) {
	state, err := b.canonicalSessionState(ctx, workspaceDir, sessionCtx)
	if err != nil {
		return nil, err
	}
	return b.addMemorySnapshot(ctx, state)
}

func (b *Builder) canonicalSessionState(
	ctx context.Context,
	workspaceDir string,
	sessionCtx RuntimeSessionContext,
) (map[string]any, error) {
	absCWD, err := resolveSessionWorkspaceDir(workspaceDir)
	if err != nil {
		return nil, err
	}
	baldaSessionID := strings.TrimSpace(sessionCtx.BaldaSessionID)
	if baldaSessionID == "" {
		return nil, fmt.Errorf("balda session id is required")
	}
	sessionBranch := b.normalizedSessionBranch(sessionCtx.SessionBranch)
	repoBranchAtStart := b.currentRepoBranch(ctx)
	state := make(map[string]any, 5)
	state[sessionstate.CWDKey] = absCWD
	if sessionCtx.ArchiveID != "" {
		state[chatarchivecmd.EpochStateKey] = sessionCtx.ArchiveID
	}
	state[BaldaSessionIDStateKey] = baldaSessionID
	state[BaldaSessionBranchStateKey] = sessionBranch
	state[BaldaRepoBranchAtStartStateKey] = repoBranchAtStart
	return state, nil
}

func (b *Builder) normalizedSessionBranch(branch string) string {
	trimmed := strings.TrimSpace(branch)
	if trimmed != "" {
		return trimmed
	}
	if b.workspaceEnabled {
		return workspaceBranchUnknown
	}
	return workspaceBranchNA
}

func (b *Builder) buildRootRuntimeInstruction(ctx context.Context, agentName, workspaceDir string, projection SkillMetadataProjection, input SessionInstructionContext) (string, error) {
	base := b.buildBaldaInstructionWithSkills(
		baldaSessionIDPlaceholder,
		input.ChannelType,
		agentName,
		baldaSessionBranchPlaceholder,
		"{"+sessionstate.CWDKey+"}",
		baldaRepoBranchAtStartPlaceholder,
		projection,
	)
	return assembleSessionInstruction(ctx, base, input, b.instructionContributors, b.instructionMaxTotalBytes)
}

func resolveSessionWorkspaceDir(workspaceDir string) (string, error) {
	cwd := strings.TrimSpace(workspaceDir)
	if cwd == "" {
		return "", fmt.Errorf("session cwd is empty")
	}
	absCWD, err := filepath.Abs(cwd)
	if err != nil {
		return "", fmt.Errorf("resolve session cwd %q: %w", cwd, err)
	}
	info, err := os.Stat(absCWD)
	if err != nil {
		return "", fmt.Errorf("stat session cwd %q: %w", absCWD, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("session cwd %q is not a directory", absCWD)
	}
	return absCWD, nil
}

func (b *Builder) addMemorySnapshot(ctx context.Context, state map[string]any) (map[string]any, error) {
	if state == nil {
		state = make(map[string]any)
	}
	state[baldaMemoryStateKey] = ""
	state[baldaMemoryVersionStateKey] = ""
	state[baldaMemoryUpdatedAtKey] = ""
	if b.memorySnapshotReader == nil {
		return state, nil
	}
	snapshot, err := b.memorySnapshotReader.Snapshot(ctx)
	if err != nil {
		return nil, fmt.Errorf("read balda memory: %w", err)
	}
	state[baldaMemoryStateKey] = strings.TrimSpace(snapshot.Content)
	state[baldaMemoryVersionStateKey] = formatMemoryVersionState(snapshot.Version)
	state[baldaMemoryUpdatedAtKey] = strings.TrimSpace(snapshot.UpdatedAt)
	return state, nil
}

func formatMemoryVersionState(version int64) string {
	if version <= 0 {
		return ""
	}
	return strconv.FormatInt(version, 10)
}
