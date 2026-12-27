//go:build integration

package state

import (
	"database/sql"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/pressly/goose/v3"
)

func TestSQLiteTransportUpgrade(t *testing.T) {
	runSQLiteUpgrade(t, checkIntegrationStorage)
}

func TestSQLiteTransportImport(t *testing.T) {
	runSQLiteUpgrade(t, checkTransportImport)
}

func runSQLiteUpgrade(t *testing.T, check func(*testing.T, Provider, func() (Provider, error))) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "state.db")
	db, err := sql.Open(databaseSQLite, path)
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
	seedTransportUpgrade(t, db, provider, 78)

	opened, err := NewSQLiteProvider(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	checkTransportUpgrade(t, opened)
	check(t, opened, func() (Provider, error) {
		return NewSQLiteProvider(t.Context(), path)
	})
}

// Seed through the frozen schema rather than today's stores, so new columns
// cannot silently turn an upgrade test into a fresh-install test.
func seedTransportUpgrade(t *testing.T, db *sql.DB, provider *goose.Provider, version int64) {
	t.Helper()
	if _, err := provider.UpTo(t.Context(), version); err != nil {
		t.Fatal(err)
	}
	fixture, err := os.ReadFile("testdata/transport_upgrade.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(t.Context(), string(fixture)); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
}

func checkTransportUpgrade(t *testing.T, opened Provider) {
	t.Helper()
	t.Cleanup(func() { _ = opened.Close() })
	for _, want := range []struct{ id, address, archive string }{
		{"tg-70-0", "70:0", "archive-main"},
		{"tg-70-9", "70:9", "archive-topic"},
	} {
		got, ok, err := opened.Sessions().GetBySessionID(t.Context(), want.id)
		if err != nil || !ok || got.ChannelType != "telegram" || got.AddressKey != want.address || got.ArchiveID != want.archive {
			t.Fatalf("session %s: found=%v address=%q archive=%q err=%v", want.id, ok, got.AddressKey, got.ArchiveID, err)
		}
	}
	job, ok, err := opened.ScheduledJobs().GetByID(t.Context(), "follow-up")
	if err != nil || !ok || !job.Enabled || job.SessionID != "tg-70-9" || job.TargetKey != "telegram:70:9" || job.ScheduleSpec != "@once" {
		t.Fatalf("deferred job: found=%v session=%q target=%q err=%v", ok, job.SessionID, job.TargetKey, err)
	}
	if offset, err := opened.PollingOffsetStore().Load(t.Context()); err != nil || offset != 123 {
		t.Fatalf("polling offset = %d, want 123, err=%v", offset, err)
	}
}
