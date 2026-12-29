//go:build unit || (!integration && !e2e)

package sessionturnapp

import (
	"context"
	"iter"
	"slices"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/automode"
	"github.com/rs/zerolog"
	adkagent "google.golang.org/adk/v2/agent"
	adksession "google.golang.org/adk/v2/session"
	"google.golang.org/genai"
)

func TestExecuteEmitsCumulativeReasoningProgress(t *testing.T) {
	thought := func(ic adkagent.InvocationContext, messageID, text string) *adksession.Event {
		ev := adksession.NewEvent(ic, ic.InvocationID())
		ev.Partial = true
		ev.Content = &genai.Content{
			Role:  genai.RoleModel,
			Parts: []*genai.Part{{Text: text, Thought: true}},
		}
		ev.CustomMetadata = map[string]any{"acp_message_id": messageID}
		return ev
	}
	ag, err := adkagent.New(adkagent.Config{Name: "reasoning", Run: func(ic adkagent.InvocationContext) iter.Seq2[*adksession.Event, error] {
		return func(yield func(*adksession.Event, error) bool) {
			for _, ev := range []*adksession.Event{
				thought(ic, "reason-1", "think "),
				thought(ic, "reason-1", "more"),
				thought(ic, "reason-2", "next"),
			} {
				if !yield(ev, nil) {
					return
				}
			}
			done := adksession.NewEvent(ic, ic.InvocationID())
			done.TurnComplete = true
			done.Content = genai.NewContentFromText("answer", genai.RoleModel)
			yield(done, nil)
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	runner, agentSessionID := newCaptureTestRunnerForAgent(t, ag)
	service := NewTurnExecutionServiceWithJobEventsAndCapture(nil, nil, nil, zerolog.Nop(), automode.DefaultMaxTurns, nil)
	var got []string
	emitter := drainProgressFunc(func(_ context.Context, update SessionProgressUpdate) (SessionProgressResult, error) {
		if update.HasThoughtUpdate {
			got = append(got, update.ReasoningText)
		}
		return SessionProgressResult{}, nil
	})
	err = service.Execute(t.Context(), ExecutionRequest{
		Text:            "test",
		Runner:          runner,
		AgentSessionID:  agentSessionID,
		SessionID:       "reasoning",
		UserID:          "tg-101",
		ProgressEmitter: emitter,
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"think", "think more", "next"}
	if !slices.Equal(got, want) {
		t.Fatalf("reasoning progress = %v, want %v", got, want)
	}
}
