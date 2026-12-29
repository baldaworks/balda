//go:build integration

package agent

import (
	"context"
	"path/filepath"
	"testing"
)

func TestCurrentRepoBranch_Fallbacks(t *testing.T) {
	t.Run("workspace_disabled", func(t *testing.T) {
		t.Parallel()

		builder := Builder{workspaceEnabled: false}
		if got := builder.currentRepoBranch(context.Background()); got != "n/a" {
			t.Fatalf("currentRepoBranch() = %q, want %q", got, "n/a")
		}
	})

	t.Run("missing_working_dir", func(t *testing.T) {
		t.Parallel()

		builder := Builder{workspaceEnabled: true}
		if got := builder.currentRepoBranch(context.Background()); got != "unknown" {
			t.Fatalf("currentRepoBranch() = %q, want %q", got, "unknown")
		}
	})

	t.Run("non_git_working_dir", func(t *testing.T) {
		workingDir := t.TempDir()
		t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(workingDir))

		builder := Builder{workspaceEnabled: true, workingDir: workingDir}
		if got := builder.currentRepoBranch(context.Background()); got != "unknown" {
			t.Fatalf("currentRepoBranch() = %q, want %q", got, "unknown")
		}
	})
}
