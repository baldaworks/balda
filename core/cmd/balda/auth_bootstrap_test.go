//go:build unit || (!integration && !e2e)

package main

import (
	"path/filepath"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/paths"
)

func TestResolveStateDir(t *testing.T) {
	workingDir := t.TempDir()

	resolved, err := paths.ResolveStateDir(workingDir, ".config/balda")
	if err != nil {
		t.Fatalf("paths.ResolveStateDir: %v", err)
	}

	want := filepath.Join(workingDir, ".config", "balda")
	if resolved != want {
		t.Fatalf("resolved = %q, want %q", resolved, want)
	}
}
