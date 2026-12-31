package state

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/integrationcmd"
)

func (s *sqlIntegrationStore) Imported(ctx context.Context) (bool, error) {
	var imported bool
	if err := s.users.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM balda_integration_imports WHERE version=1)`).Scan(&imported); err != nil {
		return false, integrationcmd.ErrUnavailable
	}
	return imported, nil
}

// ImportOrigins claims the marker as its first write. SQLite serializes the
// writer and Postgres waits on the unique index. The marker becomes visible
// only when every reference, cursor and credential has committed.
func (s *sqlIntegrationStore) ImportOrigins(ctx context.Context, origins []integrationcmd.Origin) (bool, error) {
	tx, err := s.users.begin(ctx)
	if err != nil {
		return false, integrationcmd.ErrUnavailable
	}
	defer func() { _ = tx.Rollback() }()
	result, err := tx.ExecContext(ctx, s.users.bind(`INSERT INTO balda_integration_imports(version,completed_at)
        VALUES(1,?) ON CONFLICT(version) DO NOTHING`), time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		return false, integrationcmd.ErrUnavailable
	}
	count, err := result.RowsAffected()
	if err != nil {
		return false, integrationcmd.ErrUnavailable
	}
	if count == 0 {
		return false, nil
	}
	var occupied bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM balda_integrations)`).Scan(&occupied); err != nil {
		return false, integrationcmd.ErrUnavailable
	}
	if occupied {
		return false, integrationcmd.ErrConflict
	}
	for _, origin := range origins {
		if err := s.writeOrigin(ctx, tx, origin); err != nil {
			return false, err
		}
	}
	if err := s.checkOrigins(ctx, tx); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, integrationcmd.ErrUnavailable
	}
	return true, nil
}

func (s *sqlIntegrationStore) writeOrigin(ctx context.Context, tx *sql.Tx, o integrationcmd.Origin) error {
	r := o.Record
	if r.AccountKey != "" || r.Deleted || len(o.Credentials) == 0 {
		return integrationcmd.ErrConflict
	}
	if err := s.insert(ctx, tx, r, o.Credentials); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, s.users.bind(`INSERT INTO balda_integration_origins(channel_type,integration_id) VALUES(?,?)`), r.ChannelType, r.ID); err != nil {
		return integrationcmd.ErrConflict
	}
	for _, query := range []string{
		`UPDATE balda_session_metadata SET integration_id=? WHERE integration_id='' AND channel_type=?`,
		`UPDATE balda_binding_invitations SET integration_id=? WHERE integration_id='' AND channel_type=?`,
		`UPDATE balda_managed_aliases SET integration_id=? WHERE integration_id='' AND locator_ref LIKE (? || ':%')`,
		`UPDATE balda_scheduled_jobs SET integration_id=? WHERE integration_id='' AND channel_type=?`,
		`UPDATE balda_scheduled_jobs SET report_to_integration_id=? WHERE report_to_integration_id='' AND report_to_channel_type=?`,
	} {
		if _, err := tx.ExecContext(ctx, s.users.bind(query), r.ID, r.ChannelType); err != nil {
			return integrationcmd.ErrUnavailable
		}
	}
	if err := s.scopeArchives(ctx, tx, r); err != nil {
		return err
	}
	if r.ChannelType == channelSlackAgent {
		scope, err := s.previousWorkspace(ctx, tx)
		if err != nil {
			return err
		}
		o.SubjectScope = scope
	}
	if o.SubjectScope != "" {
		if err := s.scopeGrants(ctx, tx, r.ID, r.ChannelType, o.SubjectScope); err != nil {
			return err
		}
	}
	if r.ChannelType == channelTelegram {
		if _, err := tx.ExecContext(ctx, s.users.bind(`INSERT INTO balda_telegram_offsets(bot_key,"offset",updated_at)
            SELECT ?,"offset",updated_at FROM balda_telegram_offsets WHERE bot_key=?`), "integration:"+string(r.ID), defaultBaldaBotOffsetKey); err != nil {
			return integrationcmd.ErrConflict
		}
	}
	return nil
}

func (s *sqlIntegrationStore) scopeArchives(ctx context.Context, tx *sql.Tx, r integrationcmd.Record) error {
	sessions := `UPDATE balda_archive_sessions SET integration_id=?,record_json=json_set(record_json,'$.Location.IntegrationID',?)
        WHERE integration_id='' AND channel_type=?`
	intents := `UPDATE balda_archive_lifecycle_intents SET integration_id=?,record_json=json_set(record_json,'$.Session.Location.IntegrationID',?)
        WHERE integration_id='' AND channel_type=?`
	if s.users.forUpdate != "" {
		sessions = `UPDATE balda_archive_sessions SET integration_id=?,record_json=jsonb_set(record_json::jsonb,'{Location,IntegrationID}',to_jsonb(?::text))::text
            WHERE integration_id='' AND channel_type=?`
		intents = `UPDATE balda_archive_lifecycle_intents SET integration_id=?,record_json=jsonb_set(record_json::jsonb,'{Session,Location,IntegrationID}',to_jsonb(?::text))::text
            WHERE integration_id='' AND channel_type=?`
	}
	for _, q := range []string{sessions, intents} {
		if _, err := tx.ExecContext(ctx, s.users.bind(q), r.ID, string(r.ID), r.ChannelType); err != nil {
			return integrationcmd.ErrUnavailable
		}
	}
	return nil
}

// Every old address must have one owner. Never let an orphan fall through
// to the first connection an administrator happens to create later.
func (s *sqlIntegrationStore) checkOrigins(ctx context.Context, tx *sql.Tx) error {
	var orphan bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(
        SELECT 1 FROM (
            SELECT channel_type FROM balda_session_metadata
            UNION ALL SELECT channel_type FROM balda_archive_sessions
            UNION ALL SELECT channel_type FROM balda_archive_lifecycle_intents
            UNION ALL SELECT channel_type FROM balda_user_bindings
            UNION ALL SELECT channel_type FROM balda_binding_invitations WHERE consumed_at='' AND revoked_at=''
            UNION ALL SELECT channel_type FROM balda_scheduled_jobs WHERE deleted=0
            UNION ALL SELECT report_to_channel_type FROM balda_scheduled_jobs WHERE deleted=0 AND report_to_enabled=1
            UNION ALL SELECT 'telegram' FROM balda_telegram_offsets WHERE bot_key='balda-default'
        ) AS legacy
        WHERE legacy.channel_type IN ('telegram','slackagent','mattermost','zulip')
        AND NOT EXISTS(SELECT 1 FROM balda_integration_origins o WHERE o.channel_type=legacy.channel_type)
    ) OR EXISTS(SELECT 1 FROM balda_managed_aliases WHERE deleted=0 AND integration_id='')`).Scan(&orphan)
	if err != nil {
		return integrationcmd.ErrUnavailable
	}
	if orphan {
		return integrationcmd.ErrConflict
	}
	return nil
}

func (s *sqlIntegrationStore) scopeGrants(ctx context.Context, tx *sql.Tx, id integrationcmd.ID, channel, scope string) error {
	if _, err := tx.ExecContext(ctx, s.users.bind(`INSERT INTO balda_binding_subjects(channel_type,subject_scope,principal,user_id)
        SELECT channel_type,?,principal,user_id FROM balda_user_bindings WHERE channel_type=? AND integration_id=''`), scope, channel); err != nil {
		return integrationcmd.ErrConflict
	}
	if _, err := tx.ExecContext(ctx, s.users.bind(`UPDATE balda_user_bindings SET integration_id=?,subject_scope=?
        WHERE channel_type=? AND integration_id=''`), id, scope, channel); err != nil {
		return integrationcmd.ErrConflict
	}
	return nil
}

// The previous Slack principal was stored as workspace:user. An installation
// with multiple workspace prefixes cannot be assigned to a single bot.
func (s *sqlIntegrationStore) previousWorkspace(ctx context.Context, tx *sql.Tx) (string, error) {
	rows, err := tx.QueryContext(ctx, s.users.bind(`SELECT principal FROM balda_user_bindings WHERE channel_type=? AND integration_id=''`), channelSlackAgent)
	if err != nil {
		return "", integrationcmd.ErrUnavailable
	}
	defer func() { _ = rows.Close() }()
	var scope string
	for rows.Next() {
		var principal string
		if err := rows.Scan(&principal); err != nil {
			return "", integrationcmd.ErrUnavailable
		}
		workspace, user, ok := strings.Cut(principal, ":")
		if !ok || user == "" || workspace == "" || (scope != "" && scope != workspace) {
			return "", integrationcmd.ErrConflict
		}
		scope = workspace
	}
	if rows.Err() != nil {
		return "", integrationcmd.ErrUnavailable
	}
	return scope, nil
}

// ConfirmOrigin binds the verified account once at activation. Offline
// workspace grants stay inaccessible until the account has been verified.
func (s *sqlIntegrationStore) ConfirmOrigin(ctx context.Context, rev integrationcmd.Revision, key, scope string) error {
	if key == "" || scope == "" {
		return integrationcmd.ErrIdentity
	}
	tx, err := s.users.begin(ctx)
	if err != nil {
		return integrationcmd.ErrUnavailable
	}
	defer func() { _ = tx.Rollback() }()
	var channel string
	err = tx.QueryRowContext(ctx, s.users.bind(`SELECT channel_type FROM balda_integration_origins WHERE integration_id=?`), rev.ID).Scan(&channel)
	if err != nil {
		return integrationcmd.ErrIdentity
	}
	result, err := tx.ExecContext(ctx, s.users.bind(`UPDATE balda_integrations SET account_key=? WHERE integration_id=?
        AND version=? AND enabled=1 AND deleted=0 AND account_key IS NULL`), key, rev.ID, rev.Version)
	if err := checkIntegrationWrite(result, err); err != nil {
		return err
	}
	var conflict bool
	if err := tx.QueryRowContext(ctx, s.users.bind(`SELECT EXISTS(SELECT 1 FROM balda_user_bindings
        WHERE integration_id=? AND subject_scope<>?)`), rev.ID, scope).Scan(&conflict); err != nil {
		return integrationcmd.ErrUnavailable
	}
	if conflict {
		return integrationcmd.ErrIdentity
	}
	if err := tx.Commit(); err != nil {
		return integrationcmd.ErrUnavailable
	}
	return nil
}

func (s *sqlIntegrationStore) OriginalRoutes(ctx context.Context) ([]integrationcmd.OriginalRoute, error) {
	rows, err := s.users.db.QueryContext(ctx, `SELECT o.channel_type,o.integration_id,COALESCE(c.endpoint,'')
        FROM balda_integration_origins o LEFT JOIN balda_confirmed_callbacks c ON c.integration_id=o.integration_id`)
	if err != nil {
		return nil, integrationcmd.ErrUnavailable
	}
	defer func() { _ = rows.Close() }()
	var routes []integrationcmd.OriginalRoute
	for rows.Next() {
		var r integrationcmd.OriginalRoute
		if err := rows.Scan(&r.ChannelType, &r.ID, &r.ConfirmedEndpoint); err != nil {
			return nil, integrationcmd.ErrUnavailable
		}
		routes = append(routes, r)
	}
	if rows.Err() != nil {
		return nil, integrationcmd.ErrUnavailable
	}
	return routes, nil
}

func (s *sqlIntegrationStore) ConfirmCallback(ctx context.Context, id integrationcmd.ID, endpoint string) error {
	if _, err := s.users.db.ExecContext(ctx, s.users.bind(`INSERT INTO balda_confirmed_callbacks(integration_id,endpoint)
        VALUES(?,?) ON CONFLICT DO NOTHING`), id, endpoint); err != nil {
		return integrationcmd.ErrUnavailable
	}
	return nil
}

// PinLegacyProviders completes the SQL migration after both YAML imports.
// A committed marker also preserves deliberate inheritance on future starts.
func (s *sqlIntegrationStore) PinLegacyProviders(ctx context.Context) error {
	tx, err := s.users.begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	result, err := tx.ExecContext(ctx, s.users.bind(`INSERT INTO balda_integration_imports(version,completed_at)
 VALUES(2,?) ON CONFLICT(version) DO NOTHING`), time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 0 {
		if _, err = tx.ExecContext(ctx, `UPDATE balda_integrations
 SET provider_id = (SELECT default_provider_id FROM balda_provider_state WHERE singleton=1)
 WHERE deleted=0 AND provider_id IS NULL`); err != nil {
			return err
		}
	}
	return tx.Commit()
}
