//go:build integration

package session

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	baldastate "github.com/baldaworks/balda/core/internal/apps/balda/state"
	"github.com/baldaworks/balda/core/internal/apps/balda/statetest"
	"github.com/rs/zerolog"
	adksession "google.golang.org/adk/v2/session"
)

func TestStopAllWithContext_CleansWorkspaceWhenRootContextCanceled(t *testing.T) {
	ctx := context.Background()
	workingDir := t.TempDir()
	initGitRepo(t, ctx, workingDir)

	writeFile(t, filepath.Join(workingDir, "seed.txt"), "seed\n")
	runGit(t, ctx, workingDir, "add", "seed.txt")
	runGit(t, ctx, workingDir, "commit", "-m", "chore: seed")

	workspaceDir := filepath.Join(t.TempDir(), "balda-workspace")
	runGit(t, ctx, workingDir, "worktree", "add", "-b", "norma/balda/tg-1-1", workspaceDir, "HEAD")

	m := &Manager{
		workspaces:       newTestWorkspaceManager(workingDir, t.TempDir(), "master"),
		workspaceEnabled: true,
		logger:           zerolog.Nop(),
		sessions: map[string]*TopicSession{
			"tg-1-1": withTestRuntime(&TopicSession{
				sessionID:    "tg-1-1",
				locator:      testTelegramLocator(1, 1),
				workspaceDir: workspaceDir,
			}, nil, nil, nil),
		},
	}

	m.stopAllWithContext(context.Background())

	if _, err := os.Stat(workspaceDir); !os.IsNotExist(err) {
		t.Fatalf("workspace still exists after StopAll; stat err = %v", err)
	}
}

func TestResetSessionDeleteTimeoutKeepsSessionForRetry(t *testing.T) {
	ctx := context.Background()
	locator := testTelegramLocator(10, 42)
	provider, err := baldastate.NewSQLiteProvider(ctx, statetest.TempSQLite(t))
	if err != nil {
		t.Fatalf("NewSQLiteProvider() error = %v", err)
	}
	t.Cleanup(func() { _ = provider.Close() })
	service := &timeoutOnceSessionService{Service: provider.RuntimeSessions()}
	created, err := service.Create(ctx, &adksession.CreateRequest{
		AppName: baldaRuntimeAppName, UserID: "tg-101", SessionID: locator.SessionID,
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	event := adksession.NewEvent(ctx, "old-turn")
	event.Author = ensureTestAuthor
	if err := service.AppendEvent(ctx, created.Session, event); err != nil {
		t.Fatalf("AppendEvent() error = %v", err)
	}
	closed := false
	active := &TopicSession{
		sessionID: locator.SessionID,
		userID:    "tg-101",
		locator:   locator,
	}
	withTestRuntime(active, service, created.Session, func() error { closed = true; return nil })
	observer := &fakeBoundaryObserver{}
	m := &Manager{
		logger:           zerolog.Nop(),
		sessionStore:     &fakeSessionStore{},
		boundaryObserver: observer,
		sessions:         map[string]*TopicSession{locator.SessionID: active},
	}

	if err := m.ResetSession(ctx, locator); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("first ResetSession() error = %v, want deadline exceeded", err)
	}
	got, err := m.GetSession(locator)
	if err != nil || got != active {
		t.Fatalf("GetSession() after failed reset = %p, %v; want original %p", got, err, active)
	}
	if closed {
		t.Fatal("scoped runtime closed after failed reset")
	}
	oldSession, err := service.Get(ctx, &adksession.GetRequest{
		AppName: baldaRuntimeAppName, UserID: "tg-101", SessionID: locator.SessionID,
	})
	if err != nil {
		t.Fatalf("runtime session after failed reset: %v", err)
	}
	if got := oldSession.Session.Events().Len(); got != 1 {
		t.Fatalf("events after failed reset = %d, want 1", got)
	}

	if err := m.ResetSession(ctx, locator); err != nil {
		t.Fatalf("second ResetSession() error = %v", err)
	}
	if _, err := m.GetSession(locator); err == nil {
		t.Fatal("session still active after successful retry")
	}
	if !closed {
		t.Fatal("scoped runtime not closed after successful retry")
	}
	if _, err := service.Get(ctx, &adksession.GetRequest{
		AppName: baldaRuntimeAppName, UserID: "tg-101", SessionID: locator.SessionID,
	}); err == nil {
		t.Fatal("old runtime session still exists after retry")
	}
	recreated, err := service.Create(ctx, &adksession.CreateRequest{
		AppName: baldaRuntimeAppName, UserID: "tg-101", SessionID: locator.SessionID,
	})
	if err != nil {
		t.Fatalf("Create() after retry error = %v", err)
	}
	if got := recreated.Session.Events().Len(); got != 0 {
		t.Fatalf("events in fresh session = %d, want 0", got)
	}
	if len(service.deleteRequests) != 2 {
		t.Fatalf("Delete() calls = %d, want 2", len(service.deleteRequests))
	}
	if len(observer.boundaries) != 1 {
		t.Fatalf("reset boundaries = %d, want 1", len(observer.boundaries))
	}
	for _, req := range service.deleteRequests {
		if req.AppName != baldaRuntimeAppName || req.UserID != "tg-101" || req.SessionID != locator.SessionID {
			t.Fatalf("Delete() request = %+v, want original runtime identity", req)
		}
	}
}

type timeoutOnceSessionService struct {
	adksession.Service
	deleteRequests []adksession.DeleteRequest
}

func (s *timeoutOnceSessionService) Delete(ctx context.Context, req *adksession.DeleteRequest) error {
	s.deleteRequests = append(s.deleteRequests, *req)
	if len(s.deleteRequests) == 1 {
		return context.DeadlineExceeded
	}
	return s.Service.Delete(ctx, req)
}

func TestEnsureTransientSessionReopensSQLiteRuntimeAfterRestart(t *testing.T) {
	provider, err := baldastate.NewSQLiteProvider(t.Context(), statetest.TempSQLite(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = provider.Close() })

	service := provider.RuntimeSessions()
	runtimeManager := &fakeBaldaRuntimeManager{
		providerID: "balda-provider",
		runtime:    &BuiltRuntime{AppName: baldaRuntimeAppName, SessionSvc: service},
	}
	builder := &sqliteAgentBuilder{}
	locator := testTelegramLocator(10, 42)
	locator.SessionID = "sch-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	workingDir := t.TempDir()
	workspaceDir := filepath.Join(t.TempDir(), locator.SessionID)
	workspaces := &cleanupWorkspaceFixture{
		root:         filepath.Dir(workspaceDir),
		ensureResult: EnsureWorkspaceResult{Dir: workspaceDir, Created: false},
	}
	newManager := func() *Manager {
		return &Manager{
			baldaProviderName: "balda-provider", runtimeManager: runtimeManager, agentBuilder: builder,
			workingDir: workingDir, workspaces: workspaces, workspaceEnabled: true,
			logger: zerolog.Nop(), sessions: make(map[string]*TopicSession),
			sessionStore: &fakeSessionStore{}, sessionsPersistent: true,
		}
	}

	manager := newManager()
	first, err := manager.EnsureTransientSession(t.Context(), SessionContext{
		Locator: locator, UserID: "tg-101", Kind: KindSchedule, OwnerJobID: "scheduled-a",
	}, "balda")
	if err != nil {
		t.Fatalf("first EnsureTransientSession() error = %v", err)
	}
	if err := first.UpdateRuntimeState(t.Context(), map[string]any{"retained-context": "first-run"}); err != nil {
		t.Fatalf("UpdateRuntimeState() error = %v", err)
	}
	event := adksession.NewEvent(t.Context(), "first-run")
	event.Author = ensureTestAuthor
	if err := service.AppendEvent(t.Context(), testRuntimeSession(first), event); err != nil {
		t.Fatalf("AppendEvent() error = %v", err)
	}
	second, err := manager.EnsureTransientSession(t.Context(), SessionContext{
		Locator: locator, UserID: "tg-101", Kind: KindSchedule, OwnerJobID: "scheduled-b",
		AllowOwnerJobRebind: true,
	}, "balda")
	if err != nil {
		t.Fatalf("rebound EnsureTransientSession() error = %v", err)
	}
	if second != first || second.GetWorkspaceDir() != workspaceDir || second.GetOwnerJobID() != "scheduled-b" {
		t.Fatalf("rebound session = %p/%q/%q, want %p/%q/scheduled-b", second, second.GetWorkspaceDir(), second.GetOwnerJobID(), first, workspaceDir)
	}
	if value, found, err := second.RuntimeStateValue(t.Context(), "retained-context"); err != nil || !found || value != "first-run" {
		t.Fatalf("rebound runtime state = %v, %t, %v", value, found, err)
	}
	restarted, err := newManager().EnsureTransientSession(t.Context(), SessionContext{
		Locator: locator, UserID: "tg-101", Kind: KindSchedule, OwnerJobID: "scheduled-c",
	}, "balda")
	if err != nil {
		t.Fatalf("restart EnsureTransientSession() error = %v", err)
	}
	if restarted.GetWorkspaceDir() != workspaceDir || restarted.GetAgentSessionID() != first.GetAgentSessionID() {
		t.Fatalf("restarted identities = %q/%q, want %q/%q", restarted.GetWorkspaceDir(), restarted.GetAgentSessionID(), workspaceDir, first.GetAgentSessionID())
	}
	if value, found, err := restarted.RuntimeStateValue(t.Context(), "retained-context"); err != nil || !found || value != "first-run" {
		t.Fatalf("restarted runtime state = %v, %t, %v", value, found, err)
	}
	if got := testRuntimeSession(restarted).Events().Len(); got != 1 {
		t.Fatalf("restarted event history = %d, want 1", got)
	}
	if builder.legacyCalls != 2 || builder.freshCalls != 0 {
		t.Fatalf("builder calls = legacy %d, fresh %d; want legacy 2, fresh 0", builder.legacyCalls, builder.freshCalls)
	}
}

func TestCloseRunSessionDeletesPersistedEventsAfterRestart(t *testing.T) {
	provider, err := baldastate.NewSQLiteProvider(t.Context(), statetest.TempSQLite(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = provider.Close() }()
	service := provider.RuntimeSessions()
	runtimes := &fakeBaldaRuntimeManager{runtimeErr: ErrRuntimeUnavailable}
	manager := &Manager{agentBuilder: &archiveBuilder{service: service}, runtimeManager: runtimes}
	if err := manager.CloseRunSession(t.Context(), "tg-ordinary", "owner"); err == nil {
		t.Fatal("ordinary chat session accepted as private run")
	}
	for _, sessionID := range []string{
		"sch-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		"wh-bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
	} {
		created, err := service.Create(t.Context(), &adksession.CreateRequest{
			AppName: baldaRuntimeAppName, UserID: "owner", SessionID: sessionID,
		})
		if err != nil {
			t.Fatal(err)
		}
		event := adksession.NewEvent(t.Context(), "run-turn")
		event.Author = ensureTestAuthor
		if err := service.AppendEvent(t.Context(), created.Session, event); err != nil {
			t.Fatal(err)
		}
		for range 2 {
			if err := manager.CloseRunSession(t.Context(), sessionID, "owner"); err != nil {
				t.Fatal(err)
			}
		}
		recreated, err := service.Create(t.Context(), &adksession.CreateRequest{
			AppName: baldaRuntimeAppName, UserID: "owner", SessionID: sessionID,
		})
		if err != nil {
			t.Fatal(err)
		}
		if got := recreated.Session.Events().Len(); got != 0 {
			t.Fatalf("events after private session %q delete = %d", sessionID, got)
		}
	}
	if runtimes.runtimeCalls != 0 {
		t.Fatalf("private run cleanup requested the default runtime %d times", runtimes.runtimeCalls)
	}
}

func TestRestoreLegacySessionKeepsBlankBindingWithoutWrite(t *testing.T) {
	locator := testTelegramLocator(20, 84)
	dbPath := statetest.SeedSQLite(t, filepath.Join(t.TempDir(), "legacy-runtime.db"))
	provider, err := baldastate.NewSQLiteProvider(t.Context(), dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = provider.Close() })
	record := baldastate.SessionRecord{
		SessionID: locator.SessionID, UserID: "tg-201", ChannelType: locator.ChannelType,
		AddressKey: locator.AddressKey, AddressJSON: locator.AddressJSON, AgentName: "topic",
		RuntimeSnapshotID: "snapshot-persisted", Status: baldastate.SessionStatusActive,
	}
	if err := provider.Sessions().Upsert(t.Context(), record); err != nil {
		t.Fatal(err)
	}
	service := provider.RuntimeSessions()
	if _, err := service.Create(t.Context(), &adksession.CreateRequest{
		AppName: baldaRuntimeAppName, UserID: record.UserID, SessionID: record.SessionID,
	}); err != nil {
		t.Fatal(err)
	}
	runtime := &BuiltRuntime{
		AppName: baldaRuntimeAppName, SessionSvc: service, RuntimeSnapshotID: record.RuntimeSnapshotID,
		ProviderBindingJSON: publicationBinding,
	}
	runtimeManager := &fakeScopedRuntimeManager{
		fakeBaldaRuntimeManager: fakeBaldaRuntimeManager{providerID: "balda-provider", runtime: runtime},
		sessionRuntime:          runtime,
	}
	builder := &sqliteAgentBuilder{}
	m := &Manager{
		baldaProviderName: "balda-provider", runtimeManager: runtimeManager, agentBuilder: builder,
		workingDir: t.TempDir(), logger: zerolog.Nop(), sessions: make(map[string]*TopicSession),
		sessionStore: provider.Sessions(), runtimeOperations: provider.RuntimeOperations(),
	}
	probe, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = probe.Close() })
	if _, err := probe.ExecContext(t.Context(), `CREATE TRIGGER reject_legacy_binding_adoption BEFORE UPDATE ON balda_session_metadata BEGIN SELECT RAISE(ABORT,'legacy row must not be rewritten'); END`); err != nil {
		t.Fatal(err)
	}

	restored, err := m.RestoreSession(t.Context(), SessionContext{Locator: locator})
	if err != nil {
		t.Fatal(err)
	}
	if got := runtimeManager.sessionRequests[0].ProviderBindingJSON; got != "" {
		t.Fatalf("legacy restore requested binding = %q", got)
	}
	repeated, err := m.RestoreSession(t.Context(), SessionContext{Locator: locator})
	if err != nil || repeated != restored {
		t.Fatalf("repeated RestoreSession() = %p, %v; want %p", repeated, err, restored)
	}
	lease, err := restored.AcquireRuntime()
	if err != nil {
		t.Fatal(err)
	}
	if lease.EffectiveModel() != "" || lease.Generation() != 0 || lease.ProviderBindingJSON() != publicationBinding {
		t.Fatalf("legacy runtime = model %q generation %d binding %q", lease.EffectiveModel(), lease.Generation(), lease.ProviderBindingJSON())
	}
	lease.Release()
	got, found, err := provider.Sessions().GetBySessionID(t.Context(), record.SessionID)
	if err != nil || !found || got != record {
		t.Fatalf("legacy metadata = %+v, %t, %v; want unchanged %+v", got, found, err, record)
	}
}

func TestRestoreFallbackPreservesRequestedModelPreference(t *testing.T) {
	const (
		providerID     = "provider-id"
		displayLabel   = "display-label"
		recipeModel    = "recipe-a"
		requestedModel = "requested-b"
	)
	locator := testTelegramLocator(31, 73)
	dbPath := statetest.SeedSQLite(t, filepath.Join(t.TempDir(), "requested-model-fallback.db"))
	provider, err := baldastate.NewSQLiteProvider(t.Context(), dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = provider.Close() })
	requestedPreference := requestedModel
	record := baldastate.SessionRecord{
		SessionID: locator.SessionID, UserID: ensureTestUserID,
		ChannelType: locator.ChannelType, AddressKey: locator.AddressKey, AddressJSON: locator.AddressJSON,
		AgentName: displayLabel, RuntimeSnapshotID: "snapshot-persisted", ProviderBindingJSON: publicationBinding,
		RuntimeGeneration: 4, RequestedModel: &requestedPreference, EffectiveModel: recipeModel,
		Status: baldastate.SessionStatusActive,
	}
	if err := provider.Sessions().Upsert(t.Context(), record); err != nil {
		t.Fatal(err)
	}
	if _, err := provider.RuntimeSessions().Create(t.Context(), &adksession.CreateRequest{
		AppName: baldaRuntimeAppName, UserID: record.UserID, SessionID: record.SessionID,
	}); err != nil {
		t.Fatal(err)
	}
	currentRuntime := &BuiltRuntime{
		AppName: baldaRuntimeAppName, SessionSvc: provider.RuntimeSessions(), RuntimeSnapshotID: currentSnapshotID,
		ProviderBindingJSON: publicationBinding, RecipeModel: requestedModel,
	}
	runtimeManager := &fakeScopedRuntimeManager{
		fakeBaldaRuntimeManager: fakeBaldaRuntimeManager{providerID: providerID},
		runtimeForSession: func(request SessionRuntimeRequest) (*BuiltRuntime, error) {
			if request.ModelOverride == nil || *request.ModelOverride != requestedModel {
				t.Fatalf("runtime model override = %v, want %q", request.ModelOverride, requestedModel)
			}
			if request.RuntimeSnapshotID != "" {
				return &BuiltRuntime{RuntimeSnapshotID: "snapshot-mismatch", ProviderBindingJSON: publicationBinding}, nil
			}
			return currentRuntime, nil
		},
	}
	builder := &sqliteAgentBuilder{}
	manager := &Manager{
		baldaProviderName: providerID, runtimeManager: runtimeManager, agentBuilder: builder,
		workingDir: t.TempDir(), logger: zerolog.Nop(), sessions: make(map[string]*TopicSession),
		sessionStore: provider.Sessions(), runtimeOperations: provider.RuntimeOperations(),
	}

	restored, err := manager.RestoreSession(t.Context(), SessionContext{Locator: locator})
	if err != nil {
		t.Fatal(err)
	}
	if len(runtimeManager.sessionRequests) != 2 {
		t.Fatalf("runtime requests = %+v, want exact then fallback", runtimeManager.sessionRequests)
	}
	lease, err := restored.AcquireRuntime()
	if err != nil {
		t.Fatal(err)
	}
	if lease.EffectiveModel() != requestedModel || lease.Generation() != record.RuntimeGeneration+1 {
		t.Fatalf("fallback slot model/generation = %q/%d", lease.EffectiveModel(), lease.Generation())
	}
	lease.Release()
	info, err := manager.GetSessionInfo(t.Context(), record.SessionID)
	if err != nil || info.RequestedModel == nil || *info.RequestedModel != requestedModel || info.ActiveModel != "" || info.Model != "" {
		t.Fatalf("fallback model truth = %+v, %v", info, err)
	}
	committed, found, err := provider.Sessions().GetBySessionID(t.Context(), record.SessionID)
	if err != nil || !found || committed.RequestedModel == nil || *committed.RequestedModel != requestedModel ||
		committed.EffectiveModel != requestedModel || committed.RuntimeGeneration != record.RuntimeGeneration+1 {
		t.Fatalf("committed fallback metadata = %+v, %t, %v", committed, found, err)
	}

	probe, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = probe.Close() })
	var count int
	if err := probe.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM balda_runtime_operations`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("fallback operation count = %d, %v", count, err)
	}
	var kind, targetPreference, targetModel, operationState string
	if err := probe.QueryRowContext(t.Context(), `SELECT kind,target_requested_model,target_model,state FROM balda_runtime_operations LIMIT 1`).
		Scan(&kind, &targetPreference, &targetModel, &operationState); err != nil {
		t.Fatal(err)
	}
	if kind != string(baldastate.RuntimeOperationKindLifetimePreference) || targetPreference != requestedModel ||
		targetModel != requestedModel || operationState != string(baldastate.RuntimeOperationTerminal) {
		t.Fatalf("fallback operation = kind %q preference %q model %q state %q", kind, targetPreference, targetModel, operationState)
	}
	replayed, err := manager.RestoreSession(t.Context(), SessionContext{Locator: locator})
	if err != nil || replayed != restored || len(runtimeManager.sessionRequests) != 2 {
		t.Fatalf("fallback replay = %p, %v; runtime requests=%d", replayed, err, len(runtimeManager.sessionRequests))
	}
	if err := probe.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM balda_runtime_operations`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("fallback replay operation count = %d, %v", count, err)
	}
}

func TestRestoreFallbackUsesBoundRuntimeRecipeReceipt(t *testing.T) {
	const (
		providerID   = "managed-only"
		displayModel = "root-display-a"
		boundModel   = "managed-binding-b"
	)
	locator := testTelegramLocator(32, 74)
	dbPath := statetest.SeedSQLite(t, filepath.Join(t.TempDir(), "bound-recipe-fallback.db"))
	provider, err := baldastate.NewSQLiteProvider(t.Context(), dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = provider.Close() })
	record := baldastate.SessionRecord{
		SessionID: locator.SessionID, UserID: ensureTestUserID,
		ChannelType: locator.ChannelType, AddressKey: locator.AddressKey, AddressJSON: locator.AddressJSON,
		AgentName: displayModel, RuntimeSnapshotID: "snapshot-persisted", ProviderBindingJSON: publicationBinding,
		RuntimeGeneration: 2, EffectiveModel: displayModel, Status: baldastate.SessionStatusActive,
	}
	if err := provider.Sessions().Upsert(t.Context(), record); err != nil {
		t.Fatal(err)
	}
	if _, err := provider.RuntimeSessions().Create(t.Context(), &adksession.CreateRequest{
		AppName: baldaRuntimeAppName, UserID: record.UserID, SessionID: record.SessionID,
	}); err != nil {
		t.Fatal(err)
	}
	currentRuntime := &BuiltRuntime{
		AppName: baldaRuntimeAppName, SessionSvc: provider.RuntimeSessions(), RuntimeSnapshotID: currentSnapshotID,
		ProviderBindingJSON: publicationBinding, RecipeModel: boundModel,
	}
	runtimeManager := &fakeScopedRuntimeManager{
		fakeBaldaRuntimeManager: fakeBaldaRuntimeManager{providerID: providerID},
		runtimeForSession: func(request SessionRuntimeRequest) (*BuiltRuntime, error) {
			if request.ModelOverride != nil {
				t.Fatalf("runtime model override = %v, want nil recipe selection", request.ModelOverride)
			}
			if request.RuntimeSnapshotID != "" {
				return &BuiltRuntime{
					RuntimeSnapshotID: "snapshot-mismatch", ProviderBindingJSON: publicationBinding, RecipeModel: displayModel,
				}, nil
			}
			return currentRuntime, nil
		},
	}
	manager := &Manager{
		baldaProviderName: providerID, runtimeManager: runtimeManager,
		agentBuilder: &sqliteAgentBuilder{},
		workingDir:   t.TempDir(), logger: zerolog.Nop(), sessions: make(map[string]*TopicSession),
		sessionStore: provider.Sessions(), runtimeOperations: provider.RuntimeOperations(),
	}

	restored, err := manager.RestoreSession(t.Context(), SessionContext{Locator: locator})
	if err != nil {
		t.Fatal(err)
	}
	lease, err := restored.AcquireRuntime()
	if err != nil {
		t.Fatal(err)
	}
	if lease.EffectiveModel() != boundModel || lease.Generation() != record.RuntimeGeneration+1 {
		t.Fatalf("bound fallback slot = model %q generation %d", lease.EffectiveModel(), lease.Generation())
	}
	lease.Release()
	committed, found, err := provider.Sessions().GetBySessionID(t.Context(), record.SessionID)
	if err != nil || !found || committed.RequestedModel != nil || committed.EffectiveModel != boundModel {
		t.Fatalf("bound fallback metadata = %+v, %t, %v", committed, found, err)
	}
	probe, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = probe.Close() })
	var kind, targetModel string
	var targetRequested sql.NullString
	if err := probe.QueryRowContext(t.Context(), `SELECT kind,target_requested_model,target_model FROM balda_runtime_operations LIMIT 1`).
		Scan(&kind, &targetRequested, &targetModel); err != nil {
		t.Fatal(err)
	}
	if kind != string(baldastate.RuntimeOperationKindLifetimePreference) || targetRequested.Valid || targetModel != boundModel {
		t.Fatalf("bound fallback operation = kind %q requested %v model %q", kind, targetRequested, targetModel)
	}
}

func TestRestoreSession_FailsWhenPersistedWorkspaceBranchMissing(t *testing.T) {
	ctx := context.Background()
	workingDir := t.TempDir()
	initGitRepo(t, ctx, workingDir)

	writeFile(t, filepath.Join(workingDir, "seed.txt"), "seed\n")
	runGit(t, ctx, workingDir, "add", "seed.txt")
	runGit(t, ctx, workingDir, "commit", "-m", "chore: seed")

	builder := &fakeAgentBuilder{}
	runtimeManager := &fakeBaldaRuntimeManager{providerID: "new-balda-provider"}
	locator := testTelegramLocator(12, 44)
	store := &fakeSessionStore{
		recordsByAddress: map[string]baldastate.SessionRecord{
			sessionAddressKey(baldastate.ChannelTypeTelegram, "12:44"): {
				SessionID:    locator.SessionID,
				ChannelType:  baldastate.ChannelTypeTelegram,
				AddressKey:   "12:44",
				AddressJSON:  `{"chat_id":12,"topic_id":44}`,
				AgentName:    "persisted",
				WorkspaceDir: filepath.Join(t.TempDir(), "missing-workspace"),
				BranchName:   "norma/balda/missing-branch",
				Status:       baldastate.SessionStatusActive,
			},
		},
	}

	m := &Manager{
		baldaProviderName: "new-balda-provider",
		runtimeManager:    runtimeManager,
		agentBuilder:      builder,
		workingDir:        workingDir,
		workspaces:        newTestWorkspaceManager(workingDir, t.TempDir(), currentBranch(t, ctx, workingDir)),
		workspaceEnabled:  true,
		logger:            zerolog.Nop(),
		sessions:          make(map[string]*TopicSession),
		sessionStore:      store,
	}

	_, err := m.RestoreSession(ctx, SessionContext{
		Locator: locator,
		UserID:  "tg-201",
	})
	if err == nil {
		t.Fatal("RestoreSession() error = nil, want missing persisted branch error")
	}
	if !strings.Contains(err.Error(), `persisted workspace branch "norma/balda/missing-branch" not found`) {
		t.Fatalf("RestoreSession() error = %q, want missing persisted branch context", err.Error())
	}
}

func TestRestoreSession_ForceRemountsCanonicalWorkspaceAfterCollision(t *testing.T) {
	ctx := context.Background()
	workingDir := t.TempDir()
	initGitRepo(t, ctx, workingDir)

	writeFile(t, filepath.Join(workingDir, "seed.txt"), "seed\n")
	runGit(t, ctx, workingDir, "add", "seed.txt")
	runGit(t, ctx, workingDir, "commit", "-m", "chore: seed")

	builder := &fakeAgentBuilder{}
	runtimeManager := &fakeBaldaRuntimeManager{providerID: "new-balda-provider"}
	stateDir := t.TempDir()
	locator := testTelegramLocator(23, 102)
	branchName := "norma/balda/" + locator.SessionID
	canonicalWorkspaceDir := filepath.Join(stateDir, "sessions", locator.SessionID)
	conflictBranch := "feature/conflict-" + locator.SessionID

	runGit(t, ctx, workingDir, "branch", branchName, "HEAD")
	runGit(t, ctx, workingDir, "worktree", "add", "-b", conflictBranch, canonicalWorkspaceDir, "HEAD")
	t.Cleanup(func() {
		_ = runGitAllowError(ctx, workingDir, "worktree", "remove", "--force", canonicalWorkspaceDir)
	})

	store := &fakeSessionStore{
		recordsByAddress: map[string]baldastate.SessionRecord{
			sessionAddressKey(baldastate.ChannelTypeTelegram, locator.AddressKey): {
				SessionID:    locator.SessionID,
				ChannelType:  baldastate.ChannelTypeTelegram,
				AddressKey:   locator.AddressKey,
				AddressJSON:  locator.AddressJSON,
				AgentName:    "persisted",
				WorkspaceDir: canonicalWorkspaceDir,
				BranchName:   branchName,
				Status:       baldastate.SessionStatusActive,
			},
		},
	}

	m := &Manager{
		baldaProviderName: "new-balda-provider",
		runtimeManager:    runtimeManager,
		agentBuilder:      builder,
		workingDir:        workingDir,
		workspaces:        newTestWorkspaceManager(workingDir, stateDir, currentBranch(t, ctx, workingDir)),
		workspaceEnabled:  true,
		logger:            zerolog.Nop(),
		sessions:          make(map[string]*TopicSession),
		sessionStore:      store,
	}

	ts, err := m.RestoreSession(ctx, SessionContext{
		Locator: locator,
		UserID:  "tg-201",
	})
	if err != nil {
		t.Fatalf("RestoreSession() error = %v", err)
	}

	if got := ts.GetWorkspaceDir(); got != canonicalWorkspaceDir {
		t.Fatalf("workspace dir = %q, want %q", got, canonicalWorkspaceDir)
	}
	if head := strings.TrimSpace(runGit(t, ctx, canonicalWorkspaceDir, "rev-parse", "--abbrev-ref", "HEAD")); head != branchName {
		t.Fatalf("canonical workspace HEAD = %q, want %q", head, branchName)
	}
}

func initGitRepo(t *testing.T, ctx context.Context, workingDir string) {
	t.Helper()
	runGit(t, ctx, workingDir, "init")
	runGit(t, ctx, workingDir, "config", "user.name", "Balda Test")
	runGit(t, ctx, workingDir, "config", "user.email", "balda-test@example.com")
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write file %s: %v", path, err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read file %s: %v", path, err)
	}
	return string(data)
}

func runGit(t *testing.T, ctx context.Context, dir string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s failed: %v\n%s", strings.Join(args, " "), err, out)
	}
	return string(out)
}

func runGitAllowError(ctx context.Context, dir string, args ...string) error {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	return cmd.Run()
}

func currentBranch(t *testing.T, ctx context.Context, dir string) string {
	t.Helper()
	return strings.TrimSpace(runGit(t, ctx, dir, "rev-parse", "--abbrev-ref", "HEAD"))
}
