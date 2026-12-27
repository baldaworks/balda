package state

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// On conflict the existing runtime binding survives a generic upsert. Check
// the actual binding being made active, including reactivation of old rows.
func upsertSession(ctx context.Context, users *sqlUserStore, record SessionRecord) error {
	sessionID := strings.TrimSpace(record.SessionID)
	if sessionID == "" {
		return fmt.Errorf("session_id is required")
	}
	channelType := strings.TrimSpace(record.ChannelType)
	if channelType == "" {
		return fmt.Errorf("channel_type is required")
	}
	addressKey := strings.TrimSpace(record.AddressKey)
	if addressKey == "" {
		return fmt.Errorf("address_key is required")
	}
	addressJSON := strings.TrimSpace(record.AddressJSON)
	if addressJSON == "" {
		return fmt.Errorf("address_json is required")
	}

	if strings.TrimSpace(record.Status) == "" {
		record.Status = SessionStatusActive
	}
	runtimeGeneration, err := prepareSessionRuntimeMetadata(&record)
	if err != nil {
		return err
	}

	chatID, topicID := telegramAddressColumns(record)

	tx, err := users.begin(ctx)
	if err != nil {
		return users.wrapError("begin session upsert", err)
	}
	defer func() { _ = tx.Rollback() }()
	var binding string
	err = tx.QueryRowContext(ctx, users.bind(`
		INSERT INTO balda_session_metadata (
			session_id, user_id, chat_id, topic_id, integration_id, channel_type, address_key, address_json, agent_name, workspace_dir, branch_name, runtime_snapshot_id, provider_binding_json, archive_id, runtime_generation, requested_model, effective_model, runtime_outcome, status, updated_at
		)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(session_id) DO UPDATE SET
			user_id = excluded.user_id,
			chat_id = excluded.chat_id,
			topic_id = excluded.topic_id,
			channel_type = excluded.channel_type,
			address_key = excluded.address_key,
			address_json = excluded.address_json,
			agent_name = excluded.agent_name,
			workspace_dir = excluded.workspace_dir,
			branch_name = excluded.branch_name,
			status = excluded.status,
			updated_at = excluded.updated_at
		WHERE balda_session_metadata.integration_id = excluded.integration_id
		RETURNING COALESCE(provider_binding_json,'')`),
		sessionID,
		strings.TrimSpace(record.UserID),
		chatID,
		topicID,
		record.IntegrationID,
		channelType,
		addressKey,
		addressJSON,
		record.AgentName,
		record.WorkspaceDir,
		record.BranchName,
		strings.TrimSpace(record.RuntimeSnapshotID),
		nullableSessionMetadata(strings.TrimSpace(record.ProviderBindingJSON)),
		record.ArchiveID,
		runtimeGeneration,
		record.RequestedModel,
		record.EffectiveModel,
		record.RuntimeOutcome,
		record.Status,
		time.Now().UTC().Format(time.RFC3339),
	).Scan(&binding)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("session belongs to another integration")
	}
	if err != nil {
		return users.wrapError("upsert balda session", err)
	}
	if record.Status == SessionStatusActive {
		if err := requireSSHBindings(ctx, tx, users.bind, binding); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return users.wrapError("commit session upsert", err)
	}
	return nil
}
