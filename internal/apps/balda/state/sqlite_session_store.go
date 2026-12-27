package state

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"
)

type sqliteSessionStore struct {
	db *sql.DB
}

func (s *sqliteSessionStore) Upsert(ctx context.Context, record SessionRecord) error {
	return upsertSession(ctx, newSQLiteUserStore(s.db), record)
}

func telegramAddressColumns(record SessionRecord) (int64, int64) {
	if strings.TrimSpace(record.ChannelType) != ChannelTypeTelegram {
		return 0, 0
	}

	chatIDRaw, topicIDRaw, ok := strings.Cut(strings.TrimSpace(record.AddressKey), ":")
	if !ok {
		return 0, 0
	}
	chatID, err := strconv.ParseInt(strings.TrimSpace(chatIDRaw), 10, 64)
	if err != nil {
		return 0, 0
	}
	topicID, err := strconv.ParseInt(strings.TrimSpace(topicIDRaw), 10, 64)
	if err != nil {
		return 0, 0
	}
	return chatID, topicID
}

func (s *sqliteSessionStore) GetByAddress(ctx context.Context, integrationID, channelType, addressKey string) (SessionRecord, bool, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT session_id, user_id, integration_id, channel_type, address_key, address_json, agent_name, workspace_dir, branch_name, runtime_snapshot_id, COALESCE(provider_binding_json,''), archive_id, runtime_generation, requested_model, effective_model, runtime_outcome, status
		FROM balda_session_metadata
		WHERE integration_id = ? AND channel_type = ? AND address_key = ?`,
		integrationID, strings.TrimSpace(channelType), strings.TrimSpace(addressKey),
	)

	var record SessionRecord
	if err := row.Scan(
		&record.SessionID,
		&record.UserID,
		&record.IntegrationID,
		&record.ChannelType,
		&record.AddressKey,
		&record.AddressJSON,
		&record.AgentName,
		&record.WorkspaceDir,
		&record.BranchName,
		&record.RuntimeSnapshotID,
		&record.ProviderBindingJSON,
		&record.ArchiveID,
		&record.RuntimeGeneration,
		&record.RequestedModel,
		&record.EffectiveModel,
		&record.RuntimeOutcome,
		&record.Status,
	); err != nil {
		if err == sql.ErrNoRows {
			return SessionRecord{}, false, nil
		}
		return SessionRecord{}, false, fmt.Errorf("get balda session by address: %w", err)
	}

	return record, true, nil
}

func (s *sqliteSessionStore) GetBySessionID(ctx context.Context, sessionID string) (SessionRecord, bool, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT session_id, user_id, integration_id, channel_type, address_key, address_json, agent_name, workspace_dir, branch_name, runtime_snapshot_id, COALESCE(provider_binding_json,''), archive_id, runtime_generation, requested_model, effective_model, runtime_outcome, status
		FROM balda_session_metadata
		WHERE session_id = ?`,
		strings.TrimSpace(sessionID),
	)

	var record SessionRecord
	if err := row.Scan(
		&record.SessionID,
		&record.UserID,
		&record.IntegrationID,
		&record.ChannelType,
		&record.AddressKey,
		&record.AddressJSON,
		&record.AgentName,
		&record.WorkspaceDir,
		&record.BranchName,
		&record.RuntimeSnapshotID,
		&record.ProviderBindingJSON,
		&record.ArchiveID,
		&record.RuntimeGeneration,
		&record.RequestedModel,
		&record.EffectiveModel,
		&record.RuntimeOutcome,
		&record.Status,
	); err != nil {
		if err == sql.ErrNoRows {
			return SessionRecord{}, false, nil
		}
		return SessionRecord{}, false, fmt.Errorf("get balda session by session_id: %w", err)
	}

	return record, true, nil
}

func (s *sqliteSessionStore) DeleteBySessionID(ctx context.Context, sessionID string) error {
	trimmed := strings.TrimSpace(sessionID)
	if trimmed == "" {
		return nil
	}

	if _, err := s.db.ExecContext(ctx, `
		DELETE FROM balda_session_metadata
		WHERE session_id = ?`,
		trimmed,
	); err != nil {
		return fmt.Errorf("delete balda session %q: %w", trimmed, err)
	}
	return nil
}

func (s *sqliteSessionStore) List(ctx context.Context) ([]SessionRecord, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT session_id, user_id, integration_id, channel_type, address_key, address_json, agent_name, workspace_dir, branch_name, runtime_snapshot_id, COALESCE(provider_binding_json,''), archive_id, runtime_generation, requested_model, effective_model, runtime_outcome, status
		FROM balda_session_metadata
		ORDER BY updated_at DESC`)
	if err != nil {
		return nil, fmt.Errorf("list balda sessions: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make([]SessionRecord, 0)
	for rows.Next() {
		var record SessionRecord
		if err := rows.Scan(
			&record.SessionID,
			&record.UserID,
			&record.IntegrationID,
			&record.ChannelType,
			&record.AddressKey,
			&record.AddressJSON,
			&record.AgentName,
			&record.WorkspaceDir,
			&record.BranchName,
			&record.RuntimeSnapshotID,
			&record.ProviderBindingJSON,
			&record.ArchiveID,
			&record.RuntimeGeneration,
			&record.RequestedModel,
			&record.EffectiveModel,
			&record.RuntimeOutcome,
			&record.Status,
		); err != nil {
			return nil, fmt.Errorf("scan balda session: %w", err)
		}
		out = append(out, record)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate balda sessions: %w", err)
	}

	return out, nil
}
