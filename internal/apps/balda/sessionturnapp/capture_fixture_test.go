package sessionturnapp

import (
	"context"
	"iter"
	"testing"

	"github.com/baldaworks/go-actorlayer"
	actortransport "github.com/baldaworks/go-actorlayer/transport"
	adkagent "google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/runner"
	adksession "google.golang.org/adk/v2/session"
)

type captureHook struct {
	turns []CompletedTurn
	err   error
}

type recordingScheduleProgress struct{ calls int }

func (p *recordingScheduleProgress) HandleNonTerminal(context.Context, SessionProgressUpdate) (SessionProgressResult, error) {
	p.calls++
	return SessionProgressResult{}, nil
}

type captureDispatcher struct {
	envelopes []actorlayer.Envelope
}

func (d *captureDispatcher) Dispatch(_ context.Context, envelope actorlayer.Envelope) (*actortransport.DispatchReceipt, error) {
	d.envelopes = append(d.envelopes, envelope)
	return &actortransport.DispatchReceipt{}, nil
}

func (h *captureHook) CaptureCompletedTurn(_ context.Context, turn CompletedTurn) error {
	h.turns = append(h.turns, turn)
	return h.err
}

func newCaptureTestRunner(t *testing.T, eventsFn func(string) []*adksession.Event) (*runner.Runner, string) {
	t.Helper()
	ag, err := adkagent.New(adkagent.Config{
		Name:        "session-memory-capture-test",
		Description: "scripted session-memory capture test agent",
		Run: func(ctx adkagent.InvocationContext) iter.Seq2[*adksession.Event, error] {
			return func(yield func(*adksession.Event, error) bool) {
				for _, event := range eventsFn(ctx.InvocationID()) {
					if !yield(event, nil) {
						return
					}
				}
			}
		},
	})
	if err != nil {
		t.Fatalf("agent.New() error = %v", err)
	}
	return newCaptureTestRunnerForAgent(t, ag)
}

func newCaptureTestRunnerForAgent(t *testing.T, ag adkagent.Agent) (*runner.Runner, string) {
	t.Helper()
	service := adksession.InMemoryService()
	adkRunner, err := runner.New(runner.Config{
		AppName:        "session-memory-capture-test",
		Agent:          ag,
		SessionService: service,
	})
	if err != nil {
		t.Fatalf("runner.New() error = %v", err)
	}
	session, err := service.Create(context.Background(), &adksession.CreateRequest{
		AppName: "session-memory-capture-test",
		UserID:  "tg-101",
	})
	if err != nil {
		t.Fatalf("session.Create() error = %v", err)
	}
	return adkRunner, session.Session.ID()
}
