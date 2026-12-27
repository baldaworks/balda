//go:build integration || e2e

package main

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

func readUserUpgradeFixture(t *testing.T) []byte {
	t.Helper()
	fixture, err := os.ReadFile("../../internal/apps/balda/state/testdata/sqlite_v36.sql")
	if err != nil {
		t.Fatal(err)
	}
	return fixture
}

func seedUserUpgradeDatabase(t *testing.T, path string, fixture []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.ExecContext(t.Context(), string(fixture)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(t.Context(), `INSERT INTO balda_app_kv (namespace, key, value_json, updated_at)
  VALUES ('balda.app', 'owner', '{"user_id":101,"chat_id":909,"registered_at":"2026-09-23T11:00:00Z"}', '2026-09-23T11:00:00Z');
  INSERT INTO balda_collaborators (user_id, username, first_name, added_by, added_at)
  VALUES ('202', 'operator', 'Op', '101', '2026-09-23T11:00:00Z')`); err != nil {
		t.Fatal(err)
	}
}
