//go:build integration && postgres

package state

import "testing"

func TestPostgresJobProviderMigration(t *testing.T) {
	db, migrations := newPostgresScheduleRunCloseMigrationDB(t)
	checkJobProviderMigration(t, db, migrations, 50)
}
