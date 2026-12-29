package state

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
)

func (s *sqlUserStore) CreatePasskeyLogin(ctx context.Context, login usercmd.PasskeyLogin) error {
	if len(login.TokenDigest) != 32 || len(login.BrowserDigest) != 32 || len(login.CSRFDigest) != 32 ||
		len(login.Data) == 0 || len(login.Data) > 32768 || login.CreatedAt.IsZero() ||
		!login.ExpiresAt.After(login.CreatedAt) || login.ExpiresAt.Sub(login.CreatedAt) > 15*time.Minute {
		return usercmd.ErrInvalid
	}
	_, err := s.db.ExecContext(ctx, s.bind(`INSERT INTO balda_passkey_logins
		(token_digest, browser_digest, csrf_digest, ceremony_data, created_at, expires_at)
		VALUES (?, ?, ?, ?, ?, ?)`), login.TokenDigest, login.BrowserDigest, login.CSRFDigest,
		login.Data, formatMFATime(login.CreatedAt), formatMFATime(login.ExpiresAt))
	if err != nil {
		return s.mutationError("insert passkey login", err)
	}
	return nil
}

// ConsumePasskeyLogin releases the challenge only after committing its deletion.
// A mismatched browser or CSRF binding rolls back without burning the owner's token.
func (s *sqlUserStore) ConsumePasskeyLogin(ctx context.Context, token, browser, csrf []byte, now time.Time) ([]byte, error) {
	if len(token) != 32 || len(browser) != 32 || len(csrf) != 32 || now.IsZero() {
		return nil, usercmd.ErrInvalid
	}
	tx, err := s.begin(ctx)
	if err != nil {
		return nil, s.wrapError("begin passkey login", err)
	}
	defer func() { _ = tx.Rollback() }()
	at := formatMFATime(now)
	var storedBrowser, storedCSRF, data []byte
	err = tx.QueryRowContext(ctx, s.bind(`DELETE FROM balda_passkey_logins
		WHERE token_digest = ? AND created_at <= ? AND expires_at > ?
		RETURNING browser_digest, csrf_digest, ceremony_data`), token, at, at).Scan(&storedBrowser, &storedCSRF, &data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, usercmd.ErrSessionUnavailable
	}
	if err != nil {
		return nil, s.wrapError("consume passkey login", err)
	}
	if subtle.ConstantTimeCompare(storedBrowser, browser) != 1 || subtle.ConstantTimeCompare(storedCSRF, csrf) != 1 {
		return nil, usercmd.ErrSessionUnavailable
	}
	if err := tx.Commit(); err != nil {
		return nil, s.wrapError("commit passkey login", err)
	}
	return data, nil
}

func (s *sqlUserStore) DeleteExpiredPasskeyLogins(ctx context.Context, before time.Time, limit int) (int, error) {
	if before.IsZero() || limit < 1 || limit > 1000 {
		return 0, usercmd.ErrInvalid
	}
	result, err := s.db.ExecContext(ctx, s.bind(`DELETE FROM balda_passkey_logins WHERE token_digest IN
		(SELECT token_digest FROM balda_passkey_logins WHERE expires_at <= ? ORDER BY expires_at LIMIT ?)`), formatMFATime(before), limit)
	if err != nil {
		return 0, s.wrapError("delete expired passkey logins", err)
	}
	n, err := result.RowsAffected()
	return int(n), err
}
