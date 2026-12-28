package state

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"io/fs"

	"github.com/pressly/goose/v3"
)

//go:embed migrations/*.sql
var baldaMigrationsFS embed.FS

var requiredBaldaStateTables = []string{
	"balda_app_kv",
	"balda_integrations",
	"balda_integration_secrets",
	"balda_integration_origins",
	"balda_integration_imports",
	"balda_session_metadata",
	"balda_turn_status",
	"balda_telegram_offsets",
	"balda_collaborators",
	"balda_runtime_app_state",
	"balda_runtime_user_state",
	"balda_runtime_sessions",
	"balda_runtime_events",
	"balda_scheduled_jobs",
	"balda_schedule_runs",
	"balda_webhook_routes",
	"balda_managed_aliases",
	"execution_jobs",
	"execution_job_events",
	"execution_job_event_outbox",
	"execution_delivery_outbox",
	"execution_agent_steps",
	"balda_questions",
	"session_memory_ingress_outbox",
	"session_memory_ingress_audit",
	"balda_plugin_revisions",
	"balda_plugin_installs",
	"balda_plugin_activation_intents",
	"balda_users",
	"balda_installation",
	"balda_core_service_accounts",
	"balda_user_bindings",
	"balda_binding_subjects",
	"balda_user_binding_claims",
	"balda_backoffice_sessions",
	"balda_backoffice_refresh_tokens",
	"balda_security_audit_events",
	"balda_user_migrations",
	"balda_mfa_profiles",
	"balda_mfa_credentials",
	"balda_mfa_ceremonies",
	"balda_mcp_connections",
	"balda_mcp_revisions",
	"balda_mcp_grants",
	"balda_provider_state",
	"balda_provider_records",
	"balda_provider_revisions",
	"balda_runtime_operations",
}

func migrate(ctx context.Context, db *sql.DB) error {
	registerBaldaGoMigrations()

	migrationsDir, err := fs.Sub(baldaMigrationsFS, "migrations")
	if err != nil {
		return fmt.Errorf("open balda migrations fs: %w", err)
	}

	provider, err := goose.NewProvider(goose.DialectSQLite3, db, migrationsDir)
	if err != nil {
		return fmt.Errorf("create balda migration provider: %w", err)
	}

	if _, err := provider.Up(ctx); err != nil {
		return fmt.Errorf("apply balda migrations: %w", err)
	}
	if err := validateBaldaSQLiteSchema(ctx, db); err != nil {
		return err
	}
	return nil
}

func validateBaldaSQLiteSchema(ctx context.Context, db *sql.DB) error {
	for _, table := range requiredBaldaStateTables {
		exists, err := sqliteTableExists(ctx, db, table)
		if err != nil {
			return fmt.Errorf("inspect %s table: %w", table, err)
		}
		if !exists {
			return fmt.Errorf("balda state schema missing %s; back up and delete the Balda state database, then run balda init again", table)
		}
	}
	return nil
}

func sqliteTableExists(ctx context.Context, db *sql.DB, name string) (bool, error) {
	var exists int
	err := db.QueryRowContext(ctx, `
		SELECT 1
		FROM sqlite_master
		WHERE type = 'table' AND name = ?
		LIMIT 1`,
		name,
	).Scan(&exists)
	if err != nil {
		if err == sql.ErrNoRows {
			return false, nil
		}
		return false, err
	}
	return true, nil
}
