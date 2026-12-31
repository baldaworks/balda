//go:build integration && (sqlite || postgres)

package state

import (
	"database/sql"
	"testing"

	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/require"
)

func checkIntegrationProviderMigration(t *testing.T, db *sql.DB, migrations *goose.Provider, previous int64) {
	t.Helper()
	ctx := t.Context()
	_, err := migrations.UpTo(ctx, previous)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `UPDATE balda_provider_state SET default_provider_id='alpha' WHERE singleton=1`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO balda_integrations(integration_id,channel_type,display_name,settings_json,enabled,version)
 VALUES ('02c6074d-6a2e-4ade-afd1-52ce2d229ed0','telegram','Support','{}',0,3)`)
	require.NoError(t, err)
	_, err = migrations.Up(ctx)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `UPDATE balda_provider_state SET default_provider_id='beta' WHERE singleton=1`)
	require.NoError(t, err)
	var id string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT provider_id FROM balda_integrations WHERE version=3 AND enabled=0`).Scan(&id))
	require.Equal(t, "alpha", id)
}
