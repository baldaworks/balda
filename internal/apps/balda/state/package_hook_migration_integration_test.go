//go:build integration

package state

import (
	"database/sql"
	"io/fs"
	"path/filepath"
	"testing"

	"github.com/pressly/goose/v3"
)

func TestSQLitePackageHookMigration(t *testing.T) {
	db, err := sql.Open("sqlite", sqliteConnectionString(filepath.Join(t.TempDir(), "state.db")))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	registerBaldaGoMigrations()
	migrations, err := fs.Sub(baldaMigrationsFS, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	provider, err := goose.NewProvider(goose.DialectSQLite3, db, migrations)
	if err != nil {
		t.Fatal(err)
	}
	checkHookMigration(t, db, provider, 84)
}

func checkHookMigration(t *testing.T, db *sql.DB, p *goose.Provider, version int64) {
	ctx := t.Context()
	if _, err := p.UpTo(ctx, version); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Down(ctx); err != nil {
		t.Fatalf("clean downgrade: %v", err)
	}
	if _, err := p.UpTo(ctx, version); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO balda_app_kv(namespace,key,value_json,updated_at) VALUES('balda.app','runtime_catalog_snapshot:sample','{"hooks":[{"name":"guard"}]}','2026-01-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Down(ctx); err == nil {
		t.Fatal("retained descriptors allowed destructive downgrade")
	}
	if _, err := db.ExecContext(ctx, "DELETE FROM balda_app_kv WHERE key='runtime_catalog_snapshot:sample'"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO balda_hook_execution_audit VALUES('a','now','managed/guard','','PreToolUse','adk','digest','allow','lt1s')`); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Down(ctx); err == nil {
		t.Fatal("audit allowed destructive downgrade")
	}
}
