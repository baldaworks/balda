//go:build integration && postgres

package state

import (
	"io/fs"
	"testing"

	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
)

func TestPostgresTransportUpgrade(t *testing.T) {
	runPostgresUpgrade(t, checkIntegrationStorage)
}

func TestPostgresTransportImport(t *testing.T) {
	runPostgresUpgrade(t, checkTransportImport)
}

func runPostgresUpgrade(t *testing.T, check func(*testing.T, Provider, func() (Provider, error))) {
	t.Helper()
	cfg := newPostgresTestConfig(t)
	db := stdlib.OpenDB(*cfg)
	t.Cleanup(func() { _ = db.Close() })
	migrations, err := fs.Sub(postgresMigrationsFS, "postgres_migrations")
	if err != nil {
		t.Fatal(err)
	}
	provider, err := goose.NewProvider(goose.DialectPostgres, db, migrations,
		goose.WithDisableGlobalRegistry(true),
		goose.WithGoMigrations(goose.NewGoMigration(10,
			&goose.GoFunc{RunTx: up00010PostgresUserConversion}, &goose.GoFunc{RunTx: downUserConversion})))
	if err != nil {
		t.Fatal(err)
	}
	seedTransportUpgrade(t, db, provider, 43)

	reopened := stdlib.OpenDB(*cfg)
	t.Cleanup(func() { _ = reopened.Close() })
	opened, err := initializePostgresProvider(t.Context(), reopened)
	if err != nil {
		t.Fatal(err)
	}
	checkTransportUpgrade(t, opened)
	check(t, opened, func() (Provider, error) {
		return initializePostgresProvider(t.Context(), stdlib.OpenDB(*cfg))
	})
}
