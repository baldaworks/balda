// Package statetest provides private copies of test-only SQLite databases.
package statetest

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/state"
)

// SQLiteSnapshot holds immutable bytes, never an open database or a shared path.
type SQLiteSnapshot struct {
	data []byte
}

var emptySQLite = sync.OnceValues(buildEmptySQLite)

func buildEmptySQLite() (snapshot SQLiteSnapshot, err error) {
	dir, err := os.MkdirTemp("", "balda-empty-sqlite-*")
	if err != nil {
		return SQLiteSnapshot{}, err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(dir)) }()

	path := filepath.Join(dir, "state.db")
	cfg := state.DatabaseConfig{Type: "sqlite", SQLite: state.SQLiteConfig{Path: path}}
	provider, err := state.Open(context.Background(), cfg)
	if err != nil {
		return SQLiteSnapshot{}, err
	}
	if err := provider.Close(); err != nil {
		return SQLiteSnapshot{}, err
	}
	return snapshotSQLite(path)
}

// TempSQLite returns the path to a private empty database for this test.
func TempSQLite(t testing.TB) string {
	t.Helper()
	return SeedSQLite(t, filepath.Join(t.TempDir(), "state.db"))
}

// SeedSQLite creates a new file at path in a test's private directory.
// Use only for fixtures that need an empty current schema. Tests of initial
// creation, migrations and reopening existing files must exercise those directly.
func SeedSQLite(t testing.TB, path string) string {
	t.Helper()
	template, err := emptySQLite()
	if err != nil {
		t.Fatalf("prepare empty SQLite fixture: %v", err)
	}
	return template.Seed(t, path)
}

// SnapshotSQLite captures a closed test database after a complete WAL checkpoint.
func SnapshotSQLite(t testing.TB, path string) SQLiteSnapshot {
	t.Helper()
	template, err := snapshotSQLite(path)
	if err != nil {
		t.Fatalf("snapshot SQLite fixture: %v", err)
	}
	return template
}

func snapshotSQLite(path string) (SQLiteSnapshot, error) {
	info, err := os.Stat(path)
	if err != nil {
		return SQLiteSnapshot{}, err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return SQLiteSnapshot{}, fmt.Errorf("expected a non-empty SQLite database at %s", path)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return SQLiteSnapshot{}, err
	}
	var busy, frames, flushed int
	err = db.QueryRow("PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &frames, &flushed)
	if err := errors.Join(err, db.Close()); err != nil {
		return SQLiteSnapshot{}, err
	}
	if busy != 0 || frames != flushed {
		return SQLiteSnapshot{}, fmt.Errorf("SQLite checkpoint incomplete: busy=%d frames=%d flushed=%d", busy, frames, flushed)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return SQLiteSnapshot{}, err
	}
	return SQLiteSnapshot{data: data}, nil
}

// Seed restores a private copy and refuses to overwrite an existing database.
func (s SQLiteSnapshot) Seed(t testing.TB, path string) string {
	t.Helper()
	if err := s.write(path); err != nil {
		t.Fatalf("seed SQLite fixture %q: %v", path, err)
	}
	return path
}

func (s SQLiteSnapshot) write(path string) error {
	if !filepath.IsAbs(path) || len(s.data) == 0 {
		return errors.New("SQLite fixture requires an absolute path and non-empty snapshot")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(s.data)
	return errors.Join(err, f.Close())
}
