//go:build integration

package statetest

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/state"
)

func TestSeedSQLiteIsolatesParallelWriters(t *testing.T) {
	for _, name := range []string{"first", "second"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			path := SeedSQLite(t, filepath.Join(t.TempDir(), "db", "state.db"))
			p, err := state.NewSQLiteProvider(t.Context(), path)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = p.Close() })
			if _, ok, err := p.AppKV().Get(t.Context(), "key"); err != nil || ok {
				t.Fatalf("fixture contained a prior write: found=%t, error=%v", ok, err)
			}
			if err := p.AppKV().Set(t.Context(), "key", name); err != nil {
				t.Fatal(err)
			}
			if err := p.Close(); err != nil {
				t.Fatal(err)
			}
			snapshot := SnapshotSQLite(t, path)
			if err := snapshot.write(path); !errors.Is(err, os.ErrExist) {
				t.Fatalf("second seed = %v, want file already exists", err)
			}
			clone := snapshot.Seed(t, filepath.Join(t.TempDir(), "clone.db"))
			reopened, err := state.NewSQLiteProvider(t.Context(), clone)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = reopened.Close() })
			if value, ok, err := reopened.AppKV().Get(t.Context(), "key"); err != nil || !ok || value != name {
				t.Fatalf("snapshot returned %q, %t, %v, want %q", value, ok, err, name)
			}
		})
	}
}

func TestSnapshotSQLiteRejectsMissingOrBusyDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	if _, err := snapshotSQLite(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing database = %v, want file not found", err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.Exec("PRAGMA journal_mode=WAL; CREATE TABLE fixture (value TEXT)"); err != nil {
		t.Fatal(err)
	}
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	var count int
	if err := tx.QueryRow("SELECT count(*) FROM fixture").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO fixture VALUES ('pending')"); err != nil {
		t.Fatal(err)
	}
	if _, err := snapshotSQLite(path); err == nil {
		t.Fatal("snapshot succeeded with a reader blocking the WAL checkpoint")
	}
}
