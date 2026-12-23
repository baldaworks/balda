package session

import (
	"context"
	"errors"
	"strings"

	"github.com/baldaworks/runtime/v2/agentproduct"
	adksession "google.golang.org/adk/v2/session"
	"google.golang.org/genai"
)

// ErrProviderContextUnavailable reports that incumbent visible history could
// not be read or packaged safely for fast-forward.
var ErrProviderContextUnavailable = errors.New("provider context unavailable")

// buildPortableContextPackage reads the exact incumbent ADK session and
// constructs a bounded portable visible-context package. It returns
// hasContext=false with nil error when the session has no visible messages.
func buildPortableContextPackage(ctx context.Context, identity RuntimeSessionIdentity) (agentproduct.ContextPackage, bool, error) {
	if identity.SessionService == nil || strings.TrimSpace(identity.AppName) == "" ||
		strings.TrimSpace(identity.UserID) == "" || strings.TrimSpace(identity.SessionID) == "" {
		return agentproduct.ContextPackage{}, false, ErrProviderContextUnavailable
	}
	resp, err := identity.SessionService.Get(ctx, &adksession.GetRequest{
		AppName:   identity.AppName,
		UserID:    identity.UserID,
		SessionID: identity.SessionID,
	})
	if err != nil || resp == nil || resp.Session == nil {
		return agentproduct.ContextPackage{}, false, ErrProviderContextUnavailable
	}
	return packageVisibleSessionEvents(resp.Session.Events())
}

func packageVisibleSessionEvents(events adksession.Events) (agentproduct.ContextPackage, bool, error) {
	if events == nil || events.Len() == 0 {
		return agentproduct.ContextPackage{}, false, nil
	}
	extracted := make([]agentproduct.ContextMessage, 0, events.Len())
	for event := range events.All() {
		msg, ok := visibleContextMessage(event)
		if !ok {
			continue
		}
		if len(msg.Text) > agentproduct.MaxContextMessageBytes {
			return agentproduct.ContextPackage{}, false, agentproduct.ErrInvalidContextPackage
		}
		extracted = append(extracted, msg)
	}
	if len(extracted) == 0 {
		return agentproduct.ContextPackage{}, false, nil
	}
	bounded := boundPortableContextMessages(extracted)
	pkg, err := agentproduct.NewContextPackage(bounded)
	if err != nil {
		return agentproduct.ContextPackage{}, false, err
	}
	return pkg, true, nil
}

func visibleContextMessage(event *adksession.Event) (agentproduct.ContextMessage, bool) {
	if event == nil || event.Partial || event.Content == nil {
		return agentproduct.ContextMessage{}, false
	}
	role, ok := portableContextRole(event.Content.Role)
	if !ok {
		return agentproduct.ContextMessage{}, false
	}
	parts := make([]string, 0, len(event.Content.Parts))
	for _, part := range event.Content.Parts {
		if !isVisibleTextPart(part) {
			continue
		}
		text := strings.TrimSpace(part.Text)
		if text != "" {
			parts = append(parts, text)
		}
	}
	if len(parts) == 0 {
		return agentproduct.ContextMessage{}, false
	}
	return agentproduct.ContextMessage{
		Role: role,
		Text: strings.Join(parts, "\n"),
	}, true
}

func portableContextRole(role string) (agentproduct.ContextRole, bool) {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case "user":
		return agentproduct.ContextRoleUser, true
	case "model", "assistant":
		return agentproduct.ContextRoleAssistant, true
	default:
		return "", false
	}
}

func isVisibleTextPart(part *genai.Part) bool {
	if part == nil || part.Thought {
		return false
	}
	if part.FunctionCall != nil || part.FunctionResponse != nil ||
		part.ExecutableCode != nil || part.CodeExecutionResult != nil ||
		part.InlineData != nil || part.FileData != nil {
		return false
	}
	return strings.TrimSpace(part.Text) != ""
}

// boundPortableContextMessages retains the most recent suffix of visible
// messages that fits within agentproduct.MaxContextMessages and MaxContextBytes.
func boundPortableContextMessages(messages []agentproduct.ContextMessage) []agentproduct.ContextMessage {
	if len(messages) == 0 {
		return nil
	}
	start := len(messages)
	totalBytes := 0
	for i := len(messages) - 1; i >= 0; i-- {
		if len(messages)-i > agentproduct.MaxContextMessages {
			break
		}
		if totalBytes+len(messages[i].Text) > agentproduct.MaxContextBytes {
			break
		}
		totalBytes += len(messages[i].Text)
		start = i
	}
	return messages[start:]
}
