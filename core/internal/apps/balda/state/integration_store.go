package state

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/baldaworks/balda/core/internal/apps/balda/integrationcmd"
	"github.com/google/uuid"
)

// IntegrationStore persists desired state and sealed credentials only.
type IntegrationStore interface {
	CheckAuthority(ctx context.Context, actor integrationcmd.Authority) error
	Commit(ctx context.Context, change integrationcmd.Mutation) error
	CredentialsFor(ctx context.Context, revision integrationcmd.Revision) ([]integrationcmd.ProtectedCredential, error)
	OriginalRoutes(ctx context.Context) ([]integrationcmd.OriginalRoute, error)
	ConfirmCallback(ctx context.Context, id integrationcmd.ID, endpoint string) error
	PinLegacyProviders(ctx context.Context) error
	ConversationProvider(ctx context.Context, id string) (string, error)
	Imported(ctx context.Context) (bool, error)
	ImportOrigins(ctx context.Context, origins []integrationcmd.Origin) (bool, error)
	ConfirmOrigin(ctx context.Context, rev integrationcmd.Revision, key, scope string) error
	List(ctx context.Context) ([]integrationcmd.Record, error)
	Get(ctx context.Context, id integrationcmd.ID) (integrationcmd.Record, error)
	Destinations(ctx context.Context, channel string) (integrationcmd.DestinationSet, error)
	Create(ctx context.Context, record integrationcmd.Record, credentials []integrationcmd.ProtectedCredential) error
	SetEnabled(ctx context.Context, change integrationcmd.SetEnabled) (integrationcmd.Revision, error)
	Credentials(ctx context.Context) ([]integrationcmd.ProtectedCredential, error)
}

type sqlIntegrationStore struct {
	users *sqlUserStore
}

func (s *sqlIntegrationStore) Create(ctx context.Context, record integrationcmd.Record, credentials []integrationcmd.ProtectedCredential) error {
	// Ordinary creation requires a confirmed account. Only the offline importer
	// may call insert directly with an unresolved identity.
	if record.AccountKey == "" {
		return integrationcmd.ErrUnavailable
	}
	tx, err := s.users.begin(ctx)
	if err != nil {
		return integrationcmd.ErrUnavailable
	}
	defer func() { _ = tx.Rollback() }()
	if err := s.insert(ctx, tx, record, credentials); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return integrationcmd.ErrUnavailable
	}
	return nil
}

// insert also accepts the transaction that records the configuration import.
func (s *sqlIntegrationStore) insert(ctx context.Context, tx *sql.Tx, record integrationcmd.Record, credentials []integrationcmd.ProtectedCredential) error {
	id, err := uuid.Parse(string(record.ID))
	if err != nil || id == uuid.Nil || id.String() != string(record.ID) {
		return integrationcmd.ErrUnavailable
	}
	if record.Version != 1 || !json.Valid([]byte(record.SettingsJSON)) {
		return integrationcmd.ErrUnavailable
	}
	result, err := tx.ExecContext(ctx, s.users.bind(`INSERT INTO balda_integrations
		(integration_id, channel_type, account_key, display_name, settings_json, provider_id, enabled, version)
		VALUES (?, ?, NULLIF(?, ''), ?, ?, NULLIF(?, ''), ?, 1) ON CONFLICT DO NOTHING`),
		record.ID, record.ChannelType, record.AccountKey, record.DisplayName, record.SettingsJSON, record.ProviderID, boolInt(record.Enabled))
	if err := checkIntegrationWrite(result, err); err != nil {
		return err
	}
	for _, credential := range credentials {
		if credential.ID != record.ID {
			return integrationcmd.ErrUnavailable
		}
		if _, err := tx.ExecContext(ctx, s.users.bind(`INSERT INTO balda_integration_secrets
			(integration_id, purpose, ciphertext) VALUES (?, ?, ?)`),
			record.ID, credential.Purpose, credential.Ciphertext); err != nil {
			return integrationcmd.ErrUnavailable
		}
	}
	return nil
}

func (s *sqlIntegrationStore) SetEnabled(ctx context.Context, change integrationcmd.SetEnabled) (integrationcmd.Revision, error) {
	expected := change.Expected
	result, err := s.users.db.ExecContext(ctx, s.users.bind(`UPDATE balda_integrations
		SET enabled = ?, version = version + 1
		WHERE integration_id = ? AND version = ? AND deleted = 0`),
		boolInt(change.Enabled), expected.ID, expected.Version)
	if err := checkIntegrationWrite(result, err); err != nil {
		return integrationcmd.Revision{}, err
	}
	return integrationcmd.Revision{ID: expected.ID, Version: expected.Version + 1}, nil
}

func checkIntegrationWrite(result sql.Result, err error) error {
	if err != nil {
		return integrationcmd.ErrUnavailable
	}
	count, err := result.RowsAffected()
	if err != nil {
		return integrationcmd.ErrUnavailable
	}
	if count != 1 {
		return integrationcmd.ErrConflict
	}
	return nil
}

func (s *sqlIntegrationStore) Credentials(ctx context.Context) ([]integrationcmd.ProtectedCredential, error) {
	rows, err := s.users.db.QueryContext(ctx, `SELECT integration_id, purpose, ciphertext
		FROM balda_integration_secrets ORDER BY integration_id, purpose`)
	return scanCredentials(rows, err)
}

func (s *sqlIntegrationStore) CredentialsFor(ctx context.Context, rev integrationcmd.Revision) ([]integrationcmd.ProtectedCredential, error) {
	rows, err := s.users.db.QueryContext(ctx, s.users.bind(`SELECT s.integration_id,s.purpose,s.ciphertext
        FROM balda_integration_secrets s JOIN balda_integrations i ON i.integration_id=s.integration_id
        WHERE s.integration_id=? AND i.version=? AND i.deleted=0`), rev.ID, rev.Version)
	return scanCredentials(rows, err)
}

func scanCredentials(rows *sql.Rows, err error) ([]integrationcmd.ProtectedCredential, error) {
	if err != nil {
		return nil, integrationcmd.ErrUnavailable
	}
	defer func() { _ = rows.Close() }()
	var records []integrationcmd.ProtectedCredential
	for rows.Next() {
		var record integrationcmd.ProtectedCredential
		if err := rows.Scan(&record.ID, &record.Purpose, &record.Ciphertext); err != nil {
			return nil, integrationcmd.ErrUnavailable
		}
		records = append(records, record)
	}
	if rows.Err() != nil {
		return nil, integrationcmd.ErrUnavailable
	}
	return records, nil
}

// Destinations returns the import marker even when all connections were removed.
func (s *sqlIntegrationStore) Destinations(ctx context.Context, channel string) (integrationcmd.DestinationSet, error) {
	rows, err := s.users.db.QueryContext(ctx, s.users.bind(`
		SELECT EXISTS(SELECT 1 FROM balda_integration_imports),
		       COALESCE(o.integration_id, ''), COALESCE(i.integration_id, ''), COALESCE(i.enabled, 0)
		FROM (SELECT 1 AS anchor) AS singleton
		LEFT JOIN balda_integration_origins o ON o.channel_type = ?
		LEFT JOIN balda_integrations i ON i.channel_type = ? AND i.deleted = 0
		ORDER BY i.integration_id`), channel, channel)
	if err != nil {
		return integrationcmd.DestinationSet{}, integrationcmd.ErrUnavailable
	}
	defer func() { _ = rows.Close() }()
	var set integrationcmd.DestinationSet
	for rows.Next() {
		var item integrationcmd.Destination
		if err := rows.Scan(&set.Imported, &set.OriginID, &item.ID, &item.Enabled); err != nil {
			return integrationcmd.DestinationSet{}, integrationcmd.ErrUnavailable
		}
		if item.ID != "" {
			set.Connections = append(set.Connections, item)
		}
	}
	if rows.Err() != nil {
		return integrationcmd.DestinationSet{}, integrationcmd.ErrUnavailable
	}
	return set, nil
}

const integrationSelect = `SELECT integration_id,version,channel_type,COALESCE(account_key,''),display_name,settings_json,COALESCE(provider_id,''),enabled,deleted FROM balda_integrations`

func scanIntegration(row interface{ Scan(dest ...any) error }) (integrationcmd.Record, error) {
	var rec integrationcmd.Record
	if err := row.Scan(&rec.ID, &rec.Version, &rec.ChannelType, &rec.AccountKey, &rec.DisplayName, &rec.SettingsJSON, &rec.ProviderID, &rec.Enabled, &rec.Deleted); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return integrationcmd.Record{}, integrationcmd.ErrNotFound
		}
		return integrationcmd.Record{}, integrationcmd.ErrUnavailable
	}
	return rec, nil
}

// Get includes tombstones so a committed deletion can fence a late activation.
func (s *sqlIntegrationStore) Get(ctx context.Context, id integrationcmd.ID) (integrationcmd.Record, error) {
	return scanIntegration(s.users.db.QueryRowContext(ctx, s.users.bind(integrationSelect+" WHERE integration_id = ?"), id))
}

func (s *sqlIntegrationStore) List(ctx context.Context) ([]integrationcmd.Record, error) {
	rows, err := s.users.db.QueryContext(ctx, integrationSelect+" ORDER BY integration_id")
	if err != nil {
		return nil, integrationcmd.ErrUnavailable
	}
	defer func() { _ = rows.Close() }()
	var records []integrationcmd.Record
	for rows.Next() {
		rec, err := scanIntegration(rows)
		if err != nil {
			return nil, err
		}
		records = append(records, rec)
	}
	if rows.Err() != nil {
		return nil, integrationcmd.ErrUnavailable
	}
	return records, nil
}

func (s *sqlIntegrationStore) ConversationProvider(ctx context.Context, id string) (string, error) {
	var selection string
	err := s.users.db.QueryRowContext(ctx, s.users.bind(`SELECT COALESCE(provider_id,'') FROM balda_integrations WHERE integration_id = ? AND deleted = 0`), id).Scan(&selection)
	if err != nil {
		return "", integrationcmd.ErrUnavailable
	}
	return selection, nil
}
