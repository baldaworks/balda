//go:build integration && postgres

package state

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
)

func TestPostgresProviderRedactsDatabaseErrors(t *testing.T) {
	db := newPostgresTestDB(t)
	p, err := initializePostgresProvider(t.Context(), db)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	// PostgreSQL DETAIL and MESSAGE must not reach caller-facing errors.
	_, err = db.ExecContext(t.Context(), `
		CREATE FUNCTION secret_failure() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN RAISE EXCEPTION 'canary-stored-secret'; END $$;
		CREATE TRIGGER reject_plugin_update BEFORE UPDATE ON balda_plugin_installs
		FOR EACH STATEMENT EXECUTE FUNCTION secret_failure();
	`)
	if err != nil {
		t.Fatal(err)
	}
	err = p.Plugins().SetPluginEnabled(t.Context(), "test-plugin", true, time.Now())
	if err == nil || strings.Contains(err.Error(), "canary-stored-secret") {
		t.Fatalf("plugin error was not redacted: %v", err)
	}
}

func TestPostgresInitializationCancellationClosesDatabase(t *testing.T) {
	db := newPostgresTestDB(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	p, err := initializePostgresProvider(ctx, db)
	if p != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled initialization = %v, %v", p, err)
	}
	if err := db.PingContext(t.Context()); err == nil {
		t.Fatal("failed initialization left its database open")
	}
}

func TestPostgresSSHConnectionMigration(t *testing.T) {
	db, migrations := newPostgresScheduleRunCloseMigrationDB(t)
	checkSSHConnectionMigration(t, db, migrations, 51)
}

func TestPostgresProviderContract(t *testing.T) {
	// Sequential cases can reuse one empty schema. A case with a concurrent
	// sibling gets its own schema, never a connection to the sibling's data.
	base := newPostgresTestConfig(t)
	admin := stdlib.OpenDB(*base)
	t.Cleanup(func() { _ = admin.Close() })
	if err := migratePostgres(t.Context(), admin); err != nil {
		t.Fatal(err)
	}

	// Only tables belonging to this generated test schema are eligible.
	// Keep Goose history and restore the singleton from the provider migration.
	var tables string
	err := admin.QueryRowContext(t.Context(), `
		SELECT string_agg(format('%I.%I', schemaname, tablename), ',')
		FROM pg_tables
		WHERE schemaname = current_schema() AND schemaname = $1
		  AND tablename <> 'goose_db_version'`, base.RuntimeParams["search_path"]).Scan(&tables)
	if err != nil {
		t.Fatal(redactPostgresError(err))
	}
	reset := "TRUNCATE " + tables + " RESTART IDENTITY; " +
		"INSERT INTO balda_provider_state(singleton, state_version) VALUES (1, 0)"

	var inUse sync.Mutex
	runProviderContract(t, func(t *testing.T) contractOpener {
		// Acquire on the first open, after any t.Parallel, and hold until all
		// connections are closed. Reopens within the case must see prior writes.
		config := sync.OnceValue(func() *pgx.ConnConfig {
			if !inUse.TryLock() {
				return newPostgresTestConfig(t)
			}
			t.Cleanup(func() {
				if _, err := admin.Exec(reset); err != nil {
					t.Error(redactPostgresError(err))
					return
				}
				inUse.Unlock()
			})
			return base
		})
		return func(ctx context.Context, _ string) (Provider, error) {
			db := stdlib.OpenDB(*config())
			db.SetMaxOpenConns(8)
			t.Cleanup(func() { _ = db.Close() })
			return initializePostgresProvider(ctx, db)
		}
	})
}

func TestPostgresMCPAuthorityWhileWaitingForRow(t *testing.T) {
	checkMCPAuthorityWhileWaitingForRow(t, func(ctx context.Context, _ string) (Provider, error) {
		db := newPostgresTestDB(t)
		return initializePostgresProvider(ctx, db)
	})
}
