//go:build integration

package agent

import (
	"context"
	"iter"
	"strings"
	"testing"

	baldastate "github.com/baldaworks/balda/core/internal/apps/balda/state"
	"github.com/baldaworks/balda/core/internal/apps/balda/statetest"
	adkagent "google.golang.org/adk/v2/agent"
	adkrunner "google.golang.org/adk/v2/runner"
	adksession "google.golang.org/adk/v2/session"
	"google.golang.org/genai"
)

const goalTestSecondOutput = "second output"

func TestWrapGoalPromptAgentSavesLatestOutputOnlyOnFinalNonPartialEvent(t *testing.T) {
	t.Parallel()

	base := mustNewGoalTestAgent(t, "worker", func(ctx adkagent.InvocationContext) iter.Seq2[*adksession.Event, error] {
		return func(yield func(*adksession.Event, error) bool) {
			yield(goalTestTextEvent(ctx.InvocationID(), "first output"), nil)
			yield(goalTestTextEvent(ctx.InvocationID(), "second output"), nil)
		}
	})
	wrapped, err := wrapGoalPromptAgent(base, goalPromptAgentConfig{
		Name:        goalWorkerName,
		Description: "Goal worker agent",
		OutputKey:   goalWorkerOutputStateKey,
		BuildPrompt: func(ctx adkagent.InvocationContext) (string, error) {
			return extractGoalPromptText(ctx.UserContent()), nil
		},
	})
	if err != nil {
		t.Fatalf("wrapGoalPromptAgent() error = %v", err)
	}

	sessionService := newGoalSQLiteSessionService(t)
	r, err := adkrunner.New(adkrunner.Config{
		AppName:        "goal-wrapper-terminal-output-test",
		Agent:          wrapped,
		SessionService: sessionService,
	})
	if err != nil {
		t.Fatalf("runner.New() error = %v", err)
	}
	created, err := sessionService.Create(context.Background(), &adksession.CreateRequest{
		AppName: "goal-wrapper-terminal-output-test",
		UserID:  "tg-101",
	})
	if err != nil {
		t.Fatalf("session.Create() error = %v", err)
	}

	events := runGoalAgentEvents(t, r, "tg-101", created.Session.ID(), "Goal:\ntest")
	if len(events) != 2 {
		t.Fatalf("len(events) = %d, want 2", len(events))
	}
	if got := visibleContentText(events[0].Content); got != "first output" {
		t.Fatalf("events[0] text = %q, want %q", got, "first output")
	}
	if _, ok := events[0].Actions.StateDelta[goalWorkerOutputStateKey]; ok {
		t.Fatalf("events[0] StateDelta unexpectedly contains %q", goalWorkerOutputStateKey)
	}
	if got := visibleContentText(events[1].Content); got != goalTestSecondOutput {
		t.Fatalf("events[1] text = %q, want %q", got, goalTestSecondOutput)
	}
	if got := events[1].Actions.StateDelta[goalWorkerOutputStateKey]; got != goalTestSecondOutput {
		t.Fatalf("events[1] StateDelta[%q] = %#v, want %q", goalWorkerOutputStateKey, got, goalTestSecondOutput)
	}

	saved, err := sessionService.Get(context.Background(), &adksession.GetRequest{
		AppName:   "goal-wrapper-terminal-output-test",
		UserID:    "tg-101",
		SessionID: created.Session.ID(),
	})
	if err != nil {
		t.Fatalf("session.Get() error = %v", err)
	}
	gotState, err := saved.Session.State().Get(goalWorkerOutputStateKey)
	if err != nil {
		t.Fatalf("session.State().Get(%q) error = %v", goalWorkerOutputStateKey, err)
	}
	if gotState != goalTestSecondOutput {
		t.Fatalf("session state %q = %#v, want %q", goalWorkerOutputStateKey, gotState, goalTestSecondOutput)
	}
}

func TestWrapGoalPromptAgentCarriesPartialVisibleOutputIntoFinalNonPartialEvent(t *testing.T) {
	t.Parallel()

	base := mustNewGoalTestAgent(t, "worker", func(ctx adkagent.InvocationContext) iter.Seq2[*adksession.Event, error] {
		return func(yield func(*adksession.Event, error) bool) {
			yield(goalTestPartialTextEvent(ctx.InvocationID(), "worker summary"), nil)
			yield(goalTestEmptyEvent(ctx.InvocationID()), nil)
		}
	})
	wrapped, err := wrapGoalPromptAgent(base, goalPromptAgentConfig{
		Name:        goalWorkerName,
		Description: "Goal worker agent",
		OutputKey:   goalWorkerOutputStateKey,
		BuildPrompt: func(ctx adkagent.InvocationContext) (string, error) {
			return extractGoalPromptText(ctx.UserContent()), nil
		},
	})
	if err != nil {
		t.Fatalf("wrapGoalPromptAgent() error = %v", err)
	}

	sessionService := newGoalSQLiteSessionService(t)
	r, err := adkrunner.New(adkrunner.Config{
		AppName:        "goal-wrapper-partial-output-test",
		Agent:          wrapped,
		SessionService: sessionService,
	})
	if err != nil {
		t.Fatalf("runner.New() error = %v", err)
	}
	created, err := sessionService.Create(context.Background(), &adksession.CreateRequest{
		AppName: "goal-wrapper-partial-output-test",
		UserID:  "tg-101",
	})
	if err != nil {
		t.Fatalf("session.Create() error = %v", err)
	}

	events := runGoalAgentEvents(t, r, "tg-101", created.Session.ID(), "Goal:\ntest")
	if len(events) != 2 {
		t.Fatalf("len(events) = %d, want 2", len(events))
	}
	if !events[0].Partial {
		t.Fatalf("events[0].Partial = false, want true")
	}
	if _, ok := events[0].Actions.StateDelta[goalWorkerOutputStateKey]; ok {
		t.Fatalf("events[0] StateDelta unexpectedly contains %q", goalWorkerOutputStateKey)
	}
	if events[1].Partial {
		t.Fatalf("events[1].Partial = true, want false")
	}
	if got := events[1].Actions.StateDelta[goalWorkerOutputStateKey]; got != "worker summary" {
		t.Fatalf("events[1] StateDelta[%q] = %#v, want %q", goalWorkerOutputStateKey, got, "worker summary")
	}
}

func TestBuildGoalWorkflowCarriesWorkerOutputFromPartialEventIntoValidator(t *testing.T) {
	t.Parallel()

	var prompts []string
	base := mustNewGoalTestAgent(t, "shared", func(ctx adkagent.InvocationContext) iter.Seq2[*adksession.Event, error] {
		return func(yield func(*adksession.Event, error) bool) {
			prompt := visibleContentText(ctx.UserContent())
			prompts = append(prompts, prompt)
			switch {
			case strings.Contains(prompt, "You are the goal validator agent."):
				yield(goalTestTextEvent(ctx.InvocationID(), "verdict: pass\nvalidated"), nil)
			default:
				yield(goalTestPartialTextEvent(ctx.InvocationID(), "worker summary"), nil)
				yield(goalTestEmptyEvent(ctx.InvocationID()), nil)
			}
		}
	})
	ctx := context.Background()
	appName := "goal-shared-runtime-partial-test"
	sessionService := newGoalSQLiteSessionService(t)
	rootSessionID, workerSessionID, validatorSessionID := newGoalWorkflowTestSessions(t, ctx, sessionService, appName)
	workflow, err := (&Builder{}).BuildGoalWorkflow(context.Background(), GoalBuildConfig{
		BaseAgent:          base,
		ProviderID:         "shared-provider",
		SessionID:          "goal-session",
		WorkerSessionID:    workerSessionID,
		ValidatorSessionID: validatorSessionID,
		WorkspaceDir:       t.TempDir(),
		MaxIterations:      1,
		AppName:            appName,
		SessionService:     sessionService,
	})
	if err != nil {
		t.Fatalf("BuildGoalWorkflow() error = %v", err)
	}

	r, err := adkrunner.New(adkrunner.Config{
		AppName:        appName,
		Agent:          workflow,
		SessionService: sessionService,
	})
	if err != nil {
		t.Fatalf("runner.New() error = %v", err)
	}

	got := runGoalAgentOnce(t, r, "tg-101", rootSessionID, "Goal:\nship release")
	if got != "verdict: pass\nvalidated" {
		t.Fatalf("runGoalAgentOnce() = %q, want validator result", got)
	}
	if len(prompts) != 2 {
		t.Fatalf("base agent runs = %d, want 2", len(prompts))
	}
	if !strings.Contains(prompts[1], "Worker result:\nworker summary") {
		t.Fatalf("validator prompt = %q, want worker output from partial worker event", prompts[1])
	}
}

func runGoalAgentEvents(
	t *testing.T,
	r *adkrunner.Runner,
	userID string,
	sessionID string,
	prompt string,
) []*adksession.Event {
	t.Helper()

	var events []*adksession.Event
	for ev, err := range r.Run(
		context.Background(),
		userID,
		sessionID,
		genai.NewContentFromText(prompt, genai.RoleUser),
		adkagent.RunConfig{},
	) {
		if err != nil {
			t.Fatalf("runner.Run() error = %v", err)
		}
		if ev != nil {
			events = append(events, ev)
		}
	}
	return events
}

func goalTestPartialTextEvent(invocationID string, text string) *adksession.Event {
	ev := goalTestTextEvent(invocationID, text)
	ev.Partial = true
	return ev
}

func goalTestEmptyEvent(invocationID string) *adksession.Event {
	return adksession.NewEvent(context.Background(), invocationID)
}

func newGoalSQLiteSessionService(t *testing.T) adksession.Service {
	t.Helper()

	provider, err := baldastate.NewSQLiteProvider(context.Background(), statetest.TempSQLite(t))
	if err != nil {
		t.Fatalf("NewSQLiteProvider() error = %v", err)
	}
	t.Cleanup(func() { _ = provider.Close() })
	return provider.RuntimeSessions()
}
