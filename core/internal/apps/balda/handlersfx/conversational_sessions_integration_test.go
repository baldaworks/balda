//go:build integration

package handlersfx

import (
	"context"
	"errors"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/auth"
	baldatelegram "github.com/baldaworks/balda/core/internal/apps/balda/channel/telegram"
	"github.com/baldaworks/balda/core/internal/apps/balda/chatfx"
	baldasession "github.com/baldaworks/balda/core/internal/apps/balda/session"
	baldastate "github.com/baldaworks/balda/core/internal/apps/balda/state"
	"github.com/baldaworks/balda/core/internal/apps/balda/statetest"
	"github.com/rs/zerolog"
	adksession "google.golang.org/adk/v2/session"
)

type storedIngressBuilder struct{ fakeAgentBuilder }

func (b *storedIngressBuilder) CreateFreshRuntimeSession(ctx context.Context, runtime *baldasession.BuiltRuntime, _, userID, sessionID, _ string, _ baldasession.RuntimeSessionContext) (adksession.Session, error) {
	created, err := runtime.SessionSvc.Create(ctx, &adksession.CreateRequest{AppName: runtime.AppName, UserID: userID, SessionID: sessionID})
	if err != nil {
		return nil, err
	}
	return created.Session, nil
}

func (b *storedIngressBuilder) OpenExistingRuntimeSession(ctx context.Context, runtime *baldasession.BuiltRuntime, _, userID, sessionID, _ string, _ baldasession.RuntimeSessionContext) (adksession.Session, error) {
	opened, err := runtime.SessionSvc.Get(ctx, &adksession.GetRequest{AppName: runtime.AppName, UserID: userID, SessionID: sessionID})
	if err != nil {
		return nil, err
	}
	return opened.Session, nil
}

type storedIngressRuntime struct {
	runtime     *baldasession.BuiltRuntime
	rejectSaved bool
}

func (r *storedIngressRuntime) Runtime(context.Context) (*baldasession.BuiltRuntime, error) {
	return r.runtime, nil
}
func (*storedIngressRuntime) ProviderID() string { return "alpha" }
func (r *storedIngressRuntime) RuntimeForSession(_ context.Context, req baldasession.SessionRuntimeRequest) (*baldasession.BuiltRuntime, error) {
	if r.rejectSaved && req.RuntimeSnapshotID != "" {
		return nil, errors.New("saved MCP configuration unavailable")
	}
	return r.runtime, nil
}

func TestCollaboratorDMRestoresSQLiteSessionAfterRestart(t *testing.T) {
	for _, recoverFresh := range []bool{false, true} {
		name := "preserve saved history"
		if recoverFresh {
			name = "recover failed restore"
		}
		t.Run(name, func(t *testing.T) {
			provider, err := baldastate.NewSQLiteProvider(t.Context(), statetest.TempSQLite(t))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = provider.Close() })
			runtime := &baldasession.BuiltRuntime{AppName: "norma-balda", SessionSvc: provider.RuntimeSessions(), RuntimeSnapshotID: "current-snapshot"}
			workingDir := t.TempDir()
			newManager := func(rejectSaved bool) *baldasession.Manager {
				manager, err := baldasession.NewManager(baldasession.ManagerParams{
					AgentBuilder: &storedIngressBuilder{}, RuntimeManager: &storedIngressRuntime{runtime: runtime, rejectSaved: rejectSaved},
					BaldaProviderID: "alpha", WorkingDir: workingDir, SessionsPersistent: true,
					SessionStore: provider.Sessions(), Logger: zerolog.Nop(),
				})
				if err != nil {
					t.Fatal(err)
				}
				return manager
			}
			locator := baldatelegram.NewLocator(9303, 0)
			if _, err := newManager(false).EnsureSession(t.Context(), baldasession.SessionContext{Locator: locator, UserID: "tg-303"}, "saved collaborator"); err != nil {
				t.Fatal(err)
			}
			old, err := runtime.SessionSvc.Get(t.Context(), &adksession.GetRequest{AppName: runtime.AppName, UserID: "tg-303", SessionID: locator.SessionID})
			if err != nil {
				t.Fatal(err)
			}
			event := adksession.NewEvent(t.Context(), "saved-turn")
			event.Author = "user"
			event.Actions.StateDelta = map[string]any{"saved_value": "keep"}
			if err := runtime.SessionSvc.AppendEvent(t.Context(), old.Session, event); err != nil {
				t.Fatal(err)
			}
			restarted := newManager(recoverFresh)
			harness := newTestHarness(t)
			harness.handler.sessionManager = restarted
			harness.handler.sessionPreparer = chatfx.NewIngressSessionAdapter(restarted)
			harness.handler.collaboratorStore, _ = newTestCollaboratorStore(auth.TelegramSubject(303))
			if err := harness.handler.HandleMessage(t.Context(), baldatelegram.MessageContext{Locator: locator, ChatID: 9303, MessageID: 10, UserID: 303, Text: "continue", IsDM: true}); err != nil {
				t.Fatal(err)
			}
			turns := 0
			for _, envelope := range harness.dispatcher.commands {
				if envelope.Namespace == "human.inbound" {
					turns++
					if envelope.To.Key != locator.SessionID {
						t.Fatalf("session lane = %q", envelope.To.Key)
					}
				}
			}
			if turns != 1 {
				t.Fatalf("published turns = %d, want 1", turns)
			}
			opened, err := runtime.SessionSvc.Get(t.Context(), &adksession.GetRequest{AppName: runtime.AppName, UserID: "tg-303", SessionID: locator.SessionID})
			if err != nil {
				t.Fatal(err)
			}
			wantEvents := 1
			if recoverFresh {
				wantEvents = 0
			}
			if got := opened.Session.Events().Len(); got != wantEvents {
				t.Fatalf("history events = %d, want %d", got, wantEvents)
			}
			if !recoverFresh {
				if got, err := opened.Session.State().Get("saved_value"); err != nil || got != "keep" {
					t.Fatalf("saved state = %v, %v", got, err)
				}
			}
		})
	}
}
