//go:build integration || e2e

package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/statetest"
)

func pluginCLIFixture(t *testing.T) (string, string) {
	t.Helper()
	dir, root := pluginCLIWorkspace(t)
	statetest.SeedSQLite(t, filepath.Join(dir, "state.db"))
	return dir, root
}

func emptyCLIWorkspace(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Cleanup(func() {
		_ = filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
			if err != nil {
				return err
			}
			if info.IsDir() {
				return os.Chmod(path, 0o700)
			}
			return os.Chmod(path, 0o600)
		})
	})
	t.Chdir(dir)
	t.Setenv("HOME", filepath.Join(dir, "home"))
	t.Setenv("CODEX_HOME", filepath.Join(dir, "codex"))
	return dir
}

func pluginCLIWorkspace(t *testing.T) (string, string) {
	t.Helper()
	dir := emptyCLIWorkspace(t)
	config := `runtime:
  providers:
    balda_agent:
      type: opencode_acp
      opencode_acp:
        model: fixture
balda:
  provider: balda_agent
  state_dir: state
`
	if err := writeFile(filepath.Join(dir, ".config", "balda", "config.yaml"), config); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(dir, "market")
	files := map[string]string{
		".agents/plugins/marketplace.json":    `{"name":"manifest-market","plugins":[{"name":"demo","path":"plugins/demo"}]}`,
		"plugins/demo/plugin.json":            `{"$schema":"https://agent-plugins.org/schemas/1.0.0/plugin.schema.json","name":"demo","version":"1.0.0","description":"Demo plugin"}`,
		"plugins/demo/skills/review/SKILL.md": "---\nname: review\ndescription: Review changes.\n---\nReview instructions.\n",
		"plugins/demo/skills/plan/SKILL.md":   "---\nname: plan\ndescription: Plan changes.\n---\nPlan instructions.\n",
	}
	for path, body := range files {
		if err := writeFile(filepath.Join(root, path), body); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(dir, "state"), 0o700); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir, "state"), root
}

func executePluginCommand(t *testing.T, ctx context.Context, args ...string) (string, error) {
	t.Helper()
	cmd := pluginsCommand()
	var output bytes.Buffer
	cmd.SetOut(&output)
	cmd.SetErr(&output)
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true
	cmd.SetArgs(args)
	err := cmd.ExecuteContext(ctx)
	return output.String(), err
}
