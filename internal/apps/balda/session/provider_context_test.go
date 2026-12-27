//go:build unit || (!integration && !e2e)

package session

import (
	"errors"
	"strings"
	"testing"

	"github.com/baldaworks/runtime/v2/agentproduct"
	adksession "google.golang.org/adk/v2/session"
	"google.golang.org/genai"
)

func TestBuildPortableContextPackageFiltersNonVisibleContent(t *testing.T) {
	svc := adksession.InMemoryService()
	created, err := svc.Create(t.Context(), &adksession.CreateRequest{
		AppName: "balda", UserID: "user-1", SessionID: "sess-1",
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	appendEvent := func(ev *adksession.Event) {
		t.Helper()
		if err := svc.AppendEvent(t.Context(), created.Session, ev); err != nil {
			t.Fatalf("AppendEvent: %v", err)
		}
	}

	// Empty-content event is ignored.
	appendEvent(adksession.NewEvent(t.Context(), "inv-empty"))

	// Visible user message.
	evUser := adksession.NewEvent(t.Context(), "inv-1")
	evUser.Author = "user"
	evUser.Content = &genai.Content{
		Role: "user",
		Parts: []*genai.Part{
			{Text: "hello world"},
			{Text: "hidden thought secret-token", Thought: true},
		},
	}
	appendEvent(evUser)

	// Tool call / function response / system event must be excluded.
	evTool := adksession.NewEvent(t.Context(), "inv-1")
	evTool.Author = "agent"
	evTool.Content = &genai.Content{
		Role: "model",
		Parts: []*genai.Part{
			{FunctionCall: &genai.FunctionCall{Name: "read_secret", Args: map[string]any{"api_key": "sk-secret"}}},
			{FunctionResponse: &genai.FunctionResponse{Name: "read_secret", Response: map[string]any{"value": "sk-secret"}}},
			{InlineData: &genai.Blob{MIMEType: "application/octet-stream", Data: []byte("raw-binary-secret")}},
			{Text: "visible assistant answer"},
		},
	}
	appendEvent(evTool)

	// Partial event must be excluded.
	evPartial := adksession.NewEvent(t.Context(), "inv-1")
	evPartial.Author = "agent"
	evPartial.Partial = true
	evPartial.Content = &genai.Content{
		Role:  "model",
		Parts: []*genai.Part{{Text: "partial chunk"}},
	}
	appendEvent(evPartial)

	// System role event must be excluded.
	evSystem := adksession.NewEvent(t.Context(), "inv-1")
	evSystem.Author = "system"
	evSystem.Content = &genai.Content{
		Role:  "system",
		Parts: []*genai.Part{{Text: "system prompt secret"}},
	}
	appendEvent(evSystem)

	pkg, hasContext, err := buildPortableContextPackage(t.Context(), RuntimeSessionIdentity{
		SessionService: svc, AppName: "balda", UserID: "user-1", SessionID: "sess-1",
	})
	if err != nil || !hasContext {
		t.Fatalf("buildPortableContextPackage() = %v, %t, %v", pkg, hasContext, err)
	}
	got := pkg.Messages()
	if len(got) != 2 {
		t.Fatalf("Messages() len = %d, want 2 (%+v)", len(got), got)
	}
	if got[0].Role != agentproduct.ContextRoleUser || got[0].Text != "hello world" {
		t.Fatalf("Messages()[0] = %+v, want user/hello world", got[0])
	}
	if got[1].Role != agentproduct.ContextRoleAssistant || got[1].Text != "visible assistant answer" {
		t.Fatalf("Messages()[1] = %+v, want assistant/visible assistant answer", got[1])
	}
	for _, m := range got {
		if strings.Contains(m.Text, "secret") || strings.Contains(m.Text, "partial") {
			t.Fatalf("leaked excluded content in %+v", m)
		}
	}
}

func TestBuildPortableContextPackageBoundsAndErrors(t *testing.T) {
	if _, _, err := buildPortableContextPackage(t.Context(), RuntimeSessionIdentity{}); !errors.Is(err, ErrProviderContextUnavailable) {
		t.Fatalf("empty identity error = %v, want ErrProviderContextUnavailable", err)
	}

	svc := adksession.InMemoryService()
	if _, err := svc.Create(t.Context(), &adksession.CreateRequest{
		AppName: "balda", UserID: "user-1", SessionID: "sess-empty",
	}); err != nil {
		t.Fatalf("Create empty: %v", err)
	}
	if _, hasContext, err := buildPortableContextPackage(t.Context(), RuntimeSessionIdentity{
		SessionService: svc, AppName: "balda", UserID: "user-1", SessionID: "sess-empty",
	}); err != nil || hasContext {
		t.Fatalf("empty session = hasContext:%t err:%v, want false/nil", hasContext, err)
	}

	created, err := svc.Create(t.Context(), &adksession.CreateRequest{
		AppName: "balda", UserID: "user-1", SessionID: "sess-oversized",
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	evBig := adksession.NewEvent(t.Context(), "inv-big")
	evBig.Author = "user"
	evBig.Content = &genai.Content{
		Role:  "user",
		Parts: []*genai.Part{{Text: strings.Repeat("x", agentproduct.MaxContextMessageBytes+1)}},
	}
	if err := svc.AppendEvent(t.Context(), created.Session, evBig); err != nil {
		t.Fatalf("AppendEvent: %v", err)
	}
	if _, _, err := buildPortableContextPackage(t.Context(), RuntimeSessionIdentity{
		SessionService: svc, AppName: "balda", UserID: "user-1", SessionID: "sess-oversized",
	}); !errors.Is(err, agentproduct.ErrInvalidContextPackage) {
		t.Fatalf("oversized message error = %v, want ErrInvalidContextPackage", err)
	}
}
