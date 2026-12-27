//go:build integration && postgres

package state

import "testing"

func TestPostgresPasskeyLoginMigration(t *testing.T) {
	db, migrations := newPostgresScheduleRunCloseMigrationDB(t)
	checkPasskeyLoginMigration(t, migrations, 49, newPostgresUserStore(db))
}
