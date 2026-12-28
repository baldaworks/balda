//go:build integration && sqlite

package state

import "testing"

func TestSQLiteJobProviderMigration(t *testing.T) {
	db, migrations := sqliteMigrationDB(t, sqlitePathAt(t, 85))
	checkJobProviderMigration(t, db, migrations, 85)
}
