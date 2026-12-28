//go:build integration && sqlite

package state

import "testing"

func TestSQLiteWebhookSlugMigrationPreservesData(t *testing.T) {
	const previous = 60
	db, provider := sqliteMigrationDB(t, sqlitePathAt(t, previous))
	checkWebhookSlugMigration(t, db, provider, previous, 61, func(q string) string { return q }, `SELECT count(*) FROM sqlite_master WHERE type = 'index' AND name = 'idx_balda_webhook_routes_active_path'`)
}
