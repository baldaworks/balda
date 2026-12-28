//go:build unit || (!integration && !e2e)

package session

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/agentcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/chatarchivecmd"
	baldastate "github.com/baldaworks/balda/core/internal/apps/balda/state"
	"github.com/rs/zerolog"
	adksession "google.golang.org/adk/v2/session"
)

func TestCreateSessionRejectsServiceKindWithoutOwnerBeforeRuntime(t *testing.T) {
	t.Parallel()

	builder := &fakeAgentBuilder{}
	manager := &Manager{
		agentBuilder: builder,
		logger:       zerolog.Nop(),
		sessions:     make(map[string]*TopicSession),
	}
	err := manager.CreateSession(t.Context(), SessionContext{
		Locator: testTelegramLocator(10, 0),
		UserID:  ensureTestUserID,
		Kind:    KindSchedule,
	}, "balda")
	if err == nil || !strings.Contains(err.Error(), "service session requires an owner job") {
		t.Fatalf("error = %v, want missing service owner", err)
	}
	if builder.freshRuntimeSessionCalls != 0 {
		t.Fatal("created runtime after rejecting execution context")
	}
}

func TestEnsureSessionRejectsUnavailableProviderBeforeDurableMutation(t *testing.T) {
	t.Parallel()

	runtimeManager := &fakeAvailabilityRuntimeManager{
		fakeBaldaRuntimeManager: fakeBaldaRuntimeManager{runtime: &BuiltRuntime{}},
		availabilityErr:         errors.Join(agentcmd.ErrProviderUnavailable, errors.New("managed provider invalid")),
	}
	workspaces := &mutationRecordingWorkspace{}
	archive := &mutationRecordingArchive{}
	store := &fakeSessionStore{}
	manager := &Manager{
		archive:          archive,
		agentBuilder:     &fakeAgentBuilder{},
		runtimeManager:   runtimeManager,
		workingDir:       t.TempDir(),
		workspaces:       workspaces,
		workspaceEnabled: true,
		sessionStore:     store,
		logger:           zerolog.Nop(),
		sessions:         make(map[string]*TopicSession),
	}

	_, err := manager.EnsureSession(t.Context(), SessionContext{
		Locator: testTelegramLocator(10, 0),
		UserID:  ensureTestUserID,
	}, "balda")
	if !errors.Is(err, agentcmd.ErrProviderUnavailable) {
		t.Fatalf("EnsureSession() error = %v, want provider unavailable", err)
	}
	if runtimeManager.availabilityCalls != 1 || runtimeManager.runtimeCalls != 0 {
		t.Fatalf("availability/runtime calls = %d/%d, want 1/0", runtimeManager.availabilityCalls, runtimeManager.runtimeCalls)
	}
	if workspaces.mutations != 0 || archive.mutations != 0 || len(store.upsertedRecords) != 0 || len(manager.sessions) != 0 {
		t.Fatalf("mutations: workspace=%d archive=%d records=%d sessions=%d", workspaces.mutations, archive.mutations, len(store.upsertedRecords), len(manager.sessions))
	}
}

type fakeAvailabilityRuntimeManager struct {
	fakeBaldaRuntimeManager
	availabilityErr   error
	availabilityCalls int
}

func (m *fakeAvailabilityRuntimeManager) EnsureProviderAvailable(context.Context) error {
	m.availabilityCalls++
	return m.availabilityErr
}

type mutationRecordingArchive struct{ mutations int }

func (*mutationRecordingArchive) ReconcileMemory(context.Context, string) error { return nil }
func (a *mutationRecordingArchive) Begin(context.Context, chatarchivecmd.Intent) (chatarchivecmd.Intent, error) {
	a.mutations++
	return chatarchivecmd.Intent{}, nil
}
func (a *mutationRecordingArchive) Activate(context.Context, string, *baldastate.SessionRecord) (chatarchivecmd.Session, error) {
	a.mutations++
	return chatarchivecmd.Session{}, nil
}
func (a *mutationRecordingArchive) Complete(context.Context, string, string) error {
	a.mutations++
	return nil
}
func (a *mutationRecordingArchive) Pending(context.Context, string, string, string) (chatarchivecmd.Intent, error) {
	a.mutations++
	return chatarchivecmd.Intent{}, chatarchivecmd.ErrNotFound
}
func (a *mutationRecordingArchive) Get(context.Context, string) (chatarchivecmd.Session, error) {
	a.mutations++
	return chatarchivecmd.Session{}, chatarchivecmd.ErrNotFound
}

func TestEnsureSessionRejectsMetadataFailure(t *testing.T) {
	storeErr := errors.New("storage unavailable")
	builder := &fakeAgentBuilder{}
	manager := &Manager{logger: zerolog.Nop(), sessions: make(map[string]*TopicSession), sessionStore: &fakeSessionStore{getByAddressErr: storeErr}, agentBuilder: builder}
	_, err := manager.EnsureSession(t.Context(), SessionContext{Locator: testTelegramLocator(10, 0), UserID: ensureTestUserID}, "balda")
	if !errors.Is(err, storeErr) {
		t.Fatalf("error = %v, want storage failure", err)
	}
	if builder.freshRuntimeSessionCalls != 0 {
		t.Fatal("created session after metadata read failure")
	}
}

func TestEnsureSessionRejectsCanceledCaller(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	manager := &Manager{logger: zerolog.Nop(), sessions: make(map[string]*TopicSession), sessionStore: &fakeSessionStore{}}
	if _, err := manager.EnsureSession(ctx, SessionContext{Locator: testTelegramLocator(10, 0), UserID: ensureTestUserID}, "balda"); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want cancellation", err)
	}
}

func TestEnsureSessionMemoryRestoreUsesPreparedADKIdentity(t *testing.T) {
	store := &fakeSessionStore{recordsByAddress: make(map[string]baldastate.SessionRecord)}
	newManager := func() *Manager {
		runtime := &BuiltRuntime{AppName: baldaRuntimeAppName, SessionSvc: adksession.InMemoryService(), RuntimeSnapshotID: currentSnapshotID}
		return &Manager{runtimeManager: &fakeBaldaRuntimeManager{providerID: "balda-provider", runtime: runtime}, agentBuilder: &sqliteAgentBuilder{}, workingDir: t.TempDir(), logger: zerolog.Nop(), sessions: make(map[string]*TopicSession), sessionStore: store}
	}
	locator := testTelegramLocator(10, 0)
	if _, err := newManager().EnsureSession(t.Context(), SessionContext{Locator: locator, UserID: ensureTestUserID}, "balda"); err != nil {
		t.Fatal(err)
	}
	restored, err := newManager().EnsureSession(t.Context(), SessionContext{Locator: locator, UserID: ensureTestUserID}, "balda")
	if err != nil {
		t.Fatal(err)
	}
	if restored.GetAgentSessionID() != testRuntimeSession(restored).ID() {
		t.Fatalf("published ADK identity = %q, actual = %q", restored.GetAgentSessionID(), testRuntimeSession(restored).ID())
	}
}
