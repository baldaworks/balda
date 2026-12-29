//go:build integration

package balda

import (
	"context"
	"path/filepath"
	"testing"

	baldaagent "github.com/baldaworks/balda/core/internal/apps/balda/agent"
	baldastate "github.com/baldaworks/balda/core/internal/apps/balda/state"
	badgerstore "github.com/baldaworks/balda/core/sessionmemory/store/badger"
)

func TestCanonicalSessionMemoryRuntimeComposesPortableCapabilities(t *testing.T) {
	stateDir := resolvedTempDir(t)
	runtime, err := newCanonicalSessionMemoryRuntime(SessionMemoryConfig{Enabled: true}, &baldaagent.Builder{}, "provider", t.TempDir(), stateDir)
	if err != nil {
		t.Fatalf("newCanonicalSessionMemoryRuntime() error = %v", err)
	}
	if runtime == nil {
		t.Fatal("newCanonicalSessionMemoryRuntime() returned nil runtime")
	}
	if err := runtime.Start(context.Background()); err != nil {
		t.Fatalf("portable runtime Start() error = %v", err)
	}
	if err := runtime.Close(context.Background()); err != nil {
		t.Fatalf("portable runtime Close() error = %v", err)
	}
	store, err := badgerstore.OpenBadgerSessionMemoryStore(baldastate.SessionMemoryCanonicalPath(stateDir))
	if err != nil {
		t.Fatalf("canonical store did not reopen after portable runtime close: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("reopened canonical store Close() error = %v", err)
	}
}

// resolvedTempDir returns a temp directory without symlink components. macOS
// exposes its standard temporary directory under /var, a symlink to /private/var.
// Session-memory intentionally rejects symlinked state paths.
func resolvedTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("resolve temporary directory: %v", err)
	}
	return dir
}
