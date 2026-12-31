//go:build integration && sqlite

package state

import "testing"

func TestSQLiteIntegrationProviderMigration(t *testing.T) {
	db, migrations := sqliteMigrationDB(t, sqlitePathAt(t, 89))
	checkIntegrationProviderMigration(t, db, migrations, 89)
}
