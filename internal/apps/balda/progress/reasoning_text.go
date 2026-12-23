package progress

import (
	"strings"

	adksession "google.golang.org/adk/v2/session"
)

// ReasoningText returns thought-part text and whether the event carried any thought parts.
func ReasoningText(ev *adksession.Event) (string, bool) {
	if ev == nil || ev.Content == nil {
		return "", false
	}
	var parts []string
	hasThought := false
	for _, part := range ev.Content.Parts {
		if part == nil || !part.Thought {
			continue
		}
		hasThought = true
		if strings.TrimSpace(part.Text) != "" {
			parts = append(parts, strings.TrimSpace(part.Text))
		}
	}
	return strings.TrimSpace(strings.Join(parts, "\n\n")), hasThought
}

// ReasoningMessageID returns the ACP message id attached to a thought chunk, if any.
func ReasoningMessageID(ev *adksession.Event) string {
	if ev == nil || ev.CustomMetadata == nil {
		return ""
	}
	id, ok := ev.CustomMetadata["acp_message_id"].(string)
	if !ok {
		return ""
	}
	return strings.TrimSpace(id)
}

// ReasoningDelta returns raw thought-part text from one event without trimming
// token boundaries.
func ReasoningDelta(ev *adksession.Event) (string, bool) {
	if ev == nil || ev.Content == nil {
		return "", false
	}
	var b strings.Builder
	hasThought := false
	for _, part := range ev.Content.Parts {
		if part == nil || !part.Thought {
			continue
		}
		hasThought = true
		if part.Text != "" {
			b.WriteString(part.Text)
		}
	}
	return b.String(), hasThought
}

// ReasoningAccumulator builds the cumulative reasoning text for a turn so
// replace-only transports such as Telegram message drafts can render it.
type ReasoningAccumulator struct {
	text      strings.Builder
	messageID string
}

// Update incorporates the thought content of ev and returns the cumulative
// reasoning text. A new ACP message id starts a new reasoning block. Partial
// events append their delta; complete events replace the current block.
func (a *ReasoningAccumulator) Update(ev *adksession.Event) (string, bool) {
	if a == nil {
		return "", false
	}
	chunk, hasThought := ReasoningDelta(ev)
	if !hasThought {
		return "", false
	}
	if messageID := ReasoningMessageID(ev); messageID != "" && messageID != a.messageID {
		a.text.Reset()
		a.messageID = messageID
	}
	if ev.Partial {
		a.text.WriteString(chunk)
	} else if chunk != "" {
		a.text.Reset()
		a.text.WriteString(chunk)
	}
	return strings.TrimSpace(a.text.String()), true
}
