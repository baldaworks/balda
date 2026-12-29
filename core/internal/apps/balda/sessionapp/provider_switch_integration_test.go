//go:build integration

package sessionapp

import (
	"context"
	"encoding/json"
	"iter"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	baldaagent "github.com/baldaworks/balda/core/internal/apps/balda/agent"
	"github.com/baldaworks/balda/core/internal/apps/balda/appports"
	"github.com/baldaworks/balda/core/internal/apps/balda/chatarchivecmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/modelapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/providerapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/providers"
	"github.com/baldaworks/balda/core/internal/apps/balda/runtimecatalogcmd"
	baldasession "github.com/baldaworks/balda/core/internal/apps/balda/session"
	"github.com/baldaworks/balda/core/internal/apps/balda/sessioncmd"
	baldastate "github.com/baldaworks/balda/core/internal/apps/balda/state"
	"github.com/baldaworks/balda/core/internal/apps/balda/statetest"
	"github.com/baldaworks/runtime/v2/agentconfig"
	"github.com/baldaworks/runtime/v2/agentfactory"
	"github.com/baldaworks/runtime/v2/agentproduct"
	runtimeconfig "github.com/baldaworks/runtime/v2/appconfig"
	"github.com/baldaworks/runtime/v2/mcpregistry"
	"github.com/google/uuid"
	"github.com/rs/zerolog"
	adkagent "google.golang.org/adk/v2/agent"
	adksession "google.golang.org/adk/v2/session"
)

type managedProviderControl struct {
	inspectStatus agentproduct.ControlStatus
	inspectReason agentproduct.Reason
}

func (c *managedProviderControl) Inspect(context.Context, adksession.Session) agentproduct.SessionControlSnapshot {
	return agentproduct.SessionControlSnapshot{
		Status: c.inspectStatus,
		Reason: c.inspectReason,
	}
}

func (*managedProviderControl) ValidateModel(context.Context, adksession.Session, string) agentproduct.ModelValidation {
	return agentproduct.ModelValidation{Status: agentproduct.ModelUnsupported}
}

func (*managedProviderControl) ChangeModel(context.Context, adksession.Session, string) agentproduct.ModelChange {
	return agentproduct.ModelChange{Status: agentproduct.ModelChangeUnsupported}
}

func (*managedProviderControl) FastForward(context.Context, adksession.Session, agentproduct.ContextPackage) agentproduct.ContextChange {
	return agentproduct.UnsupportedFastForward()
}

type managedProviderCandidate struct {
	rt       *baldasession.BuiltRuntime
	expected uint64
	onProm   func(uint64)
}

func (c *managedProviderCandidate) Runtime() *baldasession.BuiltRuntime { return c.rt }
func (c *managedProviderCandidate) ExpectedBaseToken() uint64           { return c.expected }
func (*managedProviderCandidate) ClaimForPublication() error            { return nil }
func (c *managedProviderCandidate) Promote() error {
	if c.onProm != nil {
		c.onProm(c.rt.RuntimeBaseToken)
	}
	return nil
}
func (*managedProviderCandidate) MarkPublished()              {}
func (*managedProviderCandidate) CompletePublication() error  { return nil }
func (*managedProviderCandidate) Abort(context.Context) error { return nil }

type managedProviderRuntimeManager struct {
	mu          sync.Mutex
	sessionSvc  adksession.Service
	controls    map[string]agentproduct.SessionControl
	models      map[string]string
	seq         atomic.Uint64
	currentBase uint64
}

func (*managedProviderRuntimeManager) ProviderID() string { return "codex" }

func (m *managedProviderRuntimeManager) Runtime(ctx context.Context) (*baldasession.BuiltRuntime, error) {
	return m.RuntimeForSession(ctx, baldasession.SessionRuntimeRequest{
		TargetProviderID:  "codex",
		RuntimeSnapshotID: "snap-managed-1",
	})
}

func (m *managedProviderRuntimeManager) RuntimeForSession(ctx context.Context, req baldasession.SessionRuntimeRequest) (*baldasession.BuiltRuntime, error) {
	cand, err := m.BuildUnpublishedSessionRuntime(ctx, req)
	if err != nil {
		return nil, err
	}
	return cand.Runtime(), nil
}

func (m *managedProviderRuntimeManager) BuildUnpublishedSessionRuntime(_ context.Context, req baldasession.SessionRuntimeRequest) (baldasession.UnpublishedSessionRuntimeCandidate, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	pid := strings.TrimSpace(req.TargetProviderID)
	if pid == "" {
		var parsed struct {
			RootProviderID string `json:"RootProviderID"`
		}
		_ = json.Unmarshal([]byte(req.ProviderBindingJSON), &parsed)
		pid = strings.TrimSpace(parsed.RootProviderID)
	}
	if pid == "" {
		pid = "codex"
	}
	source := "configured"
	if pid != "codex" {
		source = "managed"
	}
	model := m.models[pid]
	binding := `{"RootProviderID":"` + pid + `","Entries":[{"ProviderID":"` + pid + `","Source":"` + source + `","RevisionID":"rev-` + pid + `"}],"Reproducible":true,"Warnings":null}`
	token := m.seq.Add(1)
	expected := m.currentBase
	return &managedProviderCandidate{
		expected: expected,
		onProm: func(promoted uint64) {
			m.mu.Lock()
			m.currentBase = promoted
			m.mu.Unlock()
		},
		rt: &baldasession.BuiltRuntime{
			ProviderID:          pid,
			ProviderBindingJSON: binding,
			RuntimeSnapshotID:   req.RuntimeSnapshotID,
			RuntimeBaseToken:    token,
			RecipeModel:         model,
			SessionSvc:          m.sessionSvc,
			AppName:             "norma-balda",
			SessionControl:      m.controls[pid],
		},
	}, nil
}

func (*managedProviderRuntimeManager) CurrentSessionSnapshot(context.Context, string) (string, error) {
	return "snap-managed-1", nil
}

func (*managedProviderRuntimeManager) CurrentSessionProvider(context.Context) (string, string, error) {
	return `{"RootProviderID":"opencode","Entries":[{"ProviderID":"opencode","Source":"managed","RevisionID":"rev-opencode"}],"Reproducible":true,"Warnings":null}`, "", nil
}

func (*managedProviderRuntimeManager) DescribeSessionConfiguration(context.Context, baldasession.SessionRuntimeRequest) (sessioncmd.ConfigurationSummary, error) {
	return sessioncmd.ConfigurationSummary{ProviderID: "opencode", ProviderType: "opencode_acp"}, nil
}

func (*managedProviderRuntimeManager) FenceSessionRuntimeBase(string) error { return nil }
func (*managedProviderRuntimeManager) CompleteSessionRuntimeRecovery(string, uint64) error {
	return nil
}
func (*managedProviderRuntimeManager) AdoptPromotedSessionRuntime(string, uint64, baldasession.SessionRuntimeRequest) (baldasession.UnpublishedSessionRuntimeCandidate, bool) {
	return nil, false
}

func wrapManagedProductControl(t *testing.T, control agentproduct.SessionControl) agentproduct.SessionControl {
	t.Helper()
	ag, err := adkagent.New(adkagent.Config{
		Name:        "managed-provider-test-agent",
		Description: "test agent for controlAdmission",
		Run: func(adkagent.InvocationContext) iter.Seq2[*adksession.Event, error] {
			return func(func(*adksession.Event, error) bool) {}
		},
	})
	if err != nil {
		t.Fatalf("adkagent.New: %v", err)
	}
	product, err := agentproduct.New(ag, control)
	if err != nil {
		t.Fatalf("agentproduct.New: %v", err)
	}
	t.Cleanup(func() { _ = product.Close() })
	return product.Control
}

func TestSwitchProviderToManagedProviderAndResetUsesRealBuilderWithStaticCodexFactory(t *testing.T) {
	workspaceDir := t.TempDir()
	stateProvider, err := baldastate.NewSQLiteProvider(t.Context(), statetest.TempSQLite(t))
	if err != nil {
		t.Fatalf("NewSQLiteProvider: %v", err)
	}
	t.Cleanup(func() { _ = stateProvider.Close() })

	// Static startup factory only knows configured "codex"; "opencode" is Backoffice-managed.
	staticProviders := map[string]agentconfig.Config{
		"codex": {Type: agentconfig.AgentTypeGenericACP},
	}
	sessionSvc := adksession.InMemoryService()
	realBuilder := baldaagent.NewBuilder(baldaagent.BuilderParams{
		Factory:        agentfactory.New(staticProviders, mcpregistry.New(nil)),
		NormaCfg:       runtimeconfig.RuntimeConfig{Providers: staticProviders},
		WorkingDir:     workspaceDir,
		SessionService: sessionSvc,
	})

	sessionID := "tg-managed-1"
	archiveID := uuid.NewString()
	now := time.Now().UTC()
	codexRT := &baldaagent.BuiltRuntime{
		ProviderID: "codex",
		SessionSvc: sessionSvc,
		AppName:    "norma-balda",
	}
	if _, err := realBuilder.CreateFreshRuntimeSession(
		t.Context(), codexRT, "codex", "user-1", archiveID, workspaceDir,
		baldaagent.RuntimeSessionContext{ArchiveID: archiveID, BaldaSessionID: sessionID},
	); err != nil {
		t.Fatalf("seed codex ADK session: %v", err)
	}

	override := "gpt-6.2-sol"
	bindingCodex := `{"RootProviderID":"codex","Entries":[{"ProviderID":"codex","Source":"configured","RevisionID":"rev-codex"}],"Reproducible":true,"Warnings":null}`
	if err := stateProvider.Sessions().Upsert(t.Context(), baldastate.SessionRecord{
		SessionID: sessionID, UserID: "user-1", ChannelType: baldastate.ChannelTypeTelegram,
		AddressKey: "2317500:561915", AddressJSON: `{}`, AgentName: "codex", WorkspaceDir: workspaceDir,
		RuntimeSnapshotID: "snap-managed-1", ProviderBindingJSON: bindingCodex,
		ArchiveID: archiveID, RuntimeGeneration: 1, RequestedModel: &override,
		EffectiveModel: "gpt-6.2-sol", RuntimeOutcome: string(baldastate.RuntimeOperationOutcomeContextReset),
		Status: baldastate.SessionStatusActive,
	}); err != nil {
		t.Fatalf("Upsert session: %v", err)
	}

	archiveStore := stateProvider.ChatArchive()
	seedIntent, err := archiveStore.Begin(t.Context(), chatarchivecmd.Intent{
		Token: "seed-" + archiveID, Kind: chatarchivecmd.KindFresh, At: now,
		Session: chatarchivecmd.Session{
			ID: archiveID, StableID: sessionID, RuntimeID: archiveID,
			Location:    chatarchivecmd.Location{Channel: baldastate.ChannelTypeTelegram, AddressKey: "2317500:561915", Locator: "telegram:2317500:561915"},
			Persistence: chatarchivecmd.PersistenceDurable, BootID: "boot-1", StartedAt: now, ObservedAt: now,
		},
	})
	if err != nil {
		t.Fatalf("archive Begin: %v", err)
	}
	if _, err := archiveStore.Activate(t.Context(), seedIntent.Token, nil); err != nil {
		t.Fatalf("archive Activate: %v", err)
	}

	rtMgr := &managedProviderRuntimeManager{
		sessionSvc: sessionSvc,
		controls: map[string]agentproduct.SessionControl{
			"opencode": wrapManagedProductControl(t, &managedProviderControl{
				inspectStatus: agentproduct.ControlUnsupported,
				inspectReason: agentproduct.ReasonUnavailable,
			}),
		},
		models: map[string]string{
			"codex":    "gpt-6.2-sol",
			"opencode": "",
		},
	}

	mgr, err := baldasession.NewManager(baldasession.ManagerParams{
		SessionStore:       stateProvider.Sessions(),
		RuntimeOperations:  stateProvider.RuntimeOperations(),
		Archive:            archiveStore,
		RuntimeManager:     rtMgr,
		AgentBuilder:       SessionAgentBuilderAdapter{Builder: realBuilder},
		WorkingDir:         workspaceDir,
		SessionsPersistent: true,
		Logger:             zerolog.Nop(),
	})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	t.Cleanup(func() { _ = mgr.Stop(context.Background()) })

	// 1. Switch from configured codex to Backoffice-managed opencode using real Builder + controlAdmission.
	res, err := mgr.SwitchProvider(t.Context(), baldasession.ProviderSwitchRequest{
		OperationID:      "op-switch-opencode",
		SessionID:        sessionID,
		InputHash:        strings.Repeat("a", 64),
		TargetProviderID: "opencode",
	})
	if err != nil {
		t.Fatalf("SwitchProvider(opencode) error = %v", err)
	}
	if res.Status != baldasession.ProviderSwitchSwitchedReset || res.ProviderID != "opencode" ||
		res.ArchiveID == "" || res.ArchiveID == archiveID ||
		res.Outcome != baldastate.RuntimeOperationOutcomeContextReset {
		t.Fatalf("SwitchProvider(opencode) = %+v, want switched_reset to opencode", res)
	}

	rec, found, err := stateProvider.Sessions().GetBySessionID(t.Context(), sessionID)
	if err != nil || !found {
		t.Fatalf("GetBySessionID: %v %t", err, found)
	}
	if rec.ArchiveID != res.ArchiveID || rec.RuntimeSnapshotID != "snap-managed-1" ||
		rec.RequestedModel != nil || !strings.Contains(rec.ProviderBindingJSON, `"RootProviderID":"opencode"`) {
		t.Fatalf("persisted session after switch = %+v", rec)
	}

	// 2. Subsequent /reset on the managed-provider session also creates a fresh ADK session via real Builder.
	prepared, prepRes, err := mgr.PrepareFreshLifetime(t.Context(), baldasession.FreshLifetimeRequest{
		OperationID: "op-reset-opencode",
		SessionID:   sessionID,
		InputHash:   strings.Repeat("b", 64),
	})
	if err != nil || prepared == nil {
		t.Fatalf("PrepareFreshLifetime(opencode) = %p, %+v, %v", prepared, prepRes, err)
	}
	pubRes, err := mgr.PublishFreshLifetime(t.Context(), prepared)
	if err != nil || pubRes.Status != baldasession.FreshLifetimeReset {
		t.Fatalf("PublishFreshLifetime(opencode) = %+v, %v", pubRes, err)
	}

	recAfterReset, found, err := stateProvider.Sessions().GetBySessionID(t.Context(), sessionID)
	if err != nil || !found || recAfterReset.ArchiveID == res.ArchiveID {
		t.Fatalf("persisted session after reset = %+v, %t, %v", recAfterReset, found, err)
	}
}

type realSwitchScopedFactory struct {
	t     *testing.T
	onRun func(string, adkagent.InvocationContext)
}

func (f *realSwitchScopedFactory) BuildScoped(_ context.Context, req agentfactory.BuildRequest, _ map[string][]string) (adkagent.Agent, error) {
	p, err := f.BuildScopedProduct(context.Background(), req, nil)
	if err != nil {
		return nil, err
	}
	return p.Agent, nil
}

func (f *realSwitchScopedFactory) BuildScopedProduct(_ context.Context, req agentfactory.BuildRequest, _ map[string][]string) (*baldaagent.RuntimeProduct, error) {
	ag, err := adkagent.New(adkagent.Config{
		Name:        req.AgentID,
		Description: "real-runtime-manager test agent",
		Run: func(ic adkagent.InvocationContext) iter.Seq2[*adksession.Event, error] {
			if f.onRun != nil {
				f.onRun(req.AgentID, ic)
			}
			return func(func(*adksession.Event, error) bool) {}
		},
	})
	if err != nil {
		return nil, err
	}
	product, err := agentproduct.New(ag, &managedProviderControl{
		inspectStatus: agentproduct.ControlUnsupported,
		inspectReason: agentproduct.ReasonUnavailable,
	})
	if err != nil {
		return nil, err
	}
	return baldaagent.NewRuntimeProduct(product.Agent, product.Control, product.Close)
}

func (f *realSwitchScopedFactory) WithProviders(map[string]agentconfig.Config) baldaagent.ScopedRuntimeFactory {
	return f
}

type realSwitchCapabilityBinder struct {
	snapshotID string
}

func (b *realSwitchCapabilityBinder) CurrentSessionSnapshot(context.Context, string) (string, error) {
	return b.snapshotID, nil
}

func (b *realSwitchCapabilityBinder) BindSessionCapabilities(context.Context, string, baldaagent.SessionRuntimeRequest) (baldaagent.SessionCapabilityBinding, error) {
	id := runtimecatalogcmd.SnapshotID(b.snapshotID)
	return baldaagent.SessionCapabilityBinding{
		SnapshotID: id,
		Skills:     baldaagent.SkillMetadataProjection{Snapshot: id},
	}, nil
}

func TestSSHSwitchProviderQueuedAfterModelChange(t *testing.T) {
	c := newSSHChats(t, "east")
	chat := c.create(t, "first")
	before := c.record(t, "first")
	started, release := make(chan struct{}), make(chan struct{})
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	_, _, err := c.queue.Enqueue(ctx, appports.TurnTask{SessionID: "first", Run: func(ctx context.Context) error {
		close(started)
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	<-started
	change, position, err := c.models.Submit(ctx, modelapp.Request{OperationID: uuid.NewString(), SessionID: "first", Model: "beta"})
	if err != nil || position != 1 {
		t.Fatalf("model queue position %d: %v", position, err)
	}
	switchDone, position, err := c.providers.Submit(ctx, providerapp.Request{OperationID: uuid.NewString(), SessionID: "first", ProviderID: "west"})
	if err != nil || position != 2 {
		t.Fatalf("provider queue position %d: %v", position, err)
	}
	if c.hosts.log() != "" {
		t.Fatalf("network ahead of FIFO: %s", c.hosts.log())
	}
	close(release)
	if completion := <-change; completion.Err != nil || completion.Result.Status != baldasession.ModelChangeChangedLive {
		t.Fatalf("queued model change: %+v", completion)
	}
	switched := <-switchDone
	if switched.Err != nil || switched.Result.Status != baldasession.ProviderSwitchSwitchedReset || switched.Result.ArchiveID == before.ArchiveID || switched.Result.ProviderID != "west" {
		t.Fatalf("provider switch: %+v", switched)
	}
	if trace := c.hosts.log(); strings.Contains(trace, sshWest) || !strings.Contains(trace, sshEast+" session/set_config_option") {
		t.Fatalf("wrong host or non-local capability check: %s", trace)
	}
	after := c.record(t, "first")
	if after.RequestedModel != nil || after.WorkspaceDir != c.dir || after.ArchiveID != switched.Result.ArchiveID {
		t.Fatalf("switched record: %+v", after)
	}
	if answer, err := c.run(t, chat); err != nil || !strings.Contains(answer, sshWest) {
		t.Fatalf("run after switch: %q %v %s", answer, err, c.hosts.log())
	}
	if trace := c.hosts.log(); !strings.Contains(trace, sshWest+" session/new /srv/west") || strings.Contains(trace, sshWest+" session/resume") {
		t.Fatalf("foreign owner resumed: %s", trace)
	}
}

func TestSSHSwitchProviderProtectsProjects(t *testing.T) {
	for _, test := range []struct {
		name                    string
		enabled, pinned, active bool
	}{
		{"workspaces", true, false, false}, {"legacy-cold", false, true, false}, {"legacy-active", false, true, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			c := newSSHChats(t, "local")
			if test.enabled {
				for _, args := range [][]string{{"init", "-b", "main"}, {"-c", "user.name=Balda Test", "-c", "user.email=test@example.org", "commit", "--allow-empty", "-m", "fixture"}} {
					cmd := exec.CommandContext(t.Context(), "git", args...)
					cmd.Dir = c.dir
					if out, err := cmd.CombinedOutput(); err != nil {
						t.Fatalf("git fixture: %v %s", err, out)
					}
				}
				c.start(t, "local", true)
			}
			chat := c.create(t, "project")
			workspace := c.record(t, "project").WorkspaceDir
			if test.enabled && workspace == c.dir {
				t.Fatal("no Git worktree created")
			}
			c.hosts.directories[sshEast] = workspace
			file := filepath.Join(workspace, "unsaved.txt")
			if err := os.WriteFile(file, []byte("unsaved"), 0600); err != nil {
				t.Fatal(err)
			}
			if test.pinned {
				record := c.record(t, "project")
				record.BranchName = "feature/unsaved"
				if err := c.manager.UpdateRuntimeState(t.Context(), chat.Locator, map[string]any{baldaagent.BaldaSessionBranchStateKey: record.BranchName}); err != nil {
					t.Fatal(err)
				}
				if err := c.db.Sessions().Upsert(t.Context(), record); err != nil {
					t.Fatal(err)
				}
			}
			if !test.enabled {
				c.start(t, "local", false)
			}
			before := c.record(t, "project")
			if test.pinned && before.BranchName == "" {
				t.Fatal("missing saved project branch")
			}
			if test.active {
				if _, err := c.manager.RestoreSession(t.Context(), chat); err != nil {
					t.Fatal(err)
				}
			}
			attempted := c.switchProvider(t, "project", "east")
			if attempted.Status != baldasession.ProviderSwitchUnavailable {
				t.Fatalf("project switch = %+v", attempted)
			}
			after := c.record(t, "project")
			if before.ProviderBindingJSON != after.ProviderBindingJSON || before.RuntimeGeneration != after.RuntimeGeneration || before.ArchiveID != after.ArchiveID || before.BranchName != after.BranchName || after.WorkspaceDir != workspace {
				t.Fatalf("project changed: %+v -> %+v", before, after)
			}
			data, err := os.ReadFile(file)
			if err != nil || string(data) != "unsaved" || c.hosts.log() != "" {
				t.Fatalf("local file or network changed: %q %v %s", data, err, c.hosts.log())
			}
			if test.active {
				// A subsequent restart with another configured directory must not
				// reopen the old checkout, clear the epoch or repoint the session.
				c.dir = t.TempDir()
				c.start(t, "local", false)
				if _, err := c.manager.RestoreSession(t.Context(), chat); err == nil {
					t.Fatal("restored an untrusted checkout")
				}
				after = c.record(t, "project")
				data, err = os.ReadFile(file)
				if err != nil || string(data) != "unsaved" || after.ArchiveID != before.ArchiveID || after.WorkspaceDir != before.WorkspaceDir || after.ProviderBindingJSON != before.ProviderBindingJSON || c.hosts.log() != "" {
					t.Fatalf("workspace fallback changed chat: %+v, %v", after, err)
				}
			}
		})
	}
}

func TestSSHStoredBranchBlocksColdOperations(t *testing.T) {
	c := newSSHChats(t, "east")
	chat := c.create(t, "project")
	record := c.record(t, "project")
	record.BranchName = "feature/checkout"
	if err := c.manager.UpdateRuntimeState(t.Context(), chat.Locator, map[string]any{baldaagent.BaldaSessionBranchStateKey: record.BranchName}); err != nil {
		t.Fatal(err)
	}
	if err := c.db.Sessions().Upsert(t.Context(), record); err != nil {
		t.Fatal(err)
	}
	c.start(t, "local", false)
	if _, err := c.models.Inspect(t.Context(), "project"); err == nil {
		t.Fatal("model inspection bypassed saved project")
	}
	if result := c.switchProvider(t, "project", "west"); result.Status != baldasession.ProviderSwitchUnavailable {
		t.Fatalf("cross-host switch = %+v", result)
	}
	if _, err := c.manager.RestoreSession(t.Context(), chat); err == nil {
		t.Fatal("restored a remote project")
	}
	if current := c.record(t, "project"); current.ArchiveID != record.ArchiveID || current.ProviderBindingJSON != record.ProviderBindingJSON || current.BranchName != record.BranchName || c.hosts.log() != "" {
		t.Fatalf("failed restore changed project: %+v %s", current, c.hosts.log())
	}
}

func TestSSHDefaultCannotAdoptColdLegacyChat(t *testing.T) {
	c := newSSHChats(t, "local")
	c.create(t, "legacy")
	record := c.record(t, "legacy")
	record.ProviderBindingJSON = ""
	if err := c.db.Sessions().DeleteBySessionID(t.Context(), "legacy"); err != nil {
		t.Fatal(err)
	}
	if err := c.db.Sessions().Upsert(t.Context(), record); err != nil {
		t.Fatal(err)
	}
	c.start(t, "east", false)
	if c.record(t, "legacy").ProviderBindingJSON != "" {
		t.Fatal("expected unbound legacy chat")
	}
	if _, err := c.models.Inspect(t.Context(), "legacy"); err == nil {
		t.Fatal("inspected a legacy binding with an SSH default")
	}
	change, _, err := c.models.Submit(t.Context(), modelapp.Request{OperationID: uuid.NewString(), SessionID: "legacy", Model: "beta"})
	if err != nil {
		t.Fatal(err)
	}
	if result := <-change; result.Result.Status != baldasession.ModelChangeUnavailable {
		t.Fatalf("changed legacy provider: %+v", result)
	}
	if result := c.switchProvider(t, "legacy", "west"); result.Status != baldasession.ProviderSwitchUnavailable {
		t.Fatalf("adopted SSH default in provider switch: %+v", result)
	}
	if current := c.record(t, "legacy"); current.ArchiveID != record.ArchiveID || current.ProviderBindingJSON != "" || c.hosts.log() != "" {
		t.Fatalf("mutated or contacted legacy chat: %+v %s", current, c.hosts.log())
	}
}

func TestSwitchProviderThroughRealRuntimeManagerAdapterDoesNotFenceRecovery(t *testing.T) {
	workspaceDir := t.TempDir()
	stateProvider, err := baldastate.NewSQLiteProvider(t.Context(), statetest.TempSQLite(t))
	if err != nil {
		t.Fatalf("NewSQLiteProvider: %v", err)
	}
	t.Cleanup(func() { _ = stateProvider.Close() })

	sessionSvc := adksession.InMemoryService()
	staticProviders := map[string]agentconfig.Config{
		"codex": {Type: agentconfig.AgentTypeGenericACP, GenericACP: &agentconfig.ACPConfig{Cmd: []string{"codex"}}},
	}
	allProviders := map[string]agentconfig.Config{
		"codex":    staticProviders["codex"],
		"opencode": {Type: agentconfig.AgentTypeGenericACP, GenericACP: &agentconfig.ACPConfig{Cmd: []string{"opencode"}}},
	}
	realBuilder := baldaagent.NewBuilder(baldaagent.BuilderParams{
		Factory:        agentfactory.New(staticProviders, mcpregistry.New(nil)),
		ScopedFactory:  &realSwitchScopedFactory{t: t},
		NormaCfg:       runtimeconfig.RuntimeConfig{Providers: staticProviders},
		WorkingDir:     workspaceDir,
		SessionService: sessionSvc,
	})
	providerSvc := providers.New(allProviders, stateProvider.ProviderManagement(), nil)
	compiledCodex, err := providerSvc.CompileCurrent(t.Context(), "codex")
	if err != nil {
		t.Fatalf("CompileCurrent(codex): %v", err)
	}
	bindingCodexBytes, err := json.Marshal(compiledCodex.Binding)
	if err != nil {
		t.Fatalf("Marshal(codex binding): %v", err)
	}
	realRM := baldaagent.NewRuntimeManager(baldaagent.RuntimeManagerParams{
		Builder:          realBuilder,
		BaldaProviderID:  "codex",
		WorkingDir:       workspaceDir,
		StateDir:         t.TempDir(),
		ProviderService:  providerSvc,
		CapabilityBinder: &realSwitchCapabilityBinder{snapshotID: "snap-real-1"},
		MCPRegistry:      mcpregistry.New(nil),
		Logger:           zerolog.Nop(),
	})

	sessionID := "tg-real-rm-1"
	archiveID := uuid.NewString()
	now := time.Now().UTC()
	codexRT := &baldaagent.BuiltRuntime{ProviderID: "codex", SessionSvc: sessionSvc, AppName: "norma-balda"}
	if _, err := realBuilder.CreateFreshRuntimeSession(
		t.Context(), codexRT, "codex", "user-1", archiveID, workspaceDir,
		baldaagent.RuntimeSessionContext{ArchiveID: archiveID, BaldaSessionID: sessionID},
	); err != nil {
		t.Fatalf("seed codex ADK session: %v", err)
	}

	bindingCodex := string(bindingCodexBytes)
	if err := stateProvider.Sessions().Upsert(t.Context(), baldastate.SessionRecord{
		SessionID: sessionID, UserID: "user-1", ChannelType: baldastate.ChannelTypeTelegram,
		AddressKey: "99:1", AddressJSON: `{}`, AgentName: "codex", WorkspaceDir: workspaceDir,
		RuntimeSnapshotID: "snap-real-1", ProviderBindingJSON: bindingCodex,
		ArchiveID: archiveID, RuntimeGeneration: 1,
		EffectiveModel: "", RuntimeOutcome: string(baldastate.RuntimeOperationOutcomeContextReset),
		Status: baldastate.SessionStatusActive,
	}); err != nil {
		t.Fatalf("Upsert session: %v", err)
	}

	archiveStore := stateProvider.ChatArchive()
	seedIntent, err := archiveStore.Begin(t.Context(), chatarchivecmd.Intent{
		Token: "seed-" + archiveID, Kind: chatarchivecmd.KindFresh, At: now,
		Session: chatarchivecmd.Session{
			ID: archiveID, StableID: sessionID, RuntimeID: archiveID,
			Location:    chatarchivecmd.Location{Channel: baldastate.ChannelTypeTelegram, AddressKey: "99:1", Locator: "telegram:99:1"},
			Persistence: chatarchivecmd.PersistenceDurable, BootID: "boot-real", StartedAt: now, ObservedAt: now,
		},
	})
	if err != nil {
		t.Fatalf("archive Begin: %v", err)
	}
	if _, err := archiveStore.Activate(t.Context(), seedIntent.Token, nil); err != nil {
		t.Fatalf("archive Activate: %v", err)
	}

	mgr, err := baldasession.NewManager(baldasession.ManagerParams{
		SessionStore:       stateProvider.Sessions(),
		RuntimeOperations:  stateProvider.RuntimeOperations(),
		Archive:            archiveStore,
		RuntimeManager:     SessionRuntimeManagerAdapter{Manager: realRM},
		AgentBuilder:       SessionAgentBuilderAdapter{Builder: realBuilder},
		WorkingDir:         workspaceDir,
		SessionsPersistent: true,
		Logger:             zerolog.Nop(),
	})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	t.Cleanup(func() { _ = mgr.Stop(context.Background()) })

	// 1. Switch codex -> managed opencode through real RuntimeManager + SessionRuntimeManagerAdapter.
	res1, err := mgr.SwitchProvider(t.Context(), baldasession.ProviderSwitchRequest{
		OperationID:      "op-real-1",
		SessionID:        sessionID,
		InputHash:        strings.Repeat("1", 64),
		TargetProviderID: "opencode",
	})
	if err != nil {
		t.Fatalf("SwitchProvider(opencode) error = %v, result = %+v", err, res1)
	}
	if res1.Status != baldasession.ProviderSwitchSwitchedReset || res1.ProviderID != "opencode" {
		t.Fatalf("SwitchProvider(opencode) = %+v, want switched_reset", res1)
	}

	// 2. Session must NOT be fenced for recovery: switching back to codex must immediately succeed.
	res2, err := mgr.SwitchProvider(t.Context(), baldasession.ProviderSwitchRequest{
		OperationID:      "op-real-2",
		SessionID:        sessionID,
		InputHash:        strings.Repeat("2", 64),
		TargetProviderID: "codex",
	})
	if err != nil {
		t.Fatalf("SwitchProvider(codex) after opencode switch error = %v, result = %+v", err, res2)
	}
	if res2.Status != baldasession.ProviderSwitchSwitchedReset || res2.ProviderID != "codex" || res2.Generation != 3 {
		t.Fatalf("SwitchProvider(codex) = %+v, want switched_reset gen=3", res2)
	}
}
