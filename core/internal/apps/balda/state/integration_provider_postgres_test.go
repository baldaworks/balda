//go:build integration && postgres

package state

import "testing"

func TestPostgresIntegrationProviderMigration(t *testing.T) {
	db, migrations := newPostgresScheduleRunCloseMigrationDB(t)
	checkIntegrationProviderMigration(t, db, migrations, 54)
}
