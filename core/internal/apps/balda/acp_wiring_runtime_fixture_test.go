//go:build integration || e2e

package balda

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/statetest"
	"github.com/baldaworks/runtime/v2/agentconfig"
	runtimeconfig "github.com/baldaworks/runtime/v2/appconfig"
)

func acpWiringConfig(t *testing.T, budget, delay string) (Config, runtimeconfig.RuntimeConfig, string) {
	t.Helper()
	dir := t.TempDir()
	t.Cleanup(func() {
		_ = filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
			if err == nil && entry.IsDir() {
				_ = os.Chmod(path, 0o700)
			}
			return nil
		})
	})
	defaults, err := os.ReadFile("../../../cmd/balda/balda.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var cfg Config
	configDir := filepath.Join(dir, ".config", "balda")
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(configDir, "config.yaml"), []byte("runtime:\n  providers:\n    fixture:\n      type: generic_acp\n      generic_acp:\n        cmd: [fixture]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := runtimeconfig.LoadConfigDocument(runtimeconfig.RuntimeLoadOptions{WorkingDir: dir},
		runtimeconfig.AppLoadOptions{AppName: "balda", DefaultsYAML: defaults, UseDotConfigAppDir: true}, &cfg); err != nil {
		t.Fatal(err)
	}
	cfg.Balda.ACPStartupTimeout = budget
	cfg.Balda.Provider = "fixture"
	cfg.Balda.WorkingDir, cfg.Balda.StateDir = dir, filepath.Join(dir, "state")
	cfg.Balda.Workspace.Mode = "off"
	statetest.SeedSQLite(t, filepath.Join(cfg.Balda.StateDir, "state.db"))
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	trace := filepath.Join(dir, "acp.jsonl")
	norma := runtimeconfig.RuntimeConfig{Providers: map[string]agentconfig.Config{
		"fixture": {Type: agentconfig.AgentTypeGenericACP, GenericACP: &agentconfig.ACPConfig{Cmd: []string{executable, "-test.run=^TestBaldaACPStartupChild$", "--", delay, trace}}},
	}}
	return cfg, norma, trace
}
