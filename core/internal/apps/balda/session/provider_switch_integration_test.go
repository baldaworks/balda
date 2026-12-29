//go:build integration

package session

import (
	"bytes"
	"context"
	"errors"
	"iter"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/chatarchivecmd"
	baldastate "github.com/baldaworks/balda/core/internal/apps/balda/state"
	"github.com/baldaworks/balda/core/internal/apps/balda/statetest"
	"github.com/baldaworks/runtime/v2/agentproduct"
	"github.com/google/uuid"
	"github.com/rs/zerolog"
	adkagent "google.golang.org/adk/v2/agent"
	adksession "google.golang.org/adk/v2/session"
	"google.golang.org/genai"
)

type providerSwitchControl struct {
	mu                 sync.Mutex
	fastForwardSupport bool
	inspectStatus      agentproduct.ControlStatus
	inspectReason      agentproduct.Reason
	ffStatus           agentproduct.ContextChangeStatus
	ffCalls            int
	lastPackage        agentproduct.ContextPackage
}

func (c *providerSwitchControl) Inspect(_ context.Context, _ adksession.Session) agentproduct.SessionControlSnapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	status := c.inspectStatus
	if status == "" {
		status = agentproduct.ControlReady
	}
	if status != agentproduct.ControlReady {
		return agentproduct.SessionControlSnapshot{
			Status: status,
			Reason: c.inspectReason,
		}
	}
	return agentproduct.SessionControlSnapshot{
		Status:             status,
		FastForwardSupport: c.fastForwardSupport,
	}
}

func (c *providerSwitchControl) ValidateModel(context.Context, adksession.Session, string) agentproduct.ModelValidation {
	return agentproduct.ModelValidation{Status: agentproduct.ModelUnsupported}
}

func (c *providerSwitchControl) ChangeModel(context.Context, adksession.Session, string) agentproduct.ModelChange {
	return agentproduct.ModelChange{Status: agentproduct.ModelChangeUnsupported}
}

func (c *providerSwitchControl) FastForward(_ context.Context, _ adksession.Session, pkg agentproduct.ContextPackage) agentproduct.ContextChange {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ffCalls++
	c.lastPackage = pkg
	return agentproduct.ContextChange{Status: c.ffStatus}
}

type providerSwitchRuntimeCandidate struct {
	rt         *BuiltRuntime
	aborted    atomic.Int32
	promoted   atomic.Int32
	published  atomic.Int32
	completed  atomic.Int32
	closeCalls *atomic.Int32
}

func (c *providerSwitchRuntimeCandidate) Runtime() *BuiltRuntime      { return c.rt }
func (c *providerSwitchRuntimeCandidate) ExpectedBaseToken() uint64   { return 1 }
func (c *providerSwitchRuntimeCandidate) ClaimForPublication() error  { return nil }
func (c *providerSwitchRuntimeCandidate) Promote() error              { c.promoted.Add(1); return nil }
func (c *providerSwitchRuntimeCandidate) MarkPublished()              { c.published.Add(1) }
func (c *providerSwitchRuntimeCandidate) CompletePublication() error  { c.completed.Add(1); return nil }
func (c *providerSwitchRuntimeCandidate) Abort(context.Context) error { c.aborted.Add(1); return nil }

type providerSwitchRuntimeManager struct {
	mu           sync.Mutex
	sessionSvc   adksession.Service
	controls     map[string]agentproduct.SessionControl
	models       map[string]string
	buildErr     map[string]error
	closeCounts  map[string]*atomic.Int32
	buildReqs    []SessionRuntimeRequest
	lastCand     *providerSwitchRuntimeCandidate
	defaultID    string
	defaultModel string
}

func (m *providerSwitchRuntimeManager) ProviderID() string { return m.defaultID }

func (m *providerSwitchRuntimeManager) Runtime(ctx context.Context) (*BuiltRuntime, error) {
	return m.RuntimeForSession(ctx, SessionRuntimeRequest{TargetProviderID: m.defaultID, RuntimeSnapshotID: "snapshot-1"})
}

func (m *providerSwitchRuntimeManager) RuntimeForSession(ctx context.Context, req SessionRuntimeRequest) (*BuiltRuntime, error) {
	cand, err := m.BuildUnpublishedSessionRuntime(ctx, req)
	if err != nil {
		return nil, err
	}
	return cand.Runtime(), nil
}

func (m *providerSwitchRuntimeManager) BuildUnpublishedSessionRuntime(_ context.Context, req SessionRuntimeRequest) (UnpublishedSessionRuntimeCandidate, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.buildReqs = append(m.buildReqs, req)
	pid := strings.TrimSpace(req.TargetProviderID)
	if pid == "" {
		pid = providerIDFromBindingJSON(req.ProviderBindingJSON)
	}
	if pid == "" {
		pid = m.defaultID
	}
	if err := m.buildErr[pid]; err != nil {
		return nil, err
	}
	model := m.models[pid]
	if model == "" {
		model = m.defaultModel
	}
	if m.closeCounts == nil {
		m.closeCounts = map[string]*atomic.Int32{}
	}
	counter := m.closeCounts[pid]
	if counter == nil {
		counter = &atomic.Int32{}
		m.closeCounts[pid] = counter
	}
	binding := `{"RootProviderID":"` + pid + `","Entries":[{"ProviderID":"` + pid + `","Source":"managed","RevisionID":"rev-` + pid + `"}],"Reproducible":true,"Warnings":null}`
	rt := &BuiltRuntime{
		ProviderID:          pid,
		ProviderBindingJSON: binding,
		RuntimeSnapshotID:   req.RuntimeSnapshotID,
		RecipeModel:         model,
		SessionSvc:          m.sessionSvc,
		AppName:             baldaRuntimeAppName,
		SessionControl:      m.controls[pid],
		Close: func() error {
			counter.Add(1)
			return nil
		},
	}
	cand := &providerSwitchRuntimeCandidate{rt: rt, closeCalls: counter}
	m.lastCand = cand
	return cand, nil
}

func (m *providerSwitchRuntimeManager) FenceSessionRuntimeBase(string) error { return nil }
func (m *providerSwitchRuntimeManager) CompleteSessionRuntimeRecovery(string, uint64) error {
	return nil
}
func (m *providerSwitchRuntimeManager) AdoptPromotedSessionRuntime(string, uint64, SessionRuntimeRequest) (UnpublishedSessionRuntimeCandidate, bool) {
	return nil, false
}

type providerSwitchTestEnv struct {
	manager    *Manager
	provider   baldastate.Provider
	rtManager  *providerSwitchRuntimeManager
	sessionSvc adksession.Service
	sessionID  string
	archiveID  string
}

func newProviderSwitchTestEnv(t *testing.T, controls map[string]agentproduct.SessionControl) *providerSwitchTestEnv {
	t.Helper()
	stateProvider, err := baldastate.NewSQLiteProvider(t.Context(), statetest.TempSQLite(t))
	if err != nil {
		t.Fatalf("NewSQLiteProvider: %v", err)
	}
	t.Cleanup(func() { _ = stateProvider.Close() })

	svc := adksession.InMemoryService()
	sessionID := "tg-100-0"
	archiveID := uuid.NewString()
	created, err := svc.Create(t.Context(), &adksession.CreateRequest{
		AppName: baldaRuntimeAppName, UserID: "user-1", SessionID: archiveID,
		State: map[string]any{
			chatarchivecmd.EpochStateKey: archiveID,
			baldaSessionIDStateKey:       sessionID,
		},
	})
	if err != nil {
		t.Fatalf("Create ADK session: %v", err)
	}
	ev := adksession.NewEvent(t.Context(), "inv-seed")
	ev.Author = "user"
	ev.Content = &genai.Content{Role: "user", Parts: []*genai.Part{{Text: "remember my project"}}}
	if err := svc.AppendEvent(t.Context(), created.Session, ev); err != nil {
		t.Fatalf("AppendEvent: %v", err)
	}

	rtMgr := &providerSwitchRuntimeManager{
		sessionSvc: svc,
		controls:   controls,
		models: map[string]string{
			"provider-a": "model-a-default",
			"provider-b": "model-b-default",
		},
		defaultID:    "provider-a",
		defaultModel: "model-a-default",
	}

	bindingA := `{"RootProviderID":"provider-a","Entries":[{"ProviderID":"provider-a","Source":"managed","RevisionID":"rev-provider-a"}],"Reproducible":true,"Warnings":null}`
	override := "manual-override-a"
	if err := stateProvider.Sessions().Upsert(t.Context(), baldastate.SessionRecord{
		SessionID: sessionID, UserID: "user-1", ChannelType: baldastate.ChannelTypeTelegram,
		AddressKey: "100:0", AddressJSON: `{}`, AgentName: "balda",
		RuntimeSnapshotID: "snapshot-1", ProviderBindingJSON: bindingA,
		ArchiveID: archiveID, RuntimeGeneration: 1, RequestedModel: &override,
		EffectiveModel: "manual-override-a", RuntimeOutcome: string(baldastate.RuntimeOperationOutcomeContextPreserved),
		Status: baldastate.SessionStatusActive,
	}); err != nil {
		t.Fatalf("Upsert session: %v", err)
	}

	archiveStore := stateProvider.ChatArchive()
	now := time.Now().UTC()
	seedIntent, err := archiveStore.Begin(t.Context(), chatarchivecmd.Intent{
		Token: "seed-archive-" + archiveID,
		Kind:  chatarchivecmd.KindFresh,
		At:    now,
		Session: chatarchivecmd.Session{
			ID: archiveID, StableID: sessionID, RuntimeID: archiveID,
			Location:    chatarchivecmd.Location{Channel: baldastate.ChannelTypeTelegram, AddressKey: "100:0", Locator: "telegram:100:0"},
			Persistence: chatarchivecmd.PersistenceDurable, BootID: "test-boot",
			StartedAt: now, ObservedAt: now,
		},
	})
	if err != nil {
		t.Fatalf("archive Begin: %v", err)
	}
	if _, err := archiveStore.Activate(t.Context(), seedIntent.Token, nil); err != nil {
		t.Fatalf("archive Activate: %v", err)
	}

	mgr, err := NewManager(ManagerParams{
		SessionStore:      stateProvider.Sessions(),
		RuntimeOperations: stateProvider.RuntimeOperations(),
		Archive:           archiveStore,
		RuntimeManager:    rtMgr,
		AgentBuilder:      &archiveBuilder{service: svc},
		WorkingDir:        t.TempDir(),
	})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	mgr.bootID = "test-boot"

	// Seed resident TopicSession.
	rtA, err := rtMgr.RuntimeForSession(t.Context(), SessionRuntimeRequest{
		Locator: SessionLocator{ChannelType: baldastate.ChannelTypeTelegram, AddressKey: "100:0", SessionID: sessionID},
		UserID:  "user-1", AgentSessionID: archiveID, RuntimeSnapshotID: "snapshot-1", TargetProviderID: "provider-a",
	})
	if err != nil {
		t.Fatalf("RuntimeForSession A: %v", err)
	}
	topic := &TopicSession{
		sessionID: sessionID, userID: "user-1",
		locator:   SessionLocator{ChannelType: baldastate.ChannelTypeTelegram, AddressKey: "100:0", SessionID: sessionID},
		agentName: "balda",
	}
	topic.runtime = newPublishedRuntimeSlot(runtimeSlotConfig{
		runtime: rtA, session: created.Session, providerID: "provider-a",
		archiveID: archiveID, generation: 1, effectiveModel: "manual-override-a",
		outcome: string(baldastate.RuntimeOperationOutcomeContextPreserved),
	})
	mgr.mu.Lock()
	mgr.sessions[sessionID] = topic
	mgr.mu.Unlock()

	return &providerSwitchTestEnv{
		manager: mgr, provider: stateProvider, rtManager: rtMgr,
		sessionSvc: svc, sessionID: sessionID, archiveID: archiveID,
	}
}

type guardResetCandidate struct{ *providerSwitchRuntimeManager }

func (m guardResetCandidate) BuildUnpublishedSessionRuntime(ctx context.Context, req SessionRuntimeRequest) (UnpublishedSessionRuntimeCandidate, error) {
	// Simulate a provider revision that becomes remote between preparations.
	if req.ProjectWorkspace && len(m.buildReqs) == 2 {
		m.buildReqs = append(m.buildReqs, req)
		return nil, ErrRuntimeUnavailable
	}
	return m.providerSwitchRuntimeManager.BuildUnpublishedSessionRuntime(ctx, req)
}

func TestSwitchProviderChecksProjectOnBothCandidates(t *testing.T) {
	env := newProviderSwitchTestEnv(t, map[string]agentproduct.SessionControl{"provider-b": &providerSwitchControl{}})
	env.manager.activeTopicSession(env.sessionID).branchName = "feature/checkout"
	env.manager.runtimeManager = guardResetCandidate{env.rtManager}
	result, err := env.manager.SwitchProvider(t.Context(), ProviderSwitchRequest{
		OperationID: "project", SessionID: env.sessionID, TargetProviderID: "provider-b", InputHash: strings.Repeat("f", 64),
	})
	requests := env.rtManager.buildReqs
	if err != nil || result.Status != ProviderSwitchUnavailable || len(requests) != 3 || !requests[1].ProjectWorkspace || !requests[2].ProjectWorkspace || requests[1].AgentSessionID == requests[2].AgentSessionID {
		t.Fatalf("unguarded candidate: %+v, %v, %+v", result, err, requests)
	}
	if current := env.manager.activeTopicSession(env.sessionID); current == nil || current.GetArchiveID() != env.archiveID {
		t.Fatal("incumbent replaced")
	}
}

type revisedProvider struct{ *providerSwitchRuntimeManager }

func (m revisedProvider) BuildUnpublishedSessionRuntime(ctx context.Context, req SessionRuntimeRequest) (UnpublishedSessionRuntimeCandidate, error) {
	candidate, err := m.providerSwitchRuntimeManager.BuildUnpublishedSessionRuntime(ctx, req)
	if err == nil && len(m.buildReqs) == 3 {
		candidate.Runtime().ProviderBindingJSON = strings.ReplaceAll(candidate.Runtime().ProviderBindingJSON, "rev-provider-b", "changed")
	}
	return candidate, err
}

func TestSwitchProviderRevisionChangedBeforeReset(t *testing.T) {
	env := newProviderSwitchTestEnv(t, map[string]agentproduct.SessionControl{"provider-b": &providerSwitchControl{}})
	env.manager.runtimeManager = revisedProvider{env.rtManager}
	result, err := env.manager.SwitchProvider(t.Context(), ProviderSwitchRequest{
		OperationID: "revision", SessionID: env.sessionID, TargetProviderID: "provider-b", InputHash: strings.Repeat("d", 64),
	})
	if err != nil || result.Status != ProviderSwitchUnavailable || len(env.rtManager.buildReqs) != 3 || env.manager.activeTopicSession(env.sessionID).GetArchiveID() != env.archiveID {
		t.Fatalf("revision changed during preparation: %+v %v", result, err)
	}
	if _, found, err := env.provider.RuntimeOperations().Get(t.Context(), "revision"); found || err != nil {
		t.Fatalf("operation started despite changed revision: %v", err)
	}
}

type canceledProviderControl struct {
	*providerSwitchControl
	cancel context.CancelFunc
}

func (c canceledProviderControl) Inspect(ctx context.Context, sess adksession.Session) agentproduct.SessionControlSnapshot {
	c.cancel()
	return c.providerSwitchControl.Inspect(ctx, sess)
}

func TestSwitchProviderCancellationDoesNotReset(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	env := newProviderSwitchTestEnv(t, map[string]agentproduct.SessionControl{"provider-b": canceledProviderControl{&providerSwitchControl{}, cancel}})
	result, err := env.manager.SwitchProvider(ctx, ProviderSwitchRequest{
		OperationID: "canceled", SessionID: env.sessionID, TargetProviderID: "provider-b", InputHash: strings.Repeat("c", 64),
	})
	if err != nil || result.Status != ProviderSwitchUnavailable || len(env.rtManager.buildReqs) != 2 || env.manager.activeTopicSession(env.sessionID).GetArchiveID() != env.archiveID {
		t.Fatalf("cancellation reset chat: %+v, %v, %+v", result, err, env.rtManager.buildReqs)
	}
}

func TestSwitchProviderFastForwardPreservesEpochSnapshotAndHistory(t *testing.T) {
	ctrlB := &providerSwitchControl{fastForwardSupport: true, ffStatus: agentproduct.ContextSucceeded}
	env := newProviderSwitchTestEnv(t, map[string]agentproduct.SessionControl{"provider-b": ctrlB})

	req := ProviderSwitchRequest{
		OperationID: "op-ff-1", SessionID: env.sessionID,
		InputHash: strings.Repeat("a", 64), TargetProviderID: "provider-b",
	}
	res, err := env.manager.SwitchProvider(t.Context(), req)
	if err != nil {
		t.Fatalf("SwitchProvider() error = %v", err)
	}
	if res.Status != ProviderSwitchSwitchedPreserved || res.ProviderID != "provider-b" ||
		res.EffectiveModel != "model-b-default" || res.ArchiveID != env.archiveID ||
		res.Outcome != baldastate.RuntimeOperationOutcomeContextPreserved || res.Generation != 2 {
		t.Fatalf("SwitchProvider() = %+v", res)
	}
	if ctrlB.ffCalls != 1 || len(ctrlB.lastPackage.Messages()) != 1 || ctrlB.lastPackage.Messages()[0].Text != "remember my project" {
		t.Fatalf("FastForward calls=%d msgs=%+v", ctrlB.ffCalls, ctrlB.lastPackage.Messages())
	}

	// Durable state clears RequestedModel and preserves snapshot & archive.
	rec, found, err := env.provider.Sessions().GetBySessionID(t.Context(), env.sessionID)
	if err != nil || !found {
		t.Fatalf("GetBySessionID: %v %t", err, found)
	}
	if rec.RequestedModel != nil || rec.EffectiveModel != "model-b-default" ||
		rec.ArchiveID != env.archiveID || rec.RuntimeSnapshotID != "snapshot-1" ||
		rec.RuntimeGeneration != 2 || rec.RuntimeOutcome != string(baldastate.RuntimeOperationOutcomeContextPreserved) {
		t.Fatalf("persisted session = %+v", rec)
	}

	// Idempotent redelivery replays without calling FastForward again.
	replayed, err := env.manager.SwitchProvider(t.Context(), req)
	if err != nil || replayed != res {
		t.Fatalf("redelivery = %+v, %v; want %+v", replayed, err, res)
	}
	if ctrlB.ffCalls != 1 {
		t.Fatalf("FastForward calls after redelivery = %d, want 1", ctrlB.ffCalls)
	}

	// Conflicting input hash on same operation ID fails closed.
	conflictReq := req
	conflictReq.InputHash = strings.Repeat("b", 64)
	conflictRes, err := env.manager.SwitchProvider(t.Context(), conflictReq)
	if err != nil || conflictRes.Status != ProviderSwitchConflict {
		t.Fatalf("conflict = %+v, %v; want conflict", conflictRes, err)
	}
}

func TestSwitchProviderDefinitiveUnsupportedFallsBackToFreshEpochPreservingSnapshot(t *testing.T) {
	ctrlB := &providerSwitchControl{fastForwardSupport: true, ffStatus: agentproduct.ContextUnsupported}
	env := newProviderSwitchTestEnv(t, map[string]agentproduct.SessionControl{"provider-b": ctrlB})

	res, err := env.manager.SwitchProvider(t.Context(), ProviderSwitchRequest{
		OperationID: "op-reset-1", SessionID: env.sessionID,
		InputHash: strings.Repeat("c", 64), TargetProviderID: "provider-b",
	})
	if err != nil {
		t.Fatalf("SwitchProvider() error = %v", err)
	}
	if res.Status != ProviderSwitchSwitchedReset || res.ProviderID != "provider-b" ||
		res.EffectiveModel != "model-b-default" || res.ArchiveID == "" || res.ArchiveID == env.archiveID ||
		res.Outcome != baldastate.RuntimeOperationOutcomeContextReset || res.Generation != 2 {
		t.Fatalf("SwitchProvider() = %+v", res)
	}

	rec, found, err := env.provider.Sessions().GetBySessionID(t.Context(), env.sessionID)
	if err != nil || !found {
		t.Fatalf("GetBySessionID: %v %t", err, found)
	}
	if rec.ArchiveID != res.ArchiveID || rec.RuntimeSnapshotID != "snapshot-1" ||
		rec.RequestedModel != nil || rec.EffectiveModel != "model-b-default" ||
		rec.RuntimeOutcome != string(baldastate.RuntimeOperationOutcomeContextReset) {
		t.Fatalf("persisted session after fallback = %+v", rec)
	}

	// New ADK session has zero predecessor history.
	freshResp, err := env.sessionSvc.Get(t.Context(), &adksession.GetRequest{
		AppName: baldaRuntimeAppName, UserID: "user-1", SessionID: res.ArchiveID,
	})
	if err != nil || freshResp.Session.Events().Len() != 0 {
		t.Fatalf("fresh ADK session = %v, events=%d; want empty", err, freshResp.Session.Events().Len())
	}
}

func TestSwitchProviderAmbiguousFencesWithoutFallback(t *testing.T) {
	ctrlB := &providerSwitchControl{fastForwardSupport: true, ffStatus: agentproduct.ContextAmbiguous}
	env := newProviderSwitchTestEnv(t, map[string]agentproduct.SessionControl{"provider-b": ctrlB})

	res, err := env.manager.SwitchProvider(t.Context(), ProviderSwitchRequest{
		OperationID: "op-ambig-1", SessionID: env.sessionID,
		InputHash: strings.Repeat("d", 64), TargetProviderID: "provider-b",
	})
	if !errors.Is(err, ErrRuntimeRecoveryRequired) || res.Status != ProviderSwitchRecoveryRequired {
		t.Fatalf("ambiguous = %+v, %v; want recovery_required", res, err)
	}
	rec, _, _ := env.provider.Sessions().GetBySessionID(t.Context(), env.sessionID)
	if rec.ArchiveID != env.archiveID || rec.RuntimeGeneration != 1 {
		t.Fatalf("ambiguous mutated session: %+v", rec)
	}
}

func TestSwitchProviderPreparationFailureLeavesIncumbentUnchanged(t *testing.T) {
	env := newProviderSwitchTestEnv(t, nil)
	env.rtManager.buildErr = map[string]error{"provider-missing": errors.New("provider not found")}

	res, err := env.manager.SwitchProvider(t.Context(), ProviderSwitchRequest{
		OperationID: "op-fail-1", SessionID: env.sessionID,
		InputHash: strings.Repeat("e", 64), TargetProviderID: "provider-missing",
	})
	if err != nil || res.Status != ProviderSwitchUnavailable {
		t.Fatalf("prep failure = %+v, %v; want unavailable", res, err)
	}
	rec, _, _ := env.provider.Sessions().GetBySessionID(t.Context(), env.sessionID)
	if rec.ArchiveID != env.archiveID || rec.RuntimeGeneration != 1 || rec.EffectiveModel != "manual-override-a" {
		t.Fatalf("prep failure mutated session: %+v", rec)
	}
}

func TestSwitchProviderColdPostResetSession(t *testing.T) {
	ctrlB := &providerSwitchControl{fastForwardSupport: true, ffStatus: agentproduct.ContextSucceeded}
	env := newProviderSwitchTestEnv(t, map[string]agentproduct.SessionControl{"provider-b": ctrlB})

	// Evict resident TopicSession to simulate process restart (cold post-reset UUID archive).
	env.manager.mu.Lock()
	delete(env.manager.sessions, env.sessionID)
	env.manager.mu.Unlock()

	res, err := env.manager.SwitchProvider(t.Context(), ProviderSwitchRequest{
		OperationID: "op-cold-1", SessionID: env.sessionID,
		InputHash: strings.Repeat("f", 64), TargetProviderID: "provider-b",
	})
	if err != nil {
		t.Fatalf("cold SwitchProvider() error = %v", err)
	}
	if res.Status != ProviderSwitchSwitchedPreserved || res.ProviderID != "provider-b" ||
		res.ArchiveID != env.archiveID || res.Generation != 2 {
		t.Fatalf("cold SwitchProvider() = %+v", res)
	}
	if ctrlB.ffCalls != 1 || len(ctrlB.lastPackage.Messages()) != 1 || ctrlB.lastPackage.Messages()[0].Text != "remember my project" {
		t.Fatalf("cold FastForward calls=%d msgs=%+v", ctrlB.ffCalls, ctrlB.lastPackage.Messages())
	}
}

func TestSwitchProviderWithoutFastForwardFallsBackDespiteOversizedHistory(t *testing.T) {
	// Target provider does not support fast-forward (e.g. ACP opencode).
	ctrlB := &providerSwitchControl{fastForwardSupport: false}
	env := newProviderSwitchTestEnv(t, map[string]agentproduct.SessionControl{"provider-b": ctrlB})

	// Append an oversized message (>MaxContextMessageBytes) that would fail
	// portable context packaging if evaluated before checking FastForwardSupport.
	resp, err := env.sessionSvc.Get(t.Context(), &adksession.GetRequest{
		AppName: baldaRuntimeAppName, UserID: "user-1", SessionID: env.archiveID,
	})
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	evBig := adksession.NewEvent(t.Context(), "inv-oversized")
	evBig.Author = "model"
	evBig.Content = &genai.Content{
		Role:  "model",
		Parts: []*genai.Part{{Text: strings.Repeat("x", agentproduct.MaxContextMessageBytes+10)}},
	}
	if err := env.sessionSvc.AppendEvent(t.Context(), resp.Session, evBig); err != nil {
		t.Fatalf("AppendEvent: %v", err)
	}

	res, err := env.manager.SwitchProvider(t.Context(), ProviderSwitchRequest{
		OperationID: "op-no-ff-oversized", SessionID: env.sessionID,
		InputHash: strings.Repeat("9", 64), TargetProviderID: "provider-b",
	})
	if err != nil {
		t.Fatalf("SwitchProvider() error = %v", err)
	}
	if res.Status != ProviderSwitchSwitchedReset || res.ProviderID != "provider-b" ||
		res.ArchiveID == "" || res.ArchiveID == env.archiveID ||
		res.Outcome != baldastate.RuntimeOperationOutcomeContextReset {
		t.Fatalf("SwitchProvider() = %+v, want switched_reset", res)
	}
}

func wrapProviderSwitchControl(t *testing.T, control agentproduct.SessionControl) agentproduct.SessionControl {
	t.Helper()
	ag, err := adkagent.New(adkagent.Config{
		Name:        "provider-switch-test-agent",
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

func TestSwitchProviderControlAdmissionBindingMismatchFallsBackWithoutProbingFastForward(t *testing.T) {
	rawCtrl := &providerSwitchControl{
		inspectStatus: agentproduct.ControlFailed,
		inspectReason: agentproduct.ReasonBindingMismatch,
		ffStatus:      agentproduct.ContextUnsupported,
	}
	env := newProviderSwitchTestEnv(t, map[string]agentproduct.SessionControl{
		"provider-b": wrapProviderSwitchControl(t, rawCtrl),
	})

	res, err := env.manager.SwitchProvider(t.Context(), ProviderSwitchRequest{
		OperationID: "op-binding-mismatch", SessionID: env.sessionID,
		InputHash: strings.Repeat("1", 64), TargetProviderID: "provider-b",
	})
	if err != nil {
		t.Fatalf("SwitchProvider() error = %v", err)
	}
	if res.Status != ProviderSwitchSwitchedReset || res.ProviderID != "provider-b" ||
		res.ArchiveID == "" || res.ArchiveID == env.archiveID ||
		res.Outcome != baldastate.RuntimeOperationOutcomeContextReset {
		t.Fatalf("SwitchProvider() = %+v, want switched_reset", res)
	}
	if rawCtrl.ffCalls != 0 {
		t.Fatalf("FastForward calls = %d, want 0 (must not probe with invalid or synthetic package)", rawCtrl.ffCalls)
	}
}

func TestSwitchProviderControlAdmissionNonBindingFailureFailsClosedAndLogsDiagnostics(t *testing.T) {
	cases := []struct {
		name          string
		inspectStatus agentproduct.ControlStatus
		inspectReason agentproduct.Reason
		wantFFStatus  string
		wantInspect   string
		wantReason    string
	}{
		{
			name:          "pre_dispatch",
			inspectStatus: agentproduct.ControlFailed,
			inspectReason: agentproduct.ReasonPreDispatch,
			wantFFStatus:  "failed",
			wantInspect:   "failed",
			wantReason:    "pre_dispatch",
		},
		{
			name:          "closed",
			inspectStatus: agentproduct.ControlClosed,
			inspectReason: agentproduct.ReasonClosed,
			wantFFStatus:  "closed",
			wantInspect:   "closed",
			wantReason:    "closed",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rawCtrl := &providerSwitchControl{
				inspectStatus: tc.inspectStatus,
				inspectReason: tc.inspectReason,
				ffStatus:      agentproduct.ContextUnsupported,
			}
			env := newProviderSwitchTestEnv(t, map[string]agentproduct.SessionControl{
				"provider-b": wrapProviderSwitchControl(t, rawCtrl),
			})
			var logBuf bytes.Buffer
			env.manager.logger = zerolog.New(&logBuf)

			res, err := env.manager.SwitchProvider(t.Context(), ProviderSwitchRequest{
				OperationID: "op-fail-" + tc.name, SessionID: env.sessionID,
				InputHash: strings.Repeat("2", 64), TargetProviderID: "provider-b",
			})
			if err != nil {
				t.Fatalf("SwitchProvider() error = %v", err)
			}
			if res.Status != ProviderSwitchUnavailable || res.ProviderID != "provider-a" || res.ArchiveID != env.archiveID {
				t.Fatalf("SwitchProvider() = %+v, want unavailable with unchanged incumbent", res)
			}
			if rawCtrl.ffCalls != 0 {
				t.Fatalf("FastForward calls = %d, want 0", rawCtrl.ffCalls)
			}
			logged := logBuf.String()
			for _, wantSubstr := range []string{
				`"stage":"evaluate_fast_forward"`,
				`"ff_status":"` + tc.wantFFStatus + `"`,
				`"inspect_status":"` + tc.wantInspect + `"`,
				`"inspect_reason":"` + tc.wantReason + `"`,
			} {
				if !strings.Contains(logged, wantSubstr) {
					t.Fatalf("warn log %s missing %s", logged, wantSubstr)
				}
			}
		})
	}
}

type failingFreshSessionBuilder struct {
	*archiveBuilder
	createErr error
}

func (b *failingFreshSessionBuilder) CreateFreshRuntimeSession(context.Context, *BuiltRuntime, string, string, string, string, RuntimeSessionContext) (adksession.Session, error) {
	return nil, b.createErr
}

func TestSwitchProviderLogsCreateFreshSessionErrorOnFallbackFailure(t *testing.T) {
	rawCtrl := &providerSwitchControl{
		inspectStatus: agentproduct.ControlUnsupported,
		inspectReason: agentproduct.ReasonUnavailable,
	}
	env := newProviderSwitchTestEnv(t, map[string]agentproduct.SessionControl{
		"provider-b": wrapProviderSwitchControl(t, rawCtrl),
	})
	var logBuf bytes.Buffer
	env.manager.logger = zerolog.New(&logBuf)
	env.manager.agentBuilder = &failingFreshSessionBuilder{
		archiveBuilder: &archiveBuilder{service: env.sessionSvc},
		createErr:      errors.New("agent opencode not found"),
	}

	res, err := env.manager.SwitchProvider(t.Context(), ProviderSwitchRequest{
		OperationID: "op-fallback-log", SessionID: env.sessionID,
		InputHash: strings.Repeat("3", 64), TargetProviderID: "provider-b",
	})
	if err != nil {
		t.Fatalf("SwitchProvider() error = %v", err)
	}
	if res.Status != ProviderSwitchUnavailable {
		t.Fatalf("SwitchProvider() = %+v, want unavailable", res)
	}
	logged := logBuf.String()
	for _, wantSubstr := range []string{
		`"stage":"fallback_ensure_fresh_session"`,
		`"target_provider":"provider-b"`,
		`agent opencode not found`,
	} {
		if !strings.Contains(logged, wantSubstr) {
			t.Fatalf("warn log %s missing %s", logged, wantSubstr)
		}
	}
}
