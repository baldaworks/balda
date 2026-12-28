//go:build unit || (!integration && !e2e)

package hooks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/hookcmd"
)

func TestRunnerMissingIdentityBypassesCoalescing(t *testing.T) {
	var loads atomic.Int64
	runner := NewRunner(snapshotReaderFunc(func(context.Context) (hookcmd.ExecutionSnapshot, error) {
		loads.Add(1)
		return hookcmd.ExecutionSnapshot{}, nil
	}))
	base := hookcmd.Event{Name: hookcmd.PreToolUse, SessionID: "session", InvocationID: "invocation", ToolCallID: "call", CWD: t.TempDir(), ToolName: "tool", ToolInput: json.RawMessage(`{}`)}
	for _, missing := range []string{"invocation", "call"} {
		event := base
		switch missing {
		case "invocation":
			event.InvocationID = ""
		case "call":
			event.ToolCallID = ""
		}
		if _, err := runner.Run(t.Context(), event); err != nil {
			t.Fatalf("Run(missing %s): %v", missing, err)
		}
	}
	if got := loads.Load(); got != 2 {
		t.Fatalf("snapshot loads = %d, want 2", got)
	}
}

func TestRunnerDeduplicationCapacityFailsClosed(t *testing.T) {
	var loads atomic.Int64
	newRunner := func() *Runner {
		return NewRunner(snapshotReaderFunc(func(context.Context) (hookcmd.ExecutionSnapshot, error) {
			loads.Add(1)
			return hookcmd.ExecutionSnapshot{}, nil
		}))
	}
	event := hookcmd.Event{Name: hookcmd.PreToolUse, SessionID: "session", InvocationID: "invocation", CWD: t.TempDir(), ToolName: "tool", ToolInput: json.RawMessage(`{}`)}
	runner := newRunner()
	for i := range maxInvocationEntries {
		event.ToolCallID = fmt.Sprintf("call-%d", i)
		if _, err := runner.Run(t.Context(), event); err != nil {
			t.Fatalf("Run(%d): %v", i, err)
		}
	}
	event.ToolCallID = "over-capacity"
	if _, err := runner.Run(t.Context(), event); !errors.Is(err, hookcmd.ErrExecution) {
		t.Fatalf("per-invocation capacity error = %v, want ErrExecution", err)
	}
	if got := loads.Load(); got != maxInvocationEntries {
		t.Fatalf("snapshot loads = %d, want %d", got, maxInvocationEntries)
	}

	loads.Store(0)
	runner = newRunner()
	for i := range maxGlobalEntries {
		event.InvocationID = fmt.Sprintf("invocation-%d", i)
		event.ToolCallID = "call"
		if _, err := runner.Run(t.Context(), event); err != nil {
			t.Fatalf("global Run(%d): %v", i, err)
		}
	}
	event.InvocationID = "over-global-capacity"
	if _, err := runner.Run(t.Context(), event); !errors.Is(err, hookcmd.ErrExecution) {
		t.Fatalf("global capacity error = %v, want ErrExecution", err)
	}
	if got := loads.Load(); got != maxGlobalEntries {
		t.Fatalf("global snapshot loads = %d, want %d", got, maxGlobalEntries)
	}
}

func TestRunnerDeduplicationReleaseAndTTL(t *testing.T) {
	var loads atomic.Int64
	runner := NewRunner(snapshotReaderFunc(func(context.Context) (hookcmd.ExecutionSnapshot, error) {
		loads.Add(1)
		return hookcmd.ExecutionSnapshot{}, nil
	}))
	now := time.Date(2026, time.October, 15, 12, 0, 0, 0, time.UTC)
	runner.dedup.now = func() time.Time { return now }
	event := hookcmd.Event{Name: hookcmd.PreToolUse, SessionID: "session", InvocationID: "invocation", ToolCallID: "call", CWD: t.TempDir(), ToolName: "tool", ToolInput: json.RawMessage(`{}`)}
	if _, err := runner.Run(t.Context(), event); err != nil {
		t.Fatal(err)
	}
	if _, err := runner.Run(t.Context(), event); err != nil {
		t.Fatal(err)
	}
	if got := loads.Load(); got != 1 {
		t.Fatalf("cached loads = %d, want 1", got)
	}
	runner.ReleaseInvocation(event.SessionID, event.InvocationID)
	if _, err := runner.Run(t.Context(), event); err != nil {
		t.Fatal(err)
	}
	if got := loads.Load(); got != 2 {
		t.Fatalf("loads after invocation release = %d, want 2", got)
	}
	runner.ReleaseSession(event.SessionID)
	if _, err := runner.Run(t.Context(), event); err != nil {
		t.Fatal(err)
	}
	if got := loads.Load(); got != 3 {
		t.Fatalf("loads after session release = %d, want 3", got)
	}
	now = now.Add(deduplicationTTL + time.Second)
	if _, err := runner.Run(t.Context(), event); err != nil {
		t.Fatal(err)
	}
	if got := loads.Load(); got != 4 {
		t.Fatalf("loads after TTL = %d, want 4", got)
	}
}

func TestRunnerCoalescesClassifiedFailure(t *testing.T) {
	var loads atomic.Int64
	runner := NewRunner(snapshotReaderFunc(func(context.Context) (hookcmd.ExecutionSnapshot, error) {
		loads.Add(1)
		return hookcmd.ExecutionSnapshot{}, fmt.Errorf("private details: %w", hookcmd.ErrUnavailable)
	}))
	event := hookcmd.Event{Name: hookcmd.PreToolUse, SessionID: "session", InvocationID: "invocation", ToolCallID: "call", CWD: t.TempDir(), ToolName: "tool", ToolInput: json.RawMessage(`{}`)}
	for range 2 {
		_, err := runner.Run(t.Context(), event)
		if !errors.Is(err, hookcmd.ErrUnavailable) || strings.Contains(err.Error(), "private details") {
			t.Fatalf("classified error = %v", err)
		}
	}
	if got := loads.Load(); got != 1 {
		t.Fatalf("snapshot loads = %d, want 1", got)
	}
}

func TestRunnerReleaseDuringExecutionRemovesCompletedDecision(t *testing.T) {
	var loads atomic.Int64
	started := make(chan struct{})
	unblock := make(chan struct{})
	runner := NewRunner(snapshotReaderFunc(func(context.Context) (hookcmd.ExecutionSnapshot, error) {
		if loads.Add(1) == 1 {
			close(started)
			<-unblock
		}
		return hookcmd.ExecutionSnapshot{}, nil
	}))
	event := hookcmd.Event{Name: hookcmd.PreToolUse, SessionID: "session", InvocationID: "invocation", ToolCallID: "call", CWD: t.TempDir(), ToolName: "tool", ToolInput: json.RawMessage(`{}`)}
	results := make(chan error, 1)
	go func() {
		_, err := runner.Run(t.Context(), event)
		results <- err
	}()
	<-started
	runner.ReleaseInvocation(event.SessionID, event.InvocationID)
	close(unblock)
	if err := <-results; err != nil {
		t.Fatal(err)
	}
	if got := loads.Load(); got != 1 {
		t.Fatalf("in-flight snapshot loads = %d, want 1", got)
	}
	if _, err := runner.Run(t.Context(), event); err != nil {
		t.Fatal(err)
	}
	if got := loads.Load(); got != 2 {
		t.Fatalf("snapshot loads after released execution = %d, want 2", got)
	}
}

func TestRunnerPropagatesCancellationWithoutRunningCommand(t *testing.T) {
	definition := helperDefinition(t, "guard", "timeout")
	runner := NewManagedRunner(recordFixture{record: hookcmd.Record{Version: 1, UpdatedAt: time.Now().UTC().Format(time.RFC3339Nano), Definitions: []hookcmd.Definition{definition}}})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	started := time.Now()
	_, err := runner.Run(ctx, hookcmd.Event{Name: hookcmd.UserPromptSubmit, SessionID: "session", CWD: t.TempDir()})
	if !errors.Is(err, hookcmd.ErrExecution) || time.Since(started) > time.Second {
		t.Fatalf("canceled Run() error = %v, duration = %v", err, time.Since(started))
	}
}

func TestExecutionSnapshotRequiresCanonicalIdentityAndMetadata(t *testing.T) {
	definition := helperDefinition(t, "guard", "context")
	tests := []struct {
		name      string
		effective hookcmd.EffectiveDefinition
		wantValid bool
	}{
		{name: "managed", effective: hookcmd.EffectiveDefinition{ID: "managed/guard", Definition: definition}, wantValid: true},
		{name: "managed plugin metadata", effective: hookcmd.EffectiveDefinition{ID: "managed/guard", Definition: definition, PluginID: "plugin"}},
		{name: "managed mismatched name", effective: hookcmd.EffectiveDefinition{ID: "managed/other", Definition: definition}},
		{name: "plugin", effective: hookcmd.EffectiveDefinition{ID: "plugin/demo/guard", Definition: definition, PluginID: "demo", PluginRevision: "revision"}, wantValid: true},
		{name: "plugin missing id", effective: hookcmd.EffectiveDefinition{ID: "plugin//guard", Definition: definition, PluginRevision: "revision"}},
		{name: "plugin missing revision", effective: hookcmd.EffectiveDefinition{ID: "plugin/demo/guard", Definition: definition, PluginID: "demo"}},
		{name: "plugin mismatched metadata", effective: hookcmd.EffectiveDefinition{ID: "plugin/other/guard", Definition: definition, PluginID: "demo", PluginRevision: "revision"}},
		{name: "plugin id contains segment", effective: hookcmd.EffectiveDefinition{ID: "plugin/demo/nested/guard", Definition: definition, PluginID: "demo/nested", PluginRevision: "revision"}},
		{name: "arbitrary", effective: hookcmd.EffectiveDefinition{ID: "guard", Definition: definition}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := validExecutionSnapshot([]hookcmd.EffectiveDefinition{test.effective}); got != test.wantValid {
				t.Fatalf("validExecutionSnapshot() = %t, want %t", got, test.wantValid)
			}
		})
	}
}
