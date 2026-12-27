//go:build integration && sqlite

package state

import "testing"

func TestSQLiteJobProviderMigration(t *testing.T) {
	db, migrations := newScheduleRunCloseMigrationDB(t)
	checkJobProviderMigration(t, db, migrations, 85)
}
