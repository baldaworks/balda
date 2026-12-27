package hookadk

import (
	"context"
	"fmt"
	"iter"
	"sync"
	"testing"

	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/plugin"
	"google.golang.org/adk/v2/runner"
	"google.golang.org/adk/v2/session"
	"google.golang.org/genai"
)

type testArgs struct {
	Value int `json:"value"`
}

type testResult struct {
	Value int `json:"value"`
}

type scriptedModel struct {
	mu    sync.Mutex
	calls int
}

func (*scriptedModel) Capabilities() model.Capabilities { return model.Capabilities{} }

func (*scriptedModel) Name() string { return "hook-adapter-test" }

func (m *scriptedModel) GenerateContent(_ context.Context, _ *model.LLMRequest, _ bool) iter.Seq2[*model.LLMResponse, error] {
	m.mu.Lock()
	call := m.calls
	m.calls++
	callID := fmt.Sprintf("call-%d", call/2+1)
	m.mu.Unlock()
	return func(yield func(*model.LLMResponse, error) bool) {
		if call%2 == 0 {
			content := genai.NewContentFromFunctionCall("arbitrary_tool", map[string]any{"value": float64(3)}, genai.RoleModel)
			content.Parts[0].FunctionCall.ID = callID
			yield(&model.LLMResponse{Content: content}, nil)
			return
		}
		yield(&model.LLMResponse{Content: genai.NewContentFromText("done", genai.RoleModel)}, nil)
	}
}

func mustPlugin(t *testing.T, hooksRunner Runner) *plugin.Plugin {
	t.Helper()
	p, err := NewAdapter(hooksRunner).NewPlugin(Scope{Provider: "opaque-provider", CWD: t.TempDir()})
	if err != nil {
		t.Fatalf("NewPlugin() error = %v", err)
	}
	return p
}

func mustRunner(t *testing.T, a agent.Agent, plugins ...*plugin.Plugin) *runner.Runner {
	t.Helper()
	sessions := session.InMemoryService()
	if _, err := sessions.Create(t.Context(), &session.CreateRequest{AppName: "app", UserID: "user", SessionID: "session"}); err != nil {
		t.Fatalf("session.Create() error = %v", err)
	}
	r, err := runner.New(runner.Config{
		AppName:        "app",
		Agent:          a,
		SessionService: sessions,
		PluginConfig:   runner.PluginConfig{Plugins: plugins},
	})
	if err != nil {
		t.Fatalf("runner.New() error = %v", err)
	}
	return r
}

func collectRun(t *testing.T, r *runner.Runner) map[string]any {
	t.Helper()
	var response map[string]any
	for event, err := range r.Run(t.Context(), "user", "session", genai.NewContentFromText("run", genai.RoleUser), agent.RunConfig{}) {
		if err != nil {
			t.Fatalf("runner.Run() error = %v", err)
		}
		if event == nil || event.Content == nil {
			continue
		}
		for _, part := range event.Content.Parts {
			if part.FunctionResponse != nil {
				response = part.FunctionResponse.Response
			}
		}
	}
	return response
}
