package agent

import (
	"context"
	"iter"
	"testing"

	adkagent "google.golang.org/adk/v2/agent"
	adkrunner "google.golang.org/adk/v2/runner"
	adksession "google.golang.org/adk/v2/session"
	"google.golang.org/genai"
)

func visibleContentText(content *genai.Content) string {
	return extractGoalPromptText(content)
}

func mustNewGoalTestAgent(
	t *testing.T,
	name string,
	run func(adkagent.InvocationContext) iter.Seq2[*adksession.Event, error],
) adkagent.Agent {
	t.Helper()

	ag, err := adkagent.New(adkagent.Config{
		Name:        name,
		Description: name + " test agent",
		Run:         run,
	})
	if err != nil {
		t.Fatalf("agent.New() error = %v", err)
	}
	return ag
}

func runGoalAgentOnce(
	t *testing.T,
	r *adkrunner.Runner,
	userID string,
	sessionID string,
	prompt string,
) string {
	t.Helper()

	var out string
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
		text := visibleContentText(ev.Content)
		if text != "" {
			out = text
		}
	}
	return out
}

func goalTestTextEvent(invocationID string, text string) *adksession.Event {
	ev := adksession.NewEvent(context.Background(), invocationID)
	ev.Content = genai.NewContentFromText(text, genai.RoleModel)
	return ev
}

func newGoalWorkflowTestSessions(
	t *testing.T,
	ctx context.Context,
	sessionService adksession.Service,
	appName string,
) (rootSessionID string, workerSessionID string, validatorSessionID string) {
	t.Helper()

	rootSessionID = "goal-root"
	workerSessionID = "goal-worker"
	validatorSessionID = "goal-validator"
	for _, sessionID := range []string{rootSessionID, workerSessionID, validatorSessionID} {
		if _, err := sessionService.Create(ctx, &adksession.CreateRequest{
			AppName:   appName,
			UserID:    "tg-101",
			SessionID: sessionID,
		}); err != nil {
			t.Fatalf("session.Create(%q) error = %v", sessionID, err)
		}
	}
	return rootSessionID, workerSessionID, validatorSessionID
}
