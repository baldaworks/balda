//go:build unit || (!integration && !e2e)

package opencode

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/hookprovider"
)

func TestPreparePreservesConfigAndInstallsPrivatePlugin(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "binding.json")
	environment := map[string]string{"OPENCODE_CONFIG_CONTENT": `{"plugin":["existing-plugin"],"model":"existing-model"}`}
	argv := []string{"opencode-acp"}
	got, err := (behavior{}).Prepare(context.Background(), hookprovider.Binding{}, path, argv, environment)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != argv[0] {
		t.Fatalf("command changed: %q", got)
	}
	var config struct {
		Plugin []string `json:"plugin"`
		Model  string   `json:"model"`
	}
	if err := json.Unmarshal([]byte(environment["OPENCODE_CONFIG_CONTENT"]), &config); err != nil {
		t.Fatal(err)
	}
	if len(config.Plugin) != 2 || config.Plugin[0] != "existing-plugin" || config.Model != "existing-model" {
		t.Fatalf("config changed: %+v", config)
	}
	info, err := os.Stat(filepath.Join(dir, "opencode.mjs"))
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("plugin permissions: %v, %v", info, err)
	}
}
