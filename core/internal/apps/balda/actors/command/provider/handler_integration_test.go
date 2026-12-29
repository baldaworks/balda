//go:build integration

package provider

import (
	"context"
	"iter"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/actors"
	"github.com/baldaworks/balda/core/internal/apps/balda/chatarchivecmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/commandcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliverycmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/providerapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/session"
	baldastate "github.com/baldaworks/balda/core/internal/apps/balda/state"
	"github.com/baldaworks/balda/core/internal/apps/balda/statetest"
	"github.com/baldaworks/go-actorlayer"
	"github.com/baldaworks/runtime/v2/agentproduct"
	"github.com/google/uuid"
	"github.com/rs/zerolog"
	adkagent "google.golang.org/adk/v2/agent"
	adksession "google.golang.org/adk/v2/session"
)

type integrationBuilder struct {
	service adksession.Service
}

func (b *integrationBuilder) CreateRuntimeSession(ctx context.Context, runtime *session.BuiltRuntime, _ string, userID, sessionID, _ string, sctx session.RuntimeSessionContext) (adksession.Session, error) {
	return b.create(ctx, runtime, userID, sessionID, sctx)
}

func (b *integrationBuilder) CreateFreshRuntimeSession(ctx context.Context, runtime *session.BuiltRuntime, _ string, userID, sessionID, _ string, sctx session.RuntimeSessionContext) (adksession.Session, error) {
	return b.create(ctx, runtime, userID, sessionID, sctx)
}

func (b *integrationBuilder) OpenExistingRuntimeSession(ctx context.Context, runtime *session.BuiltRuntime, _ string, userID, sessionID, _ string, _ session.RuntimeSessionContext) (adksession.Session, error) {
	res, err := runtime.SessionSvc.Get(ctx, &adksession.GetRequest{AppName: runtime.AppName, UserID: userID, SessionID: sessionID})
	if err != nil {
		return nil, err
	}
	return res.Session, nil
}

func (b *integrationBuilder) GetAgentMetadata(string) session.AgentMetadata {
	return session.AgentMetadata{Model: "codex-default"}
}

func (b *integrationBuilder) create(ctx context.Context, runtime *session.BuiltRuntime, userID, sessionID string, sctx session.RuntimeSessionContext) (adksession.Session, error) {
	res, err := runtime.SessionSvc.Create(ctx, &adksession.CreateRequest{
		AppName: runtime.AppName, UserID: userID, SessionID: sessionID,
		State: map[string]any{
			chatarchivecmd.EpochStateKey: sctx.ArchiveID,
			"balda_session_id":           sctx.BaldaSessionID,
		},
	})
	if err != nil {
		return nil, err
	}
	return res.Session, nil
}

type integrationControl struct {
	inspectStatus      agentproduct.ControlStatus
	inspectReason      agentproduct.Reason
	fastForwardSupport bool
	ffStatus           agentproduct.ContextChangeStatus
}

func (c *integrationControl) Inspect(context.Context, adksession.Session) agentproduct.SessionControlSnapshot {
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

func wrapIntegrationControl(t *testing.T, control agentproduct.SessionControl) agentproduct.SessionControl {
	t.Helper()
	ag, err := adkagent.New(adkagent.Config{
		Name:        "provider-command-test-agent",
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

func (*integrationControl) ValidateModel(context.Context, adksession.Session, string) agentproduct.ModelValidation {
	return agentproduct.ModelValidation{Status: agentproduct.ModelUnsupported}
}

func (*integrationControl) ChangeModel(context.Context, adksession.Session, string) agentproduct.ModelChange {
	return agentproduct.ModelChange{Status: agentproduct.ModelChangeUnsupported}
}

func (c *integrationControl) FastForward(context.Context, adksession.Session, agentproduct.ContextPackage) agentproduct.ContextChange {
	return agentproduct.ContextChange{Status: c.ffStatus}
}

type integrationCandidate struct{ rt *session.BuiltRuntime }

func (c *integrationCandidate) Runtime() *session.BuiltRuntime { return c.rt }
func (*integrationCandidate) ExpectedBaseToken() uint64        { return 1 }
func (*integrationCandidate) ClaimForPublication() error       { return nil }
func (*integrationCandidate) Promote() error                   { return nil }
func (*integrationCandidate) MarkPublished()                   {}
func (*integrationCandidate) CompletePublication() error       { return nil }
func (*integrationCandidate) Abort(context.Context) error      { return nil }

type integrationRuntimeManager struct {
	mu         sync.Mutex
	sessionSvc adksession.Service
	controls   map[string]agentproduct.SessionControl
	models     map[string]string
}

func (*integrationRuntimeManager) ProviderID() string { return "codex" }

func (m *integrationRuntimeManager) Runtime(ctx context.Context) (*session.BuiltRuntime, error) {
	return m.RuntimeForSession(ctx, session.SessionRuntimeRequest{TargetProviderID: "codex", RuntimeSnapshotID: "snap-1"})
}

func (m *integrationRuntimeManager) RuntimeForSession(ctx context.Context, req session.SessionRuntimeRequest) (*session.BuiltRuntime, error) {
	cand, err := m.BuildUnpublishedSessionRuntime(ctx, req)
	if err != nil {
		return nil, err
	}
	return cand.Runtime(), nil
}

func (m *integrationRuntimeManager) BuildUnpublishedSessionRuntime(_ context.Context, req session.SessionRuntimeRequest) (session.UnpublishedSessionRuntimeCandidate, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	pid := strings.TrimSpace(req.TargetProviderID)
	if pid == "" {
		pid = "codex"
	}
	model := m.models[pid]
	if model == "" {
		model = pid + "-default"
	}
	binding := `{"RootProviderID":"` + pid + `","Entries":[{"ProviderID":"` + pid + `","Source":"managed","RevisionID":"rev-` + pid + `"}],"Reproducible":true,"Warnings":null}`
	return &integrationCandidate{
		rt: &session.BuiltRuntime{
			ProviderID:          pid,
			ProviderBindingJSON: binding,
			RuntimeSnapshotID:   req.RuntimeSnapshotID,
			RecipeModel:         model,
			SessionSvc:          m.sessionSvc,
			AppName:             "norma-balda",
			SessionControl:      m.controls[pid],
		},
	}, nil
}

func (*integrationRuntimeManager) FenceSessionRuntimeBase(string) error               { return nil }
func (*integrationRuntimeManager) CompleteSessionRuntimeRecovery(string, uint64) error { return nil }
func (*integrationRuntimeManager) AdoptPromotedSessionRuntime(string, uint64, session.SessionRuntimeRequest) (session.UnpublishedSessionRuntimeCandidate, bool) {
	return nil, false
}

func TestProviderCommandEndToEndColdEmptySessionFallbackAndRead(t *testing.T) {
	stateProvider, err := baldastate.NewSQLiteProvider(t.Context(), statetest.TempSQLite(t))
	if err != nil {
		t.Fatalf("NewSQLiteProvider: %v", err)
	}
	t.Cleanup(func() { _ = stateProvider.Close() })

	svc := adksession.InMemoryService()
	sessionID := "tg-99-0"
	archiveID := uuid.NewString()
	now := time.Now().UTC()

	// Seed an empty ADK session (e.g., right after /reset or fresh session).
	if _, err := svc.Create(t.Context(), &adksession.CreateRequest{
		AppName: "norma-balda", UserID: "user-1", SessionID: archiveID,
		State: map[string]any{
			chatarchivecmd.EpochStateKey: archiveID,
			"balda_session_id":           sessionID,
		},
	}); err != nil {
		t.Fatalf("Create ADK session: %v", err)
	}

	bindingCodex := `{"RootProviderID":"codex","Entries":[{"ProviderID":"codex","Source":"managed","RevisionID":"rev-codex"}],"Reproducible":true,"Warnings":null}`
	if err := stateProvider.Sessions().Upsert(t.Context(), baldastate.SessionRecord{
		SessionID: sessionID, UserID: "user-1", ChannelType: baldastate.ChannelTypeTelegram,
		AddressKey: "99:0", AddressJSON: `{}`, AgentName: "balda",
		RuntimeSnapshotID: "snap-1", ProviderBindingJSON: bindingCodex,
		ArchiveID: archiveID, RuntimeGeneration: 1,
		EffectiveModel: "codex-default", RuntimeOutcome: string(baldastate.RuntimeOperationOutcomeContextPreserved),
		Status: baldastate.SessionStatusActive,
	}); err != nil {
		t.Fatalf("Upsert session: %v", err)
	}

	archiveStore := stateProvider.ChatArchive()
	seedIntent, err := archiveStore.Begin(t.Context(), chatarchivecmd.Intent{
		Token: "seed-" + archiveID, Kind: chatarchivecmd.KindFresh, At: now,
		Session: chatarchivecmd.Session{
			ID: archiveID, StableID: sessionID, RuntimeID: archiveID,
			Location:    chatarchivecmd.Location{Channel: baldastate.ChannelTypeTelegram, AddressKey: "99:0", Locator: "telegram:99:0"},
			Persistence: chatarchivecmd.PersistenceDurable, BootID: "boot-1", StartedAt: now, ObservedAt: now,
		},
	})
	if err != nil {
		t.Fatalf("archive Begin: %v", err)
	}
	if _, err := archiveStore.Activate(t.Context(), seedIntent.Token, nil); err != nil {
		t.Fatalf("archive Activate: %v", err)
	}

	rtMgr := &integrationRuntimeManager{
		sessionSvc: svc,
		controls: map[string]agentproduct.SessionControl{
			"opencode": wrapIntegrationControl(t, &integrationControl{
				inspectStatus: agentproduct.ControlFailed,
				inspectReason: agentproduct.ReasonBindingMismatch,
				ffStatus:      agentproduct.ContextUnsupported,
			}),
			"broken-acp": wrapIntegrationControl(t, &integrationControl{
				inspectStatus: agentproduct.ControlFailed,
				inspectReason: agentproduct.ReasonPreDispatch,
				ffStatus:      agentproduct.ContextUnsupported,
			}),
			"hosted-ff": wrapIntegrationControl(t, &integrationControl{
				fastForwardSupport: true,
				ffStatus:           agentproduct.ContextSucceeded,
			}),
		},
		models: map[string]string{
			"codex":      "codex-default",
			"opencode":   "opencode-default",
			"broken-acp": "broken-default",
			"hosted-ff":  "hosted-default",
		},
	}

	mgr, err := session.NewManager(session.ManagerParams{
		SessionStore:      stateProvider.Sessions(),
		RuntimeOperations: stateProvider.RuntimeOperations(),
		Archive:           archiveStore,
		RuntimeManager:    rtMgr,
		AgentBuilder:      &integrationBuilder{service: svc},
		WorkingDir:        t.TempDir(),
	})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}

	turnDispatcher := actors.NewTurnDispatcher(zerolog.Nop())
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = turnDispatcher.Shutdown(ctx)
	})

	providerSvc := providerapp.New(turnDispatcher, mgr)
	outbound := &testDispatcher{}
	handler := New(mgr, providerSvc, outbound)
	loc := deliverycmd.Locator{ChannelType: "telegram", AddressKey: "99:0", SessionID: sessionID}

	// 0. /provider broken-acp (ControlFailed + ReasonPreDispatch) must fail closed without mutating session.
	if err := handler.Handle(t.Context(), actorlayer.Envelope{ID: "env-broken"}, commandcmd.Payload{
		Name: "provider", Args: "broken-acp", Access: commandcmd.Access{Owner: true}, Locator: loc,
	}); err != nil {
		t.Fatalf("Handle(/provider broken-acp): %v", err)
	}
	if brokenText := outbound.lastDelivery(t).Text; brokenText != msgUnavailable {
		t.Fatalf("/provider broken-acp response = %q, want %q", brokenText, msgUnavailable)
	}

	// 1. /provider opencode on cold empty session (ControlFailed + ReasonBindingMismatch) must fall back cleanly to context_reset.
	if err := handler.Handle(t.Context(), actorlayer.Envelope{ID: "env-opencode"}, commandcmd.Payload{
		Name: "provider", Args: "opencode", Access: commandcmd.Access{Owner: true}, Locator: loc,
	}); err != nil {
		t.Fatalf("Handle(/provider opencode): %v", err)
	}
	got := outbound.lastDelivery(t).Text
	if !strings.Contains(got, "Provider switched to opencode (default model: opencode-default).") ||
		!strings.Contains(got, "Conversation context was reset in a fresh session epoch.") {
		t.Fatalf("/provider opencode response = %q", got)
	}

	// 2. Bare /provider reads committed opencode state.
	if err := handler.Handle(t.Context(), actorlayer.Envelope{ID: "env-read"}, commandcmd.Payload{
		Name: "provider", Access: commandcmd.Access{Owner: true}, Locator: loc,
	}); err != nil {
		t.Fatalf("Handle(/provider): %v", err)
	}
	if readText := outbound.lastDelivery(t).Text; !strings.Contains(readText, "Provider: opencode.") || !strings.Contains(readText, "context_reset") {
		t.Fatalf("bare /provider response = %q", readText)
	}

	// 3. /provider hosted-ff on empty session preserves epoch.
	if err := handler.Handle(t.Context(), actorlayer.Envelope{ID: "env-hosted"}, commandcmd.Payload{
		Name: "provider", Args: "hosted-ff", Access: commandcmd.Access{Owner: true}, Locator: loc,
	}); err != nil {
		t.Fatalf("Handle(/provider hosted-ff): %v", err)
	}
	if hostedText := outbound.lastDelivery(t).Text; !strings.Contains(hostedText, "Provider switched to hosted-ff (default model: hosted-default).") ||
		!strings.Contains(hostedText, "Conversation context was preserved.") {
		t.Fatalf("/provider hosted-ff response = %q", hostedText)
	}
}
