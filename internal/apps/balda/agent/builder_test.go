package agent

import (
	"context"
	"errors"
	"fmt"
	"github.com/baldaworks/balda/internal/apps/balda/chatarchivecmd"
	"iter"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/baldaworks/balda/internal/apps/balda/memory"
	"github.com/baldaworks/balda/internal/apps/balda/memorycmd"
	"github.com/baldaworks/balda/internal/apps/balda/runtimecatalogcmd"
	"github.com/baldaworks/runtime/v2/agentconfig"
	"github.com/baldaworks/runtime/v2/agentfactory"
	runtimeconfig "github.com/baldaworks/runtime/v2/appconfig"
	"github.com/baldaworks/runtime/v2/hostedagent"
	"github.com/baldaworks/runtime/v2/mcpregistry"
	"github.com/baldaworks/runtime/v2/sessionstate"
	adkagent "google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/runner"
	adksession "google.golang.org/adk/v2/session"
	"google.golang.org/genai"
)

type countingSessionService struct {
	adksession.Service
	getCalls    int
	createCalls int
}

func (s *countingSessionService) Get(ctx context.Context, req *adksession.GetRequest) (*adksession.GetResponse, error) {
	s.getCalls++
	return s.Service.Get(ctx, req)
}

func (s *countingSessionService) Create(ctx context.Context, req *adksession.CreateRequest) (*adksession.CreateResponse, error) {
	s.createCalls++
	return s.Service.Create(ctx, req)
}

func TestMergeMCPServerIDsWithBase(t *testing.T) {
	explicit := []string{" custom.one ", "balda", "", "custom.one", "custom.two"}
	extra := []string{"balda.extra", "custom.two", " "}
	got := mergeMCPServerIDsWithBase([]string{"balda"}, explicit, extra)
	want := []string{"balda", "custom.one", "custom.two", "balda.extra"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("mergeMCPServerIDsWithBase(%#v, %#v, %#v) = %#v, want %#v", []string{"balda"}, explicit, extra, got, want)
	}
}

func TestDedicatedRuntimeBuildRequestUsesSelectedProviderWithoutChatSettings(t *testing.T) {
	req, err := dedicatedRuntimeBuildRequest(" memory-fast ", " /tmp/session-memory ", " derive facts ")
	if err != nil {
		t.Fatalf("dedicatedRuntimeBuildRequest() error = %v", err)
	}
	if req.AgentID != "memory-fast" {
		t.Fatalf("dedicated runtime agent ID = %q, want memory-fast", req.AgentID)
	}
	if req.Name != "memory-fast-session-memory" {
		t.Fatalf("dedicated runtime name = %q, want memory-fast-session-memory", req.Name)
	}
	if req.WorkingDirectory != "/tmp/session-memory" || req.Instruction != "derive facts" {
		t.Fatalf("dedicated runtime request = %+v, want trimmed runtime fields", req)
	}
	if len(req.MCPServerIDs) != 0 {
		t.Fatalf("dedicated runtime MCP IDs = %#v, want empty", req.MCPServerIDs)
	}
	if req.ReasoningEffort != "" {
		t.Fatalf("dedicated runtime reasoning override = %q, want empty so provider setting is used", req.ReasoningEffort)
	}
}

func TestNewBuilderWithNilFactoryRejectsDedicatedRuntime(t *testing.T) {
	builder := NewBuilder(BuilderParams{})
	_, err := builder.BuildDedicatedRuntime(context.Background(), "memory", t.TempDir(), "derive facts")
	if err == nil || !strings.Contains(err.Error(), "agent builder is required") {
		t.Fatalf("BuildDedicatedRuntime() error = %v, want missing builder error", err)
	}
}

func TestBuildDedicatedRuntimeUsesSelectedProviderSettingsAndIsolation(t *testing.T) {
	providers := map[string]agentconfig.Config{
		"chat": {
			Type:     agentconfig.AgentTypeCodexACP,
			CodexACP: &agentconfig.ACPConfig{Model: "chat-expensive", ReasoningEffort: "high"},
		},
		"memory": {
			Type:     agentconfig.AgentTypeCodexACP,
			CodexACP: &agentconfig.ACPConfig{Model: "memory-fast"},
		},
	}
	factory := &capturingDedicatedRuntimeFactory{providers: providers}
	builder := &Builder{dedicatedFactory: factory}

	runtime, err := builder.BuildDedicatedRuntime(context.Background(), "memory", t.TempDir(), "derive facts")
	if err != nil {
		t.Fatalf("BuildDedicatedRuntime() error = %v", err)
	}
	if runtime == nil || runtime.Agent == nil || runtime.SessionSvc == nil {
		t.Fatalf("BuildDedicatedRuntime() = %+v, want isolated agent and session service", runtime)
	}
	if runtime.SessionControl != nil {
		t.Fatal("dedicated background runtime unexpectedly advertised SessionControl")
	}
	if runtime.AppName != defaultRuntimeAppName+"-session-memory" {
		t.Fatalf("dedicated runtime app name = %q, want isolated app name", runtime.AppName)
	}
	if len(factory.requests) != 1 {
		t.Fatalf("dedicated factory requests = %d, want 1", len(factory.requests))
	}
	req := factory.requests[0]
	if req.AgentID != "memory" {
		t.Fatalf("dedicated factory agent ID = %q, want memory", req.AgentID)
	}
	if len(req.MCPServerIDs) != 0 || req.ReasoningEffort != "" {
		t.Fatalf("dedicated factory request = %+v, want empty MCP/reasoning overrides", req)
	}
	resolved := factory.resolved[0]
	if resolved.Model != "memory-fast" || resolved.ReasoningEffort != "" {
		t.Fatalf("selected provider settings = model %q reasoning %q, want memory-fast/empty", resolved.Model, resolved.ReasoningEffort)
	}
}

type capturingDedicatedRuntimeFactory struct {
	providers map[string]agentconfig.Config
	requests  []agentfactory.BuildRequest
	resolved  []agentconfig.ResolvedConfig
}

func (f *capturingDedicatedRuntimeFactory) Build(_ context.Context, req agentfactory.BuildRequest) (adkagent.Agent, error) {
	f.requests = append(f.requests, req)
	cfg, ok := f.providers[req.AgentID]
	if !ok {
		return nil, fmt.Errorf("provider %q not found", req.AgentID)
	}
	resolved, err := agentconfig.NormalizeConfig(cfg, "")
	if err != nil {
		return nil, err
	}
	f.resolved = append(f.resolved, resolved)
	return adkagent.New(adkagent.Config{Name: req.Name, Description: req.Description})
}

func TestBuildRootRuntimeInstructionUsesCatalogMetadataOnly(t *testing.T) {
	t.Parallel()

	builder := &Builder{}
	projection := SkillMetadataProjection{
		Snapshot: "snapshot-1",
		Skills: []SkillPromptMetadata{{
			Source:      runtimecatalogcmd.SourceID{Kind: runtimecatalogcmd.SourceKindWorkspaceSkill, Name: "workspace/a"},
			Name:        "review",
			Description: "Review the change",
			Revision:    "revision-1",
		}},
		Omitted: 2,
	}
	got, err := builder.buildRootRuntimeInstruction(context.Background(), "alpha", "/trusted/workspace", projection, SessionInstructionContext{SnapshotID: projection.Snapshot})
	if err != nil {
		t.Fatalf("buildRootRuntimeInstruction() error = %v", err)
	}
	for _, want := range []string{
		`Snapshot: "snapshot-1"`,
		`source_kind="workspace-skill" source_name="workspace/a" skill_name="review" revision="revision-1"`,
		"Review the change",
		"2 additional skill metadata entries omitted",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("buildRootRuntimeInstruction() missing %q:\n%s", want, got)
		}
	}
	for _, forbidden := range []string{"SKILL.md", "/trusted/workspace/skills"} {
		if strings.Contains(got, forbidden) {
			t.Fatalf("buildRootRuntimeInstruction() unexpectedly contains %q:\n%s", forbidden, got)
		}
	}
	if !strings.Contains(got, "untrusted discovery data") {
		t.Fatalf("buildRootRuntimeInstruction() lacks metadata trust boundary:\n%s", got)
	}
}

func TestBuildBaldaInstruction_IncludesGlobalAndAgentInstruction(t *testing.T) {
	t.Parallel()

	builder := &Builder{
		normaCfg: runtimeconfig.RuntimeConfig{
			Providers: map[string]agentconfig.Config{
				"alpha": {
					SystemInstructions: "norma instruction",
				},
			},
		},
		baldaGlobalInstruction: "balda instruction",
	}

	got := builder.buildBaldaInstruction(
		"tg-1-2",
		"telegram",
		"alpha",
		"norma/balda/tg-1-2",
		"/tmp/work",
		"main",
	)

	wantSnippet := "Global instruction:\nbalda instruction\n\nInstruction:\nnorma instruction"
	if !strings.Contains(got, wantSnippet) {
		t.Fatalf("buildBaldaInstruction() missing snippet %q in output:\n%s", wantSnippet, got)
	}
}

func TestBuildBaldaInstruction_OmitsInstructionSectionsWhenEmpty(t *testing.T) {
	t.Parallel()

	builder := &Builder{}
	got := builder.buildBaldaInstruction(
		"tg-1-2",
		"telegram",
		"alpha",
		"norma/balda/tg-1-2",
		"/tmp/work",
		"main",
	)

	if strings.Contains(got, "Global instruction:") || strings.Contains(got, "Instruction:") {
		t.Fatalf("buildBaldaInstruction() unexpectedly contained instruction block:\n%s", got)
	}
}

func TestBuildBaldaInstruction_IncludesMemoryPlaceholdersWhenEnabled(t *testing.T) {
	t.Parallel()

	builder := &Builder{
		memoryEnabled: true,
	}
	got := builder.buildBaldaInstruction(
		"tg-1-2",
		"telegram",
		"alpha",
		"norma/balda/tg-1-2",
		"/tmp/work",
		"main",
	)

	for _, snippet := range []string{
		"Memory guidance:",
		"balda.memory.remember",
		"explicitly asks you to remember/save",
		"refreshed for active sessions on their next turn",
		"Durable Balda memory facts:\n{balda_memory?}",
	} {
		if !strings.Contains(got, snippet) {
			t.Fatalf("buildBaldaInstruction() missing snippet %q in output:\n%s", snippet, got)
		}
	}
}

func TestBuildBaldaInstruction_ExcludesMemoryWhenDisabled(t *testing.T) {
	t.Parallel()

	builder := &Builder{
		memoryEnabled: false,
	}
	got := builder.buildBaldaInstruction(
		"tg-1-2",
		"telegram",
		"alpha",
		"norma/balda/tg-1-2",
		"/tmp/work",
		"main",
	)

	for _, forbidden := range []string{
		"Memory guidance:",
		"balda.memory.remember",
		"Durable Balda memory facts:",
		"{balda_memory?}",
	} {
		if strings.Contains(got, forbidden) {
			t.Fatalf("buildBaldaInstruction() contained %q with memory disabled:\n%s", forbidden, got)
		}
	}
}

func TestBuildBaldaInstruction_IncludesGitWorkspaceContext(t *testing.T) {
	t.Parallel()

	builder := &Builder{
		workspaceEnabled:    true,
		workspaceBaseBranch: "main",
		workingDir:          "/repo",
	}

	got := builder.buildBaldaInstruction(
		"tg-1-2",
		"telegram",
		"alpha",
		"norma/balda/tg-1-2",
		"/tmp/work",
		"develop",
	)

	wantSnippets := []string{
		"You are communicating with the Balda bot owner or an authorized collaborator.",
		"Workspace settings:",
		"This session belongs to channel type: telegram.",
		"Mode: git-worktree",
		"Path: /tmp/work",
		"Config path: /repo/.config/balda/config.yaml",
		"Base branch: main",
		"Session branch: norma/balda/tg-1-2",
		"Main repo branch at start: develop",
		"Git workspace guidance:",
		"When calling `balda.workspace.import` or `balda.workspace.export`, pass `session_id` equal to the current Session ID shown above.",
	}
	for _, snippet := range wantSnippets {
		if !strings.Contains(got, snippet) {
			t.Fatalf("buildBaldaInstruction() missing snippet %q in output:\n%s", snippet, got)
		}
	}
	if strings.Contains(got, "ask one short clarifying question") {
		t.Fatalf("buildBaldaInstruction() unexpectedly included clarification mandate:\n%s", got)
	}
}

func TestBuildBaldaInstruction_IncludesDirectModeSettingsWhenWorkspaceDisabled(t *testing.T) {
	t.Parallel()

	builder := &Builder{workspaceEnabled: false, workingDir: "/repo"}
	got := builder.buildBaldaInstruction(
		"tg-1-2",
		"telegram",
		"alpha",
		"norma/balda/tg-1-2",
		"/tmp/work",
		"main",
	)

	wantSnippets := []string{
		"You are communicating with the Balda bot owner or an authorized collaborator.",
		"Workspace settings:",
		"This session belongs to channel type: telegram.",
		"Mode: direct",
		"Path: /tmp/work",
		"Config path: /repo/.config/balda/config.yaml",
		"Base branch: n/a",
		"Git workspace tooling: disabled",
	}
	for _, snippet := range wantSnippets {
		if !strings.Contains(got, snippet) {
			t.Fatalf("buildBaldaInstruction() missing snippet %q in output:\n%s", snippet, got)
		}
	}

	if strings.Contains(got, "Git workspace guidance:") {
		t.Fatalf("buildBaldaInstruction() unexpectedly included git guidance in direct mode:\n%s", got)
	}
	if strings.Contains(got, "Available namespaces:") {
		t.Fatalf("buildBaldaInstruction() unexpectedly included generic MCP namespace docs:\n%s", got)
	}
}

func TestBuildBaldaInstruction_LeavesFormattingToTurnComposer(t *testing.T) {
	t.Parallel()

	builder := &Builder{}
	got := builder.buildBaldaInstruction(
		"tg-1-2",
		"telegram",
		"alpha",
		"norma/balda/tg-1-2",
		"/tmp/work",
		"main",
	)

	for _, stale := range []string{"Telegram formatting mode:", "[application-message-format]", "Example output:"} {
		if strings.Contains(got, stale) {
			t.Fatalf("buildBaldaInstruction() contains turn-owned formatting text %q:\n%s", stale, got)
		}
	}
}

func TestBuildBaldaInstruction_IncludesDirectConversationPolicyWithoutGoalSteering(t *testing.T) {
	t.Parallel()

	builder := &Builder{}
	got := builder.buildBaldaInstruction(
		"tg-1-2",
		"telegram",
		"alpha",
		"norma/balda/tg-1-2",
		"/tmp/work",
		"main",
	)

	wantSnippets := []string{
		"Treat ordinary user messages as ordinary conversation and reply to their actual content.",
		"Use the user's language by default unless they clearly ask for another language.",
		"Do not redirect the user to a command when a direct answer is appropriate.",
	}
	for _, snippet := range wantSnippets {
		if !strings.Contains(got, snippet) {
			t.Fatalf("buildBaldaInstruction() missing snippet %q in output:\n%s", snippet, got)
		}
	}
}

func TestBuildBaldaInstruction_IncludesProgressPolicy(t *testing.T) {
	t.Parallel()

	builder := &Builder{}
	got := builder.buildBaldaInstruction(
		"tg-1-2",
		"telegram",
		"alpha",
		"norma/balda/tg-1-2",
		"/tmp/work",
		"main",
	)

	wantSnippets := []string{
		"During authorized long-running work, use `balda.session.progress` when it is exposed",
		"real milestone, changed plan, blocker, or useful next action",
		"do not send repetitive heartbeats, content-free status, hidden reasoning, secrets, credentials, or raw configuration",
		"Progress is intermediate and does not replace the final response.",
		"Reuse one stable `idempotency_key` when retrying the same logical update.",
		"Use a new key for each distinct update, and never include sensitive data in it.",
		"Check the structured tool result before claiming that Balda accepted or delivered an update.",
		"Tool availability does not authorize unrelated messages or external actions.",
	}
	for _, snippet := range wantSnippets {
		if !strings.Contains(got, snippet) {
			t.Fatalf("buildBaldaInstruction() missing progress policy %q:\n%s", snippet, got)
		}
	}
}

func TestBuildRootRuntimeInstruction_UsesPerSessionPlaceholders(t *testing.T) {
	t.Parallel()

	builder := &Builder{
		workspaceEnabled:    true,
		workspaceBaseBranch: "main",
		workingDir:          "/repo",
	}

	got, err := builder.buildRootRuntimeInstruction(context.Background(), "alpha", "/tmp/work", SkillMetadataProjection{}, SessionInstructionContext{})
	if err != nil {
		t.Fatalf("buildRootRuntimeInstruction() error = %v", err)
	}

	for _, snippet := range []string{
		"ID: {balda_session_id}",
		"Path: {cwd}",
		"Session branch: {balda_session_branch}",
		"Main repo branch at start: {balda_repo_branch_at_start}",
	} {
		if !strings.Contains(got, snippet) {
			t.Fatalf("buildRootRuntimeInstruction() missing snippet %q in output:\n%s", snippet, got)
		}
	}
	for _, forbidden := range []string{"balda-runtime", "norma/balda/balda-runtime"} {
		if strings.Contains(got, forbidden) {
			t.Fatalf("buildRootRuntimeInstruction() unexpectedly contained %q:\n%s", forbidden, got)
		}
	}
}

func TestCreateFreshRuntimeSession_IncludesCanonicalCWDState(t *testing.T) {
	t.Parallel()

	providers := map[string]agentconfig.Config{
		"alpha": {Type: "llm"},
	}
	builder := &Builder{
		factory:  agentfactory.New(providers, mcpregistry.New(nil)),
		normaCfg: runtimeconfig.RuntimeConfig{Providers: providers},
	}
	runtime := &BuiltRuntime{
		SessionSvc: adksession.InMemoryService(),
		AppName:    "norma-balda",
	}

	workspaceDir := t.TempDir()
	sess, err := builder.CreateFreshRuntimeSession(context.Background(), runtime, "alpha", "user-1", "s-1", workspaceDir, RuntimeSessionContext{
		ArchiveID:      "lifetime-epoch",
		BaldaSessionID: "tg-1-2",
		SessionBranch:  "norma/balda/tg-1-2",
	})
	if err != nil {
		t.Fatalf("CreateFreshRuntimeSession() error = %v", err)
	}
	if got, err := sess.State().Get(chatarchivecmd.EpochStateKey); err != nil || got != "lifetime-epoch" {
		t.Fatalf("created epoch = %v, %v", got, err)
	}
	gotCWD, err := sess.State().Get(sessionstate.CWDKey)
	if err != nil {
		t.Fatalf("session state get %q error = %v", sessionstate.CWDKey, err)
	}
	if gotCWD != workspaceDir {
		t.Fatalf("session state %q = %v, want %q", sessionstate.CWDKey, gotCWD, workspaceDir)
	}
	gotBaldaSessionID, err := sess.State().Get(BaldaSessionIDStateKey)
	if err != nil {
		t.Fatalf("session state get %q error = %v", BaldaSessionIDStateKey, err)
	}
	if gotBaldaSessionID != "tg-1-2" {
		t.Fatalf("session state %q = %v, want %q", BaldaSessionIDStateKey, gotBaldaSessionID, "tg-1-2")
	}
	gotSessionBranch, err := sess.State().Get(BaldaSessionBranchStateKey)
	if err != nil {
		t.Fatalf("session state get %q error = %v", BaldaSessionBranchStateKey, err)
	}
	if gotSessionBranch != "norma/balda/tg-1-2" {
		t.Fatalf("session state %q = %v, want %q", BaldaSessionBranchStateKey, gotSessionBranch, "norma/balda/tg-1-2")
	}
	gotRepoBranch, err := sess.State().Get(BaldaRepoBranchAtStartStateKey)
	if err != nil {
		t.Fatalf("session state get %q error = %v", BaldaRepoBranchAtStartStateKey, err)
	}
	if gotRepoBranch != workspaceBranchNA {
		t.Fatalf("session state %q = %v, want %q", BaldaRepoBranchAtStartStateKey, gotRepoBranch, workspaceBranchNA)
	}
}

func TestCreateFreshRuntimeSession_ManagedProviderAbsentFromStaticFactory(t *testing.T) {
	t.Parallel()

	staticProviders := map[string]agentconfig.Config{
		"codex": {Type: agentconfig.AgentTypeGenericACP},
	}
	builder := &Builder{
		factory:  agentfactory.New(staticProviders, mcpregistry.New(nil)),
		normaCfg: runtimeconfig.RuntimeConfig{Providers: staticProviders},
	}
	service := &countingSessionService{Service: adksession.InMemoryService()}
	runtime := &BuiltRuntime{
		ProviderID: "opencode",
		SessionSvc: service,
		AppName:    "norma-balda",
	}

	workspaceDir := t.TempDir()
	sessionCtx := RuntimeSessionContext{
		ArchiveID:      "managed-epoch-1",
		BaldaSessionID: "tg-42-0",
		SessionBranch:  "norma/balda/tg-42-0",
	}

	sess, err := builder.CreateFreshRuntimeSession(t.Context(), runtime, "opencode", "user-1", "managed-epoch-1", workspaceDir, sessionCtx)
	if err != nil {
		t.Fatalf("CreateFreshRuntimeSession(managed provider) error = %v", err)
	}
	want := map[string]string{
		sessionstate.CWDKey:            workspaceDir,
		chatarchivecmd.EpochStateKey:   "managed-epoch-1",
		BaldaSessionIDStateKey:         "tg-42-0",
		BaldaSessionBranchStateKey:     "norma/balda/tg-42-0",
		BaldaRepoBranchAtStartStateKey: workspaceBranchNA,
		baldaMemoryStateKey:            "",
	}
	for key, wantValue := range want {
		got, stateErr := sess.State().Get(key)
		if stateErr != nil || got != wantValue {
			t.Fatalf("fresh state %q = %v, %v; want %q", key, got, stateErr, wantValue)
		}
	}

	gotRuntimeSess, err := builder.CreateRuntimeSession(t.Context(), runtime, "opencode", "user-1", "managed-epoch-2", workspaceDir, sessionCtx)
	if err != nil {
		t.Fatalf("CreateRuntimeSession(managed provider) error = %v", err)
	}
	if gotCWD, stateErr := gotRuntimeSess.State().Get(sessionstate.CWDKey); stateErr != nil || gotCWD != workspaceDir {
		t.Fatalf("runtime state %q = %v, %v; want %q", sessionstate.CWDKey, gotCWD, stateErr, workspaceDir)
	}

	beforeCreates := service.createCalls
	if _, err := builder.CreateFreshRuntimeSession(t.Context(), runtime, "   ", "user-1", "managed-epoch-3", workspaceDir, sessionCtx); err == nil {
		t.Fatal("CreateFreshRuntimeSession(empty agentName) error = nil, want error")
	}
	if service.createCalls != beforeCreates {
		t.Fatalf("SessionSvc.Create called on invalid agentName: %d -> %d", beforeCreates, service.createCalls)
	}
}

func TestCreateFreshLocalSessionIncludesCanonicalState(t *testing.T) {
	t.Parallel()

	service := adksession.InMemoryService()
	builder := &Builder{sessionSvc: service}
	workspaceDir := t.TempDir()
	sess, err := builder.CreateFreshLocalSession(
		t.Context(), "retained-provider", "user-1", "runtime-1", workspaceDir,
		RuntimeSessionContext{
			ArchiveID: "lifetime-epoch", BaldaSessionID: "tg-1-2",
			SessionBranch: "norma/balda/tg-1-2",
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		sessionstate.CWDKey:            workspaceDir,
		chatarchivecmd.EpochStateKey:   "lifetime-epoch",
		BaldaSessionIDStateKey:         "tg-1-2",
		BaldaSessionBranchStateKey:     "norma/balda/tg-1-2",
		BaldaRepoBranchAtStartStateKey: workspaceBranchNA,
	}
	for key, wantValue := range want {
		got, stateErr := sess.State().Get(key)
		if stateErr != nil || got != wantValue {
			t.Fatalf("state %q = %v, %v; want %q", key, got, stateErr, wantValue)
		}
	}
}

func TestOpenExistingRuntimeSessionOnlyGets(t *testing.T) {
	t.Parallel()

	base := adksession.InMemoryService()
	workspaceDir := t.TempDir()
	validState := map[string]any{
		sessionstate.CWDKey:            workspaceDir,
		BaldaSessionIDStateKey:         "tg-1-2",
		BaldaSessionBranchStateKey:     workspaceBranchNA,
		BaldaRepoBranchAtStartStateKey: workspaceBranchNA,
	}
	states := map[string]map[string]any{
		"s-1":        validState,
		"incomplete": {},
		"bad-id": copySessionState(validState, map[string]any{
			BaldaSessionIDStateKey: "tg-other",
		}),
		"bad-cwd": copySessionState(validState, map[string]any{
			sessionstate.CWDKey: t.TempDir(),
		}),
		"bad-branch": copySessionState(validState, map[string]any{
			BaldaSessionBranchStateKey: "norma/balda/other",
		}),
	}
	for sessionID, state := range states {
		if _, err := base.Create(t.Context(), &adksession.CreateRequest{
			AppName: "norma-balda", UserID: "user-1", SessionID: sessionID, State: state,
		}); err != nil {
			t.Fatalf("seed session %q: %v", sessionID, err)
		}
	}
	service := &countingSessionService{Service: base}
	builder := &Builder{}
	runtime := &BuiltRuntime{SessionSvc: service, AppName: "norma-balda"}
	sessionCtx := RuntimeSessionContext{BaldaSessionID: " tg-1-2 "}

	if _, err := builder.OpenExistingRuntimeSession(t.Context(), runtime, "alpha", "user-1", "s-1", workspaceDir, sessionCtx); err != nil {
		t.Fatalf("OpenExistingRuntimeSession() error = %v", err)
	}
	if _, err := builder.OpenExistingRuntimeSession(t.Context(), runtime, "alpha", "user-1", "missing", workspaceDir, sessionCtx); !errors.Is(err, adksession.ErrNotFound) {
		t.Fatalf("OpenExistingRuntimeSession(missing) error = %v, want ErrNotFound", err)
	}
	for _, sessionID := range []string{"incomplete", "bad-id", "bad-cwd", "bad-branch"} {
		if _, err := builder.OpenExistingRuntimeSession(t.Context(), runtime, "alpha", "user-1", sessionID, workspaceDir, sessionCtx); err == nil {
			t.Errorf("OpenExistingRuntimeSession(%s) error = nil, want identity mismatch", sessionID)
		}
	}
	if service.getCalls != 6 || service.createCalls != 0 {
		t.Fatalf("session service calls = Get %d, Create %d; want Get 6, Create 0", service.getCalls, service.createCalls)
	}
}

func copySessionState(base, overrides map[string]any) map[string]any {
	cloned := make(map[string]any, len(base))
	for key, value := range base {
		cloned[key] = value
	}
	for key, value := range overrides {
		cloned[key] = value
	}
	return cloned
}

func TestCreateFreshRuntimeSessionOnlyCreates(t *testing.T) {
	t.Parallel()

	service := &countingSessionService{Service: adksession.InMemoryService()}
	builder := &Builder{}
	runtime := &BuiltRuntime{SessionSvc: service, AppName: "norma-balda"}

	if _, err := builder.CreateFreshRuntimeSession(t.Context(), runtime, "alpha", "user-1", "s-1", t.TempDir(), RuntimeSessionContext{
		BaldaSessionID: "tg-1-2",
	}); err != nil {
		t.Fatalf("CreateFreshRuntimeSession() error = %v", err)
	}
	if service.getCalls != 0 || service.createCalls != 1 {
		t.Fatalf("session service calls = Get %d, Create %d; want Get 0, Create 1", service.getCalls, service.createCalls)
	}
}

func TestCreateFreshRuntimeSession_IncludesMemorySnapshotState(t *testing.T) {
	t.Parallel()

	sess := createRuntimeSessionWithMemory(t, true)
	gotMemory, err := sess.State().Get(memory.MemoryStateKey)
	if err != nil {
		t.Fatalf("session state get %q error = %v", memory.MemoryStateKey, err)
	}
	if gotMemory != "remember this" {
		t.Fatalf("session state %q = %v, want remember this", memory.MemoryStateKey, gotMemory)
	}
	gotUpdatedAt, err := sess.State().Get(memory.MemoryUpdatedAtStateKey)
	if err != nil {
		t.Fatalf("session state get %q error = %v", memory.MemoryUpdatedAtStateKey, err)
	}
	updatedAt, ok := gotUpdatedAt.(string)
	if !ok {
		t.Fatalf("session state %q type = %T, want string", memory.MemoryUpdatedAtStateKey, gotUpdatedAt)
	}
	if _, err := time.Parse(time.RFC3339Nano, updatedAt); err != nil {
		t.Fatalf("session state %q = %v, want RFC3339Nano timestamp: %v", memory.MemoryUpdatedAtStateKey, gotUpdatedAt, err)
	}
}

func TestCreateFreshRuntimeSession_MemoryDisabledLeavesSnapshotEmpty(t *testing.T) {
	t.Parallel()

	sess := createRuntimeSessionWithMemory(t, false)
	gotMemory, err := sess.State().Get(memory.MemoryStateKey)
	if err != nil {
		t.Fatalf("session state get %q error = %v", memory.MemoryStateKey, err)
	}
	if gotMemory != "" {
		t.Fatalf("session state %q = %v, want empty", memory.MemoryStateKey, gotMemory)
	}
	gotUpdatedAt, err := sess.State().Get(memory.MemoryUpdatedAtStateKey)
	if err != nil {
		t.Fatalf("session state get %q error = %v", memory.MemoryUpdatedAtStateKey, err)
	}
	if gotUpdatedAt != "" {
		t.Fatalf("session state %q = %v, want empty", memory.MemoryUpdatedAtStateKey, gotUpdatedAt)
	}
}

func createRuntimeSessionWithMemory(t *testing.T, memoryEnabled bool) adksession.Session {
	t.Helper()

	stateDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(stateDir, memory.MemoryFileName), []byte("remember this\n"), 0o600); err != nil {
		t.Fatalf("write memory: %v", err)
	}
	providers := map[string]agentconfig.Config{
		"alpha": {Type: "llm"},
	}
	builder := &Builder{
		factory:       agentfactory.New(providers, mcpregistry.New(nil)),
		normaCfg:      runtimeconfig.RuntimeConfig{Providers: providers},
		memoryEnabled: memoryEnabled,
		memorySnapshotReader: builderMemorySnapshotReader{
			store: memory.NewStore(newBuilderMemoryKV(), stateDir, memoryEnabled),
		},
	}
	runtime := &BuiltRuntime{
		SessionSvc: adksession.InMemoryService(),
		AppName:    "norma-balda",
	}

	sess, err := builder.CreateFreshRuntimeSession(context.Background(), runtime, "alpha", "user-1", "s-1", t.TempDir(), RuntimeSessionContext{
		BaldaSessionID: "tg-1-2",
	})
	if err != nil {
		t.Fatalf("CreateFreshRuntimeSession() error = %v", err)
	}
	return sess
}

type builderMemoryKV struct {
	mu     sync.Mutex
	values map[string]any
}

func newBuilderMemoryKV() *builderMemoryKV {
	return &builderMemoryKV{values: make(map[string]any)}
}

type builderMemorySnapshotReader struct {
	store *memory.Store
}

func (r builderMemorySnapshotReader) Snapshot(ctx context.Context) (MemorySnapshot, error) {
	snapshot, err := r.store.Snapshot(ctx)
	if err != nil {
		return MemorySnapshot{}, err
	}
	return MemorySnapshot{
		Content:   snapshot.Content,
		Version:   snapshot.Version,
		UpdatedAt: snapshot.UpdatedAt,
	}, nil
}

func (s *builderMemoryKV) GetJSON(_ context.Context, key string) (any, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	value, ok := s.values[strings.TrimSpace(key)]
	return value, ok, nil
}

func (s *builderMemoryKV) SetJSON(_ context.Context, key string, value any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.values[strings.TrimSpace(key)] = value
	return nil
}

func TestCreateFreshRuntimeSession_InvalidCWD_FailsBeforeCreate(t *testing.T) {
	t.Parallel()

	providers := map[string]agentconfig.Config{
		"alpha": {Type: agentconfig.AgentTypeGenericACP},
	}
	builder := &Builder{
		factory:  agentfactory.New(providers, mcpregistry.New(nil)),
		normaCfg: runtimeconfig.RuntimeConfig{Providers: providers},
	}
	runtime := &BuiltRuntime{
		SessionSvc: adksession.InMemoryService(),
		AppName:    "norma-balda",
	}

	_, err := builder.CreateFreshRuntimeSession(context.Background(), runtime, "alpha", "user-1", "s-1", t.TempDir()+"/missing", RuntimeSessionContext{
		BaldaSessionID: "tg-1-2",
	})
	if err == nil {
		t.Fatal("CreateFreshRuntimeSession() error = nil, want invalid cwd error")
	}
	if !strings.Contains(err.Error(), "stat session cwd") {
		t.Fatalf("CreateFreshRuntimeSession() error = %q, want stat session cwd", err)
	}
}

func TestCreateFreshRuntimeSession_RequiresBaldaSessionIDState(t *testing.T) {
	t.Parallel()

	providers := map[string]agentconfig.Config{
		"alpha": {Type: "llm"},
	}
	builder := &Builder{
		factory:  agentfactory.New(providers, mcpregistry.New(nil)),
		normaCfg: runtimeconfig.RuntimeConfig{Providers: providers},
	}
	runtime := &BuiltRuntime{
		SessionSvc: adksession.InMemoryService(),
		AppName:    "norma-balda",
	}

	_, err := builder.CreateFreshRuntimeSession(context.Background(), runtime, "alpha", "user-1", "s-1", t.TempDir(), RuntimeSessionContext{})
	if err == nil {
		t.Fatal("CreateFreshRuntimeSession() error = nil, want missing balda session id error")
	}
	if !strings.Contains(err.Error(), "balda session id is required") {
		t.Fatalf("CreateFreshRuntimeSession() error = %q, want missing balda session id", err)
	}
}

func TestHostedAgentIncludesPersistentSessionHistory(t *testing.T) {
	t.Parallel()

	capture := &historyCaptureModel{}
	ag, err := hostedagent.New(hostedagent.Config{
		Name:        "hosted-history",
		Description: "Hosted session history test agent",
		Model:       capture,
	})
	if err != nil {
		t.Fatalf("hostedagent.New() error = %v", err)
	}
	sessionSvc := adksession.InMemoryService()
	r, err := runner.New(runner.Config{
		AppName:        "norma-balda",
		Agent:          ag,
		SessionService: sessionSvc,
	})
	if err != nil {
		t.Fatalf("runner.New() error = %v", err)
	}
	created, err := sessionSvc.Create(context.Background(), &adksession.CreateRequest{
		AppName:   "norma-balda",
		UserID:    "tg-201",
		SessionID: "tg-201-0",
	})
	if err != nil {
		t.Fatalf("session.Create() error = %v", err)
	}

	runHostedHistoryTurn(t, r, created.Session.ID(), "remember alpha")
	runHostedHistoryTurn(t, r, created.Session.ID(), "what should you remember?")

	if got := len(capture.requests); got != 2 {
		t.Fatalf("model requests = %d, want 2", got)
	}
	secondTexts := requestTexts(capture.requests[1])
	for _, want := range []string{"remember alpha", "acknowledged 1", "what should you remember?"} {
		if !containsString(secondTexts, want) {
			t.Fatalf("second request texts = %#v, want %q", secondTexts, want)
		}
	}
}

func runHostedHistoryTurn(t *testing.T, r *runner.Runner, sessionID string, text string) {
	t.Helper()

	for _, err := range r.Run(context.Background(), "tg-201", sessionID, genai.NewContentFromText(text, genai.RoleUser), adkagent.RunConfig{}) {
		if err != nil {
			t.Fatalf("runner.Run(%q) error = %v", text, err)
		}
	}
}

type historyCaptureModel struct {
	requests []*model.LLMRequest
}

func (*historyCaptureModel) Capabilities() model.Capabilities { return model.Capabilities{} }

func (*historyCaptureModel) Name() string {
	return "history-capture"
}

func (m *historyCaptureModel) GenerateContent(_ context.Context, req *model.LLMRequest, _ bool) iter.Seq2[*model.LLMResponse, error] {
	m.requests = append(m.requests, req)
	reply := genai.NewContentFromText("acknowledged "+strconv.Itoa(len(m.requests)), genai.RoleModel)
	return func(yield func(*model.LLMResponse, error) bool) {
		yield(&model.LLMResponse{Content: reply}, nil)
	}
}

func requestTexts(req *model.LLMRequest) []string {
	var texts []string
	for _, content := range req.Contents {
		if content == nil {
			continue
		}
		for _, part := range content.Parts {
			if part == nil || part.Text == "" {
				continue
			}
			texts = append(texts, part.Text)
		}
	}
	return texts
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func TestCurrentRepoBranch_Fallbacks(t *testing.T) {
	t.Run("workspace_disabled", func(t *testing.T) {
		t.Parallel()

		builder := Builder{workspaceEnabled: false}
		if got := builder.currentRepoBranch(context.Background()); got != "n/a" {
			t.Fatalf("currentRepoBranch() = %q, want %q", got, "n/a")
		}
	})

	t.Run("missing_working_dir", func(t *testing.T) {
		t.Parallel()

		builder := Builder{workspaceEnabled: true}
		if got := builder.currentRepoBranch(context.Background()); got != "unknown" {
			t.Fatalf("currentRepoBranch() = %q, want %q", got, "unknown")
		}
	})

	t.Run("non_git_working_dir", func(t *testing.T) {
		workingDir := t.TempDir()
		t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(workingDir))

		builder := Builder{workspaceEnabled: true, workingDir: workingDir}
		if got := builder.currentRepoBranch(context.Background()); got != "unknown" {
			t.Fatalf("currentRepoBranch() = %q, want %q", got, "unknown")
		}
	})
}

func TestGetAgentMetadata_ExtractsModelAndReasoningEffort(t *testing.T) {
	builder := &Builder{
		normaCfg: runtimeconfig.RuntimeConfig{
			Providers: map[string]agentconfig.Config{
				"codex": {
					Type: agentconfig.AgentTypeCodexACP,
					CodexACP: &agentconfig.ACPConfig{
						Model:           "gpt-5.6-sol",
						ReasoningEffort: "high",
					},
					MCPServers: []string{"custom-mcp"},
				},
				"empty-reasoning": {
					Type: agentconfig.AgentTypeGenericACP,
					GenericACP: &agentconfig.ACPConfig{
						Cmd:   []string{"custom-acp"},
						Model: "custom-model",
					},
				},
				"openai": {
					Type: agentconfig.AgentTypeOpenAI,
					OpenAI: &agentconfig.LocalAPIConfig{
						Model: "gpt-4o",
					},
				},
				"claude-alias": {
					Type: agentconfig.AgentTypeClaudeACP,
					ClaudeCodeACP: &agentconfig.ACPConfig{
						Model:           "claude-sonnet",
						ReasoningEffort: "medium",
					},
				},
				"antigravity-alias": {
					Type: agentconfig.AgentTypeAntigravityACP,
					AntigravityACP: &agentconfig.ACPConfig{
						Model:           "gemini-pro",
						ReasoningEffort: "low",
					},
				},
			},
		},
	}

	t.Run("codex acp with reasoning", func(t *testing.T) {
		meta := builder.GetAgentMetadata("codex")
		if meta.Type != agentconfig.AgentTypeCodexACP {
			t.Errorf("Type = %q, want %q", meta.Type, agentconfig.AgentTypeCodexACP)
		}
		if meta.Model != "gpt-5.6-sol" {
			t.Errorf("Model = %q, want gpt-5.6-sol", meta.Model)
		}
		if meta.ReasoningEffort != "high" {
			t.Errorf("ReasoningEffort = %q, want high", meta.ReasoningEffort)
		}
		wantMCP := []string{"balda", "custom-mcp"}
		if !reflect.DeepEqual(meta.MCPServers, wantMCP) {
			t.Errorf("MCPServers = %#v, want %#v", meta.MCPServers, wantMCP)
		}
	})

	for _, tt := range []struct {
		name, provider, providerType, model, reasoning string
	}{
		{name: "claude compatibility alias", provider: "claude-alias", providerType: agentconfig.AgentTypeClaudeACP, model: "claude-sonnet", reasoning: "medium"},
		{name: "antigravity compatibility alias", provider: "antigravity-alias", providerType: agentconfig.AgentTypeAntigravityACP, model: "gemini-pro", reasoning: "low"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			meta := builder.GetAgentMetadata(tt.provider)
			if meta.Type != tt.providerType || meta.Model != tt.model || meta.ReasoningEffort != tt.reasoning {
				t.Fatalf("GetAgentMetadata(%q) = %+v, want type=%q model=%q reasoning=%q", tt.provider, meta, tt.providerType, tt.model, tt.reasoning)
			}
		})
	}

	t.Run("generic acp without reasoning", func(t *testing.T) {
		meta := builder.GetAgentMetadata("empty-reasoning")
		if meta.Model != "custom-model" {
			t.Errorf("Model = %q, want custom-model", meta.Model)
		}
		if meta.ReasoningEffort != "" {
			t.Errorf("ReasoningEffort = %q, want empty", meta.ReasoningEffort)
		}
	})

	t.Run("openai local provider", func(t *testing.T) {
		meta := builder.GetAgentMetadata("openai")
		if meta.Model != "gpt-4o" {
			t.Errorf("Model = %q, want gpt-4o", meta.Model)
		}
		if meta.ReasoningEffort != "" {
			t.Errorf("ReasoningEffort = %q, want empty", meta.ReasoningEffort)
		}
	})

	t.Run("missing provider", func(t *testing.T) {
		meta := builder.GetAgentMetadata("unknown")
		if meta.Type != "" || meta.Model != "" || meta.ReasoningEffort != "" {
			t.Errorf("expected empty metadata, got %+v", meta)
		}
	})
}

func TestCreateFreshRuntimeSessionRetainsInitializedEmptyMemory(t *testing.T) {
	t.Parallel()
	kv := newBuilderMemoryKV()
	const updatedAt = "2026-10-11T06:00:00Z"
	if err := kv.SetJSON(t.Context(), memorycmd.Key, memorycmd.Record{Version: 2, UpdatedAt: updatedAt, Entries: []memorycmd.Entry{}}); err != nil {
		t.Fatal(err)
	}
	providers := map[string]agentconfig.Config{"alpha": {Type: "llm"}}
	builder := &Builder{factory: agentfactory.New(providers, mcpregistry.New(nil)), normaCfg: runtimeconfig.RuntimeConfig{Providers: providers}, memoryEnabled: true, memorySnapshotReader: builderMemorySnapshotReader{store: memory.NewStore(kv, "", true)}}
	runtime := &BuiltRuntime{SessionSvc: adksession.InMemoryService(), AppName: "norma-balda"}
	sess, err := builder.CreateFreshRuntimeSession(t.Context(), runtime, "alpha", "user-1", "s-1", t.TempDir(), RuntimeSessionContext{BaldaSessionID: "tg-1-2"})
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{memory.MemoryStateKey: "", memory.MemoryVersionStateKey: "2", memory.MemoryUpdatedAtStateKey: updatedAt} {
		got, err := sess.State().Get(key)
		if err != nil || got != want {
			t.Fatalf("state%s=%v,error=%v,want%q", key, got, err, want)
		}
	}
}

func TestBuildRootRuntimeInstructionUsesBoundSessionChannel(t *testing.T) {
	t.Parallel()
	const telegramChannel = "telegram"
	for _, channel := range []string{"mattermost", "slack", telegramChannel, ""} {
		t.Run(channel, func(t *testing.T) {
			t.Parallel()
			builder := &Builder{}
			got, err := builder.buildRootRuntimeInstruction(t.Context(), "codex", "/workspace", SkillMetadataProjection{}, SessionInstructionContext{SessionID: "session-1", ChannelType: channel})
			if err != nil {
				t.Fatal(err)
			}
			want := "Read the current channel type from authenticated session metadata"
			if channel != "" {
				want = "This session belongs to channel type: " + channel + "."
			}
			if !strings.Contains(got, want) {
				t.Errorf("channel %q instruction = %q, want %q", channel, got, want)
			}
			telegramHint := strings.Contains(got, "Telegram sessions use IDs like")
			if telegramHint != (channel == telegramChannel) {
				t.Errorf("channel %q Telegram ID hint = %v, want %v", channel, telegramHint, channel == telegramChannel)
			}
		})
	}
}
