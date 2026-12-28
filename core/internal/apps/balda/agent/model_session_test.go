//go:build unit || (!integration && !e2e)

package agent

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/chatarchivecmd"
	"github.com/baldaworks/runtime/v2/agentproduct"
	acpagent "github.com/metalagman/go-adk-acpagent/v3"
	"google.golang.org/adk/v2/session"
	"google.golang.org/genai"
)

type eventCountControl struct {
	*productTestControl
	count int
}

func (c *eventCountControl) Inspect(_ context.Context, sess session.Session) agentproduct.SessionControlSnapshot {
	c.count = sess.Events().Len()
	return agentproduct.SessionControlSnapshot{Status: agentproduct.ControlReady}
}

func TestModelSessionViewOnlyHidesArchiveReadiness(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*session.Event)
	}{
		{"activation only", nil},
		{"turn", func(e *session.Event) { e.Content = genai.NewContentFromText("hello", genai.RoleUser) }},
		{"error", func(e *session.Event) { e.ErrorMessage = "provider error" }},
		{"unknown author", func(e *session.Event) { e.Author = "user" }},
		{"unknown delta", func(e *session.Event) { e.Actions.StateDelta["other"] = "x" }},
		{"wrong token", func(e *session.Event) { e.InvocationID = "other" }},
		{"wrong epoch", func(e *session.Event) { e.Actions.StateDelta[chatarchivecmd.EpochStateKey] = "other" }},
		{"unreadable binding", func(e *session.Event) { e.Actions.StateDelta[chatarchivecmd.BindingStateKey] = "invalid" }},
		{"other session", func(e *session.Event) {
			e.Actions.StateDelta[chatarchivecmd.BindingStateKey] = `{"SessionID":"other","UserID":"user","ArchiveID":"epoch"}`
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := session.InMemoryService()
			created, err := svc.Create(t.Context(), &session.CreateRequest{AppName: "app", SessionID: "chat", UserID: "user", State: map[string]any{BaldaSessionIDStateKey: "chat"}})
			if err != nil {
				t.Fatal(err)
			}
			for i, token := range []string{"initial", "restore"} {
				e := session.NewEvent(t.Context(), token)
				e.Author = chatarchivecmd.ReadyStateAuthor
				e.Actions.StateDelta = map[string]any{chatarchivecmd.ReadyStateKey: token, chatarchivecmd.EpochStateKey: "epoch", chatarchivecmd.BindingStateKey: `{"SessionID":"chat","UserID":"user","ArchiveID":"epoch"}`}
				if i == 0 && tc.mutate != nil {
					tc.mutate(e)
				}
				if err := svc.AppendEvent(t.Context(), created.Session, e); err != nil {
					t.Fatal(err)
				}
			}
			control := &eventCountControl{productTestControl: &productTestControl{}, count: -1}
			runtime := &BuiltRuntime{SessionSvc: svc, SessionControl: control, AppName: "app"}
			identity := SessionIdentity{AppName: "app", UserID: "user", SessionID: "chat", SessionService: svc}
			runtime.InspectSessionControl(t.Context(), identity)
			if control.count != 2 {
				t.Fatal("local model control lost archive events")
			}
			product := testSSHProduct(t, func(context.Context) (string, error) { return remoteTestDir, nil }, func(context.Context, string, time.Duration, func(acpagent.DialFunc) acpagent.DialFunc, string) (*RuntimeProduct, error) {
				return &RuntimeProduct{Control: control}, nil
			})
			control.count = -1
			runtime.SessionControl = product.Control
			runtime.InspectSessionControl(t.Context(), identity)
			want := 2
			if tc.mutate == nil {
				want = 0
			}
			if control.count != want || created.Session.Events().Len() != 2 {
				t.Fatalf("control saw %d, want %d, stored %d", control.count, want, created.Session.Events().Len())
			}
		})
	}
}

type brokenBranchState struct{ session.State }

func (s brokenBranchState) Get(key string) (any, error) {
	if key == BaldaSessionBranchStateKey {
		return nil, errors.New("storage failed")
	}
	return s.State.Get(key)
}

type brokenBranchSession struct{ session.Session }

func (s brokenBranchSession) State() session.State { return brokenBranchState{s.Session.State()} }

func TestSSHBranchReadFailureBlocksControl(t *testing.T) {
	_, sess := sshTestSession(t)
	p := testSSHProduct(t, func(context.Context) (string, error) {
		t.Fatal("accessed SSH despite unknown project state")
		return "", nil
	}, func(context.Context, string, time.Duration, func(acpagent.DialFunc) acpagent.DialFunc, string) (*RuntimeProduct, error) {
		return nil, ErrSSHWorkspace
	})
	if snap := p.Control.Inspect(t.Context(), brokenBranchSession{sess}); snap.Status != agentproduct.ControlFailed {
		t.Fatalf("snapshot = %+v", snap)
	}
}
