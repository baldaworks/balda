//go:build integration && sqlite

package state

import "testing"

func TestSQLitePasskeyLoginMigration(t *testing.T) {
	db, migrations := sqliteMigrationDB(t, sqlitePathAt(t, 84))
	db.SetMaxOpenConns(1)
	checkPasskeyLoginMigration(t, migrations, 84, newSQLiteUserStore(db))
}
