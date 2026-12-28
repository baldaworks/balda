//go:build integration

package balda

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/paths"
	"github.com/baldaworks/balda/core/internal/git"
)

const (
	testWorkspaceBaseBranchSourceConfig = "config"
	testWorkspaceBaseBranchSourceHead   = "head"
)

func TestOpenBaldaStateProviderUsesStateDB(t *testing.T) {
	stateDir := t.TempDir()

	database, err := (Config{}).Balda.Database.Resolve(stateDir, stateDir)
	if err != nil {
		t.Fatal(err)
	}
	provider, err := openBaldaStateProvider(context.Background(), stateDir, database)
	if err != nil {
		t.Fatalf("openBaldaStateProvider() error = %v", err)
	}
	defer func() { _ = provider.Close() }()

	if _, err := os.Stat(paths.StateDBPath(stateDir)); err != nil {
		t.Fatalf("stat state db: %v", err)
	}
}

func TestResolveWorkspaceBaseBranch_ConfigPreferredWhenValid(t *testing.T) {
	ctx := context.Background()
	repoDir := t.TempDir()
	initGitRepoForBalda(t, ctx, repoDir)

	runGitForBalda(t, ctx, repoDir, "branch", "configured-base")

	branch, source, err := resolveWorkspaceBaseBranch(ctx, repoDir, "configured-base", true)
	if err != nil {
		t.Fatalf("resolveWorkspaceBaseBranch returned error: %v", err)
	}
	if branch != "configured-base" {
		t.Fatalf("branch = %q, want configured-base", branch)
	}
	if source != testWorkspaceBaseBranchSourceConfig {
		t.Fatalf("source = %q, want %s", source, testWorkspaceBaseBranchSourceConfig)
	}
}

func TestResolveWorkspaceBaseBranch_FallbackToHeadWhenConfiguredMissing(t *testing.T) {
	ctx := context.Background()
	repoDir := t.TempDir()
	initGitRepoForBalda(t, ctx, repoDir)
	runGitForBalda(t, ctx, repoDir, "checkout", "-b", "trunk")

	branch, source, err := resolveWorkspaceBaseBranch(ctx, repoDir, "missing-branch", true)
	if err != nil {
		t.Fatalf("resolveWorkspaceBaseBranch returned error: %v", err)
	}
	if branch != "trunk" {
		t.Fatalf("branch = %q, want trunk", branch)
	}
	if source != testWorkspaceBaseBranchSourceHead {
		t.Fatalf("source = %q, want %s", source, testWorkspaceBaseBranchSourceHead)
	}
}

func TestResolveWorkspaceEnabledForApp_AutoDisablesWhenBaseBranchUnresolvable(t *testing.T) {
	ctx := context.Background()
	repoDir := t.TempDir()
	runGitForBalda(t, ctx, repoDir, "init")

	mode, enabled, err := resolveWorkspaceEnabledForApp(ctx, string(WorkspaceModeAuto), repoDir, "", git.Available)
	if err != nil {
		t.Fatalf("resolveWorkspaceEnabledForApp returned error: %v", err)
	}
	if mode != WorkspaceModeAuto {
		t.Fatalf("mode = %q, want %q", mode, WorkspaceModeAuto)
	}
	if enabled {
		t.Fatal("enabled = true, want false for unborn HEAD in auto mode")
	}
}

func TestResolveWorkspaceEnabledForApp_OnRemainsEnabledForGitRepo(t *testing.T) {
	ctx := context.Background()
	repoDir := t.TempDir()
	runGitForBalda(t, ctx, repoDir, "init")

	mode, enabled, err := resolveWorkspaceEnabledForApp(ctx, string(WorkspaceModeOn), repoDir, "", git.Available)
	if err != nil {
		t.Fatalf("resolveWorkspaceEnabledForApp returned error: %v", err)
	}
	if mode != WorkspaceModeOn {
		t.Fatalf("mode = %q, want %q", mode, WorkspaceModeOn)
	}
	if !enabled {
		t.Fatal("enabled = false, want true")
	}
}

func initGitRepoForBalda(t *testing.T, ctx context.Context, dir string) {
	t.Helper()
	runGitForBalda(t, ctx, dir, "init")
	runGitForBalda(t, ctx, dir, "config", "user.name", "Balda Test")
	runGitForBalda(t, ctx, dir, "config", "user.email", "balda-test@example.com")
	if err := os.WriteFile(filepath.Join(dir, "seed.txt"), []byte("seed\n"), 0o600); err != nil {
		t.Fatalf("write seed file: %v", err)
	}
	runGitForBalda(t, ctx, dir, "add", "seed.txt")
	runGitForBalda(t, ctx, dir, "commit", "-m", "chore: seed")
}

func runGitForBalda(t *testing.T, ctx context.Context, dir string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s failed: %v\n%s", strings.Join(args, " "), err, out)
	}
	return string(out)
}
