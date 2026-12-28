package state

import (
	"context"
	"database/sql"
	"errors"

	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
)

// GetUserByIntegration never promotes a grant from another connection. Until
// backfill, only the permanent import owner may use a pre-upgrade binding.
func (s *sqlUserStore) GetUserByIntegration(ctx context.Context, id, channel, principal string) (usercmd.User, bool, error) {
	if id == "" {
		return usercmd.User{}, false, usercmd.ErrInvalid
	}
	return s.getUser(ctx, `EXISTS (SELECT 1 FROM balda_user_bindings b
		JOIN balda_integrations i ON i.channel_type = b.channel_type AND i.integration_id = ?
		WHERE b.user_id = u.user_id AND b.channel_type = ? AND b.principal = ?
		  AND i.enabled = 1 AND i.deleted = 0 AND i.account_key IS NOT NULL
		  AND (b.integration_id = i.integration_id OR (b.integration_id = '' AND EXISTS (
		    SELECT 1 FROM balda_integration_origins o WHERE o.integration_id = i.integration_id AND o.channel_type = b.channel_type))))`, id, channel, principal)
}

// Lock the exact verified instance inside the same transaction as the proof.
func (s *sqlUserStore) checkBindingInstance(ctx context.Context, tx *sql.Tx, i usercmd.BindingIntegration) error {
	if i.IntegrationID == "" {
		var managed bool
		if err := tx.QueryRowContext(ctx, s.bind(`SELECT EXISTS (SELECT 1 FROM balda_integration_imports)
			OR EXISTS (SELECT 1 FROM balda_integrations WHERE channel_type = ?)`), i.ChannelType).Scan(&managed); err != nil {
			return s.wrapError("check binding channel", err)
		}
		if managed {
			return usercmd.ErrBindingInvitationScope
		}
		return nil
	}
	var exists int
	err := tx.QueryRowContext(ctx, s.bind(`SELECT 1 FROM balda_integrations WHERE integration_id = ?
		AND channel_type = ? AND account_key = ? AND enabled = 1 AND deleted = 0`)+s.forUpdate, i.IntegrationID, i.ChannelType, i.Key).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return usercmd.ErrBindingInvitationScope
	}
	if err != nil {
		return s.wrapError("lock binding integration", err)
	}
	return nil
}

// The unique subject row serializes concurrent invitations for two bots on
// the same service. A second grant must refer to the same canonical user.
func (s *sqlUserStore) claimSubject(ctx context.Context, tx *sql.Tx, userID string, b usercmd.Binding) error {
	if b.IntegrationID == "" {
		return nil
	}
	// Until the importer has materialized the original grant, reject
	// overlapping proofs instead of making two users match that address.
	var overlaps bool
	if err := tx.QueryRowContext(ctx, s.bind(`SELECT EXISTS(SELECT 1 FROM balda_user_bindings b
		JOIN balda_integration_origins o ON o.channel_type = b.channel_type
		WHERE b.integration_id = '' AND b.channel_type = ? AND b.principal = ?
		  AND (o.integration_id = ? OR b.user_id <> ?))`), b.ChannelType, b.Principal, b.IntegrationID, userID).Scan(&overlaps); err != nil {
		return s.wrapError("check imported grant", err)
	}
	if overlaps {
		return usercmd.ErrBindingPrincipalInUse
	}
	if b.SubjectScope == "" {
		return usercmd.ErrBindingInvitationScope
	}
	if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO balda_binding_subjects (channel_type,subject_scope,principal,user_id)
		VALUES (?,?,?,?) ON CONFLICT DO NOTHING`), b.ChannelType, b.SubjectScope, b.Principal, userID); err != nil {
		return s.mutationError("claim binding subject", err)
	}
	var owner string
	if err := tx.QueryRowContext(ctx, s.bind(`SELECT user_id FROM balda_binding_subjects WHERE channel_type = ? AND subject_scope = ? AND principal = ?`)+s.forUpdate, b.ChannelType, b.SubjectScope, b.Principal).Scan(&owner); err != nil {
		return s.wrapError("lock binding subject", err)
	}
	if owner != userID {
		return usercmd.ErrBindingPrincipalInUse
	}
	return nil
}
