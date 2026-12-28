//go:build integration

package session

import (
	"errors"
	"sync"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/sessioncmd"
	baldastate "github.com/baldaworks/balda/core/internal/apps/balda/state"
	"github.com/baldaworks/balda/core/internal/apps/balda/statetest"
	"github.com/rs/zerolog"
	adksession "google.golang.org/adk/v2/session"
)

func TestEnsureSessionAttachesTypedWorkspaceWarning(t *testing.T) {
	provider, err := baldastate.NewSQLiteProvider(t.Context(), statetest.TempSQLite(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = provider.Close() })
	workingDir := t.TempDir()
	runtime := &BuiltRuntime{
		AppName:           baldaRuntimeAppName,
		SessionSvc:        provider.RuntimeSessions(),
		RuntimeSnapshotID: currentSnapshotID,
	}
	workspaces := &mutationRecordingWorkspace{result: EnsureWorkspaceResult{Dir: workingDir, SyncSkipped: true}}
	manager := &Manager{
		runtimeManager: &fakeScopedRuntimeManager{
			fakeBaldaRuntimeManager: fakeBaldaRuntimeManager{providerID: "balda-provider", runtime: runtime},
			sessionRuntime:          runtime,
		},
		agentBuilder:     &sqliteAgentBuilder{},
		workingDir:       workingDir,
		workspaces:       workspaces,
		workspaceEnabled: true,
		sessionStore:     provider.Sessions(),
		logger:           zerolog.Nop(),
		sessions:         make(map[string]*TopicSession),
	}

	result, err := manager.EnsureSessionForTurn(t.Context(), SessionContext{
		Locator: testTelegramLocator(31, 0),
		UserID:  ensureTestUserID,
	}, "saved")
	if err != nil || result.Activation == nil {
		t.Fatalf("EnsureSession() = %+v, %v", result, err)
	}
	if got := result.Activation.Warnings; len(got) != 1 || got[0] != sessioncmd.WarningWorkspaceSyncSkipped {
		t.Fatalf("activation warnings = %v", got)
	}
}

func TestEnsureSessionRestoresSQLiteHistoryAfterRestart(t *testing.T) {
	provider, err := baldastate.NewSQLiteProvider(t.Context(), statetest.TempSQLite(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = provider.Close() })
	runtime := &BuiltRuntime{AppName: baldaRuntimeAppName, SessionSvc: provider.RuntimeSessions(), RuntimeSnapshotID: currentSnapshotID}
	builder := &sqliteAgentBuilder{}
	runtimeManager := &fakeScopedRuntimeManager{fakeBaldaRuntimeManager: fakeBaldaRuntimeManager{providerID: "balda-provider", runtime: runtime}, sessionRuntime: runtime}
	workingDir := t.TempDir()
	newManager := func() *Manager {
		return &Manager{runtimeManager: runtimeManager, agentBuilder: builder, workingDir: workingDir, logger: zerolog.Nop(), sessions: make(map[string]*TopicSession), sessionStore: provider.Sessions(), sessionsPersistent: true}
	}
	locator := testTelegramLocator(10, 0)
	first, err := newManager().EnsureSessionForTurn(t.Context(), SessionContext{Locator: locator, UserID: ensureTestUserID}, "saved-label")
	if err != nil {
		t.Fatal(err)
	}
	if first.Activation == nil || first.Activation.Kind != sessioncmd.ActivationCreated {
		t.Fatalf("created activation = %+v", first.Activation)
	}
	event := adksession.NewEvent(t.Context(), "saved-turn")
	event.Author = ensureTestAuthor
	event.Actions.StateDelta = map[string]any{"saved_value": "keep"}
	if err := runtime.SessionSvc.AppendEvent(t.Context(), testRuntimeSession(first), event); err != nil {
		t.Fatal(err)
	}
	inbound := locator
	restored, err := newManager().EnsureSessionForTurn(t.Context(), SessionContext{Locator: inbound, UserID: "tg-requester"}, "new-label")
	if err != nil {
		t.Fatal(err)
	}
	if restored.Activation == nil || restored.Activation.Kind != sessioncmd.ActivationRestored {
		t.Fatalf("restored activation = %+v, created = %+v", restored.Activation, first.Activation)
	}
	if restored.GetSessionID() != locator.SessionID || restored.GetUserID() != ensureTestUserID || restored.GetAgentName() != "saved-label" {
		t.Fatalf("restored identity = %q/%q/%q", restored.GetSessionID(), restored.GetUserID(), restored.GetAgentName())
	}
	if restored.GetAgentSessionID() != first.GetAgentSessionID() {
		t.Fatalf("restored provider identity = %q, want original %q", restored.GetAgentSessionID(), first.GetAgentSessionID())
	}
	if restored.GetRuntimeSnapshotID() != currentSnapshotID {
		t.Fatalf("snapshot = %q", restored.GetRuntimeSnapshotID())
	}
	if got := testRuntimeSession(restored).Events().Len(); got != 1 {
		t.Fatalf("history events = %d, want 1", got)
	}
	if got, err := testRuntimeSession(restored).State().Get("saved_value"); err != nil || got != "keep" {
		t.Fatalf("saved state = %v, %v", got, err)
	}
	inbound.SessionID = "new-inbound-id"
	canonical, err := newManager().EnsureSession(t.Context(), SessionContext{Locator: inbound, UserID: "tg-requester"}, "new-label")
	if err != nil {
		t.Fatal(err)
	}
	if canonical.GetSessionID() != locator.SessionID || testRuntimeSession(canonical).Events().Len() != 1 {
		t.Fatal("saved identity/history lost for changed inbound ID")
	}

	if builder.freshCalls != 1 {
		t.Fatalf("fresh calls = %d, want initial create only", builder.freshCalls)
	}
}

func TestEnsureSessionConcurrentSQLiteCreation(t *testing.T) {
	provider, err := baldastate.NewSQLiteProvider(t.Context(), statetest.TempSQLite(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = provider.Close() })
	runtime := &BuiltRuntime{AppName: baldaRuntimeAppName, SessionSvc: provider.RuntimeSessions(), RuntimeSnapshotID: currentSnapshotID}
	builder := &sqliteAgentBuilder{}
	manager := &Manager{runtimeManager: &fakeScopedRuntimeManager{fakeBaldaRuntimeManager: fakeBaldaRuntimeManager{providerID: "balda-provider", runtime: runtime}, sessionRuntime: runtime}, agentBuilder: builder, workingDir: t.TempDir(), logger: zerolog.Nop(), sessions: make(map[string]*TopicSession), sessionStore: provider.Sessions(), sessionsPersistent: true}
	const callers = 8
	start := make(chan struct{})
	results := make(chan *TopicSession, callers)
	errs := make(chan error, callers)
	var group sync.WaitGroup
	for range callers {
		group.Go(func() {
			<-start
			sess, err := manager.EnsureSession(t.Context(), SessionContext{Locator: testTelegramLocator(10, 0), UserID: ensureTestUserID}, "balda")
			results <- sess
			errs <- err
		})
	}
	close(start)
	group.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Error(err)
		}
	}
	var first *TopicSession
	for sess := range results {
		if first == nil {
			first = sess
		}
		if sess != first {
			t.Errorf("session = %p, want %p", sess, first)
		}
	}
	if builder.freshCalls != 1 {
		t.Fatalf("fresh calls = %d, want 1", builder.freshCalls)
	}
}

func TestEnsureSessionRecoversFailedSQLiteRestore(t *testing.T) {
	provider, err := baldastate.NewSQLiteProvider(t.Context(), statetest.TempSQLite(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = provider.Close() })
	service := provider.RuntimeSessions()
	locator := testTelegramLocator(10, 0)
	old, err := service.Create(t.Context(), &adksession.CreateRequest{AppName: baldaRuntimeAppName, UserID: ensureTestUserID, SessionID: locator.SessionID})
	if err != nil {
		t.Fatal(err)
	}
	event := adksession.NewEvent(t.Context(), "old-turn")
	event.Author = ensureTestAuthor
	if err := service.AppendEvent(t.Context(), old.Session, event); err != nil {
		t.Fatal(err)
	}
	record := baldastate.SessionRecord{SessionID: locator.SessionID, UserID: ensureTestUserID, ChannelType: locator.ChannelType, AddressKey: locator.AddressKey, AddressJSON: locator.AddressJSON, AgentName: "saved", RuntimeSnapshotID: "unavailable-snapshot", Status: baldastate.SessionStatusActive}
	if err := provider.Sessions().Upsert(t.Context(), record); err != nil {
		t.Fatal(err)
	}
	runtime := &BuiltRuntime{AppName: baldaRuntimeAppName, SessionSvc: service, RuntimeSnapshotID: currentSnapshotID}
	builder := &sqliteAgentBuilder{}
	observer := &fakeBoundaryObserver{}
	manager := &Manager{runtimeManager: &fakeScopedRuntimeManager{fakeBaldaRuntimeManager: fakeBaldaRuntimeManager{providerID: "balda-provider", runtime: runtime}, runtimeForSession: func(request SessionRuntimeRequest) (*BuiltRuntime, error) {
		if request.RuntimeSnapshotID != "" {
			return nil, errors.New("saved capabilities unavailable")
		}
		return runtime, nil
	}}, agentBuilder: builder, workingDir: t.TempDir(), logger: zerolog.Nop(), sessions: make(map[string]*TopicSession), sessionStore: provider.Sessions(), runtimeOperations: provider.RuntimeOperations(), sessionsPersistent: true, boundaryObserver: observer}
	prepared, err := manager.EnsureSessionForTurn(t.Context(), SessionContext{Locator: locator, UserID: ensureTestUserID}, "new")
	if err != nil {
		t.Fatal(err)
	}
	if prepared.Activation == nil || prepared.Activation.Kind != sessioncmd.ActivationReplaced {
		t.Fatalf("fallback activation = %+v", prepared.Activation)
	}
	if testRuntimeSession(prepared).Events().Len() != 0 || prepared.GetRuntimeSnapshotID() != currentSnapshotID {
		t.Fatal("fallback did not create fresh current runtime")
	}
	saved, found, err := provider.Sessions().GetByAddress(t.Context(), locator.IntegrationID, locator.ChannelType, locator.AddressKey)
	if err != nil || !found || saved.RuntimeSnapshotID != currentSnapshotID || saved.RuntimeGeneration != 1 || saved.RuntimeOutcome != string(baldastate.RuntimeOperationOutcomeContextReset) {
		t.Fatalf("saved fallback = %+v, %v, %v", saved, found, err)
	}
	if len(observer.boundaries) != 1 || observer.boundaries[0].Reason != BoundaryReasonRotation {
		t.Fatalf("boundaries = %+v", observer.boundaries)
	}
}
