//go:build integration && sqlite

package state

import "testing"

func TestSQLitePasskeyLoginMigration(t *testing.T) {
	db, migrations := newScheduleRunCloseMigrationDB(t)
	db.SetMaxOpenConns(1)
	checkPasskeyLoginMigration(t, migrations, 84, newSQLiteUserStore(db))
}
