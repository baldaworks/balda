//go:build unit || (!integration && !e2e)

package balda

import (
	"context"
	"testing"

	baldaagent "github.com/baldaworks/balda/core/internal/apps/balda/agent"
	baldastate "github.com/baldaworks/balda/core/internal/apps/balda/state"
)

func TestCanonicalSessionMemoryRuntimeDisabledDoesNotCreateStorage(t *testing.T) {
	stateDir := t.TempDir()
	runtime, err := newCanonicalSessionMemoryRuntime(SessionMemoryConfig{}, &baldaagent.Builder{}, "provider", t.TempDir(), stateDir)
	if err != nil {
		t.Fatalf("newCanonicalSessionMemoryRuntime() disabled error = %v", err)
	}
	if err := runtime.Close(context.Background()); err != nil {
		t.Fatalf("disabled portable runtime Close() error = %v", err)
	}
	assertSessionMemoryPathMissing(t, baldastate.SessionMemoryRootPath(stateDir))
}
