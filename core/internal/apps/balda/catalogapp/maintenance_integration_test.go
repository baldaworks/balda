//go:build integration

package catalogapp

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/state"
	"github.com/baldaworks/balda/core/internal/apps/balda/statetest"
)

func TestMaintenanceRuntimeLoadsReadModelWithoutPersistence(t *testing.T) {
	stateDir := t.TempDir()
	t.Cleanup(func() { makeWritable(stateDir) })
	provider, err := state.NewSQLiteProvider(t.Context(), statetest.SeedSQLite(t, filepath.Join(stateDir, "state.db")))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = provider.Close() })
	runtime, err := NewMaintenanceRuntime(stateDir, provider, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !runtime.maintenance || runtime.mcp != nil || runtime.ads != nil {
		t.Fatalf("maintenance projections enabled: %+v", runtime)
	}
	if err := runtime.LoadMaintenanceSnapshot(t.Context()); err != nil {
		t.Fatal(err)
	}
	snapshot, err := runtime.Store().Application()
	if err != nil {
		t.Fatal(err)
	}
	if _, found, err := provider.AppKV().GetJSON(t.Context(), snapshotKeyPrefix+string(snapshot.ID)); err != nil || found {
		t.Fatalf("read snapshot persisted: found=%v err=%v", found, err)
	}
	if _, err := os.Stat(filepath.Join(stateDir, "catalog-revisions")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("read-only maintenance created revision archive: %v", err)
	}
}
