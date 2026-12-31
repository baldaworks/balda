package state

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/baldaworks/balda/core/internal/apps/balda/integrationcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
	"github.com/google/uuid"
)

func integrationActor(a integrationcmd.Authority) browserAuthority {
	return browserAuthority{serviceAccountDigest: a.ServiceAccountDigest, userID: a.UserID, sessionID: a.SessionID,
		userVersion: a.UserVersion, credentialVersion: a.CredentialVersion, mfaVersion: a.MFAVersion, sessionVersion: a.SessionVersion, at: a.At}
}

func integrationAccessError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, usercmd.ErrConflict):
		return integrationcmd.ErrConflict
	case errors.Is(err, usercmd.ErrForbidden), errors.Is(err, usercmd.ErrSessionUnavailable), errors.Is(err, usercmd.ErrNotFound):
		return integrationcmd.ErrForbidden
	default:
		return integrationcmd.ErrUnavailable
	}
}

func (s *sqlIntegrationStore) CheckAuthority(ctx context.Context, a integrationcmd.Authority) error {
	tx, err := s.users.begin(ctx)
	if err != nil {
		return integrationcmd.ErrUnavailable
	}
	defer func() { _ = tx.Rollback() }()
	_, err = s.users.checkBrowserAuthority(ctx, tx, integrationActor(a))
	return integrationAccessError(err)
}

// Commit rechecks the administrator after the network probe. The revision,
// secrets and safe audit entry change in one transaction.
func (s *sqlIntegrationStore) Commit(ctx context.Context, m integrationcmd.Mutation) error {
	tx, err := s.users.begin(ctx)
	if err != nil {
		return integrationcmd.ErrUnavailable
	}
	defer func() { _ = tx.Rollback() }()
	a := integrationActor(m.Authority)
	locked, err := s.users.checkBrowserAuthority(ctx, tx, a)
	if err != nil {
		return integrationAccessError(err)
	}
	if err := s.writeChange(ctx, tx, m); err != nil {
		return err
	}
	audit := usercmd.AuditEvent{ID: uuid.NewString(), Action: usercmd.AuditActionIntegrationChanged, Outcome: usercmd.AuditOutcomeSucceeded,
		ActorUserID: a.userID, ActorSessionID: a.sessionID, TargetType: usercmd.AuditTargetIntegration, TargetID: string(m.Record.ID),
		Source: "core", Reason: string(m.Action), OccurredAt: a.at}
	if err := s.users.insertAudit(ctx, tx, audit); err != nil {
		return integrationcmd.ErrUnavailable
	}
	if err := locked.checkTime(a); err != nil {
		return integrationAccessError(err)
	}
	if err := tx.Commit(); err != nil {
		return integrationcmd.ErrUnavailable
	}
	return nil
}

func (s *sqlIntegrationStore) writeChange(ctx context.Context, tx *sql.Tx, m integrationcmd.Mutation) error {
	r := m.Record
	if m.Action == integrationcmd.Create {
		if r.AccountKey == "" || len(m.Credentials) == 0 {
			return integrationcmd.ErrUnavailable
		}
		err := s.insert(ctx, tx, r, m.Credentials)
		if errors.Is(err, integrationcmd.ErrConflict) {
			return integrationcmd.ErrDuplicate
		}
		return err
	}
	if r.ID != m.Expected.ID || r.Version != m.Expected.Version+1 {
		return integrationcmd.ErrConflict
	}
	var res sql.Result
	var err error
	switch m.Action {
	case integrationcmd.Select:
		res, err = tx.ExecContext(ctx, s.users.bind(`UPDATE balda_integrations SET enabled=?,version=version+1
        WHERE integration_id=? AND version=? AND deleted=0`), boolInt(r.Enabled), r.ID, m.Expected.Version)
	case integrationcmd.Delete:
		res, err = tx.ExecContext(ctx, s.users.bind(`UPDATE balda_integrations SET enabled=0,deleted=1,version=version+1
        WHERE integration_id=? AND version=? AND deleted=0`), r.ID, m.Expected.Version)
	case integrationcmd.Update:
		if !json.Valid([]byte(r.SettingsJSON)) || len(m.Credentials) == 0 {
			return integrationcmd.ErrUnavailable
		}
		res, err = tx.ExecContext(ctx, s.users.bind(`UPDATE balda_integrations SET enabled=?,display_name=?,settings_json=?,provider_id=NULLIF(?, ''),version=version+1
        WHERE integration_id=? AND version=? AND deleted=0 AND channel_type=? AND COALESCE(account_key,'')=?`),
			boolInt(r.Enabled), r.DisplayName, r.SettingsJSON, r.ProviderID, r.ID, m.Expected.Version, r.ChannelType, r.AccountKey)
	default:
		return integrationcmd.ErrUnavailable
	}
	if err := checkIntegrationWrite(res, err); err != nil {
		return err
	}
	if m.Action == integrationcmd.Select {
		return nil
	}
	if _, err := tx.ExecContext(ctx, s.users.bind(`DELETE FROM balda_integration_secrets WHERE integration_id=?`), r.ID); err != nil {
		return integrationcmd.ErrUnavailable
	}
	if m.Action == integrationcmd.Delete {
		return nil
	}
	for _, frame := range m.Credentials {
		if frame.ID != r.ID {
			return integrationcmd.ErrUnavailable
		}
		if _, err := tx.ExecContext(ctx, s.users.bind(`INSERT INTO balda_integration_secrets(integration_id,purpose,ciphertext) VALUES(?,?,?)`),
			r.ID, frame.Purpose, frame.Ciphertext); err != nil {
			return integrationcmd.ErrUnavailable
		}
	}
	return nil
}
