//go:build unit || (!integration && !e2e)

package progress

import (
	"context"
	"testing"

	adksession "google.golang.org/adk/v2/session"
	"google.golang.org/genai"
)

func reasoningEvent(id, text string, partial bool) *adksession.Event {
	ev := adksession.NewEvent(context.Background(), "inv")
	ev.Partial = partial
	ev.Content = &genai.Content{
		Role:  genai.RoleModel,
		Parts: []*genai.Part{{Text: text, Thought: true}},
	}
	if id != "" {
		ev.CustomMetadata = map[string]any{"acp_message_id": id}
	}
	return ev
}

func TestReasoningAccumulatorAppendsPartialChunks(t *testing.T) {
	var acc ReasoningAccumulator
	first, ok := acc.Update(reasoningEvent("reason-1", "think ", true))
	if !ok || first != "think" {
		t.Fatalf("first update = %q, %v; want %q, true", first, ok, "think")
	}
	second, ok := acc.Update(reasoningEvent("reason-1", "more", true))
	if !ok || second != "think more" {
		t.Fatalf("second update = %q, %v; want %q, true", second, ok, "think more")
	}
}

func TestReasoningAccumulatorResetsOnNewMessageID(t *testing.T) {
	var acc ReasoningAccumulator
	if got, ok := acc.Update(reasoningEvent("reason-1", "first", true)); !ok || got != "first" {
		t.Fatalf("first update = %q, %v; want %q, true", got, ok, "first")
	}
	if got, ok := acc.Update(reasoningEvent("reason-2", "second", true)); !ok || got != "second" {
		t.Fatalf("new message update = %q, %v; want %q, true", got, ok, "second")
	}
}

func TestReasoningAccumulatorReplacesOnCompleteEvent(t *testing.T) {
	var acc ReasoningAccumulator
	if got, _ := acc.Update(reasoningEvent("reason-1", "part", true)); got != "part" {
		t.Fatalf("partial update = %q, want %q", got, "part")
	}
	if got, ok := acc.Update(reasoningEvent("reason-1", "part complete", false)); !ok || got != "part complete" {
		t.Fatalf("complete update = %q, %v; want %q, true", got, ok, "part complete")
	}
}

func TestReasoningAccumulatorAccumulatesWithoutMessageID(t *testing.T) {
	var acc ReasoningAccumulator
	if got, _ := acc.Update(reasoningEvent("", "a", true)); got != "a" {
		t.Fatalf("first update = %q, want %q", got, "a")
	}
	if got, _ := acc.Update(reasoningEvent("", "b", true)); got != "ab" {
		t.Fatalf("second update = %q, want %q", got, "ab")
	}
}
