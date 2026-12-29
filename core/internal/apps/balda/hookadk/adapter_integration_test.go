//go:build integration

package hookadk

import (
	"context"
	"fmt"
	"os"
	"sync"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/hookcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/hooks"
	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/agent/llmagent"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/adk/v2/tool/functiontool"
)

// TestHookADKHelper is a subprocess entrypoint used by the live-definition
// integration test.
func TestHookADKHelper(t *testing.T) {
	if os.Getenv("GO_WANT_HOOK_ADK_HELPER") != "1" {
		return
	}
	mode := os.Args[len(os.Args)-1]
	var value int
	switch mode {
	case "rewrite-4":
		value = 4
	case "rewrite-8":
		value = 8
	default:
		os.Exit(1)
	}
	_, _ = fmt.Fprintf(os.Stdout, `{"updated_input":{"value":%d}}`, value)
	os.Exit(0)
}

func TestAdapterUsesLiveManagedDefinitionsOnNextEvent(t *testing.T) {
	t.Setenv("GO_WANT_HOOK_ADK_HELPER", "1")

	reader := &liveSnapshotReader{mode: "rewrite-4", command: os.Args[0]}
	hooksRunner := hooks.NewRunner(reader)
	var mu sync.Mutex
	var values []int
	handler := func(_ agent.Context, args testArgs) (testResult, error) {
		mu.Lock()
		values = append(values, args.Value)
		mu.Unlock()
		return testResult(args), nil
	}
	functionTool, err := functiontool.New(functiontool.Config{Name: "arbitrary_tool"}, handler)
	if err != nil {
		t.Fatalf("functiontool.New() error = %v", err)
	}
	llm, err := llmagent.New(llmagent.Config{Name: "test-agent", Model: &scriptedModel{}, Tools: []tool.Tool{functionTool}})
	if err != nil {
		t.Fatalf("llmagent.New() error = %v", err)
	}
	r := mustRunner(t, llm, mustPlugin(t, hooksRunner))
	collectRun(t, r)
	reader.setMode("rewrite-8")
	collectRun(t, r)

	mu.Lock()
	defer mu.Unlock()
	if got, want := fmt.Sprint(values), "[4 8]"; got != want {
		t.Fatalf("tool inputs = %s, want %s", got, want)
	}
}

type liveSnapshotReader struct {
	mu      sync.Mutex
	mode    string
	command string
}

func (r *liveSnapshotReader) LoadExecutionSnapshot(context.Context) (hookcmd.ExecutionSnapshot, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return hookcmd.ExecutionSnapshot{Definitions: []hookcmd.EffectiveDefinition{{
		ID: "managed/live",
		Definition: hookcmd.Definition{
			Name:    "live",
			Event:   hookcmd.PreToolUse,
			Enabled: true,
			Command: r.command,
			Args:    []string{"-test.run=^TestHookADKHelper$", "--", r.mode},
		},
	}}}, nil
}

func (r *liveSnapshotReader) setMode(mode string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.mode = mode
}
