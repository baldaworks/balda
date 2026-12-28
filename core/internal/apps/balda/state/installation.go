package state

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
)

// Installation is a short-lived handle for first-run setup. The fingerprint
// binds a database to the local installation key and profile.
type Installation struct {
	users       *sqlUserStore
	fingerprint string
}

// OpenInstallation creates the marker only on a newly provisioned volume.
// Maintenance commands always pass fresh=false and never run migrations.
func OpenInstallation(ctx context.Context, cfg DatabaseConfig, fingerprint string, fresh bool) (*Installation, error) {
	if fingerprint == "" {
		return nil, usercmd.ErrInvalid
	}
	var users *sqlUserStore
	switch cfg.Type {
	case databaseSQLite:
		path := cfg.SQLite.Path
		if !filepath.IsAbs(path) {
			return nil, usercmd.ErrInvalid
		}
		if fresh {
			file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
			if err != nil {
				return nil, fmt.Errorf("reserve new installation database: %w", err)
			}
			if err := file.Close(); err != nil {
				return nil, err
			}
		}
		db, err := sql.Open("sqlite", sqliteConnectionString(path)+"&mode=rw")
		if err != nil {
			return nil, err
		}
		db.SetMaxOpenConns(1)
		users = newSQLiteUserStore(db)
	case databasePostgres:
		db, err := openPostgresDB(cfg.Postgres)
		if err != nil {
			return nil, err
		}
		users = newPostgresUserStore(db)
	default:
		return nil, usercmd.ErrInvalid
	}
	i := &Installation{users: users, fingerprint: fingerprint}
	if fresh {
		if err := i.initialize(ctx, cfg.Type); err != nil {
			_ = i.Close()
			return nil, err
		}
	}
	if _, err := i.Pending(ctx); err != nil {
		_ = i.Close()
		return nil, err
	}
	return i, nil
}

func (i *Installation) initialize(ctx context.Context, backend string) error {
	db := i.users.db
	if backend == databasePostgres {
		var occupied bool
		err := db.QueryRowContext(ctx, `SELECT EXISTS (
			SELECT FROM pg_catalog.pg_class WHERE relnamespace = current_schema()::regnamespace
		)`).Scan(&occupied)
		if err != nil {
			return i.users.wrapError("inspect new installation", err)
		}
		if occupied {
			return usercmd.ErrConflict
		}
		if err := migratePostgres(ctx, db); err != nil {
			return err
		}
	} else if err := migrate(ctx, db); err != nil {
		return err
	}
	return i.markFresh(ctx)
}

func (i *Installation) markFresh(ctx context.Context) error {
	res, err := i.users.db.ExecContext(ctx, i.users.bind(`INSERT INTO balda_installation (singleton, fingerprint, phase)
		SELECT 1, ?, 'pending' WHERE NOT EXISTS (SELECT 1 FROM balda_users)
		AND NOT EXISTS (SELECT 1 FROM balda_security_audit_events)`), i.fingerprint)
	return i.changed(res, err)
}

func (i *Installation) changed(res sql.Result, err error) error {
	if err != nil {
		return i.users.wrapError("update installation", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return usercmd.ErrConflict
	}
	return nil
}

func (i *Installation) Close() error { return i.users.db.Close() }

// Pending never infers freshness from missing users or missing credentials.
func (i *Installation) Pending(ctx context.Context) (bool, error) {
	var phase string
	var occupied bool
	err := i.users.db.QueryRowContext(ctx, i.users.bind(`SELECT phase,
		EXISTS (SELECT 1 FROM balda_users) OR EXISTS (SELECT 1 FROM balda_security_audit_events)
		FROM balda_installation WHERE singleton = 1 AND fingerprint = ?`), i.fingerprint).Scan(&phase, &occupied)
	if err != nil {
		return false, i.users.wrapError("read installation", err)
	}
	if phase == "claimed" {
		return false, nil // Normal startup must still validate administrator credentials.
	}
	if phase != "pending" || occupied {
		return false, usercmd.ErrConflict
	}
	return true, nil
}

// Issue replaces only the proof. A rotation must not reset the attempt limit.
func (i *Installation) Issue(ctx context.Context, digest string, expires time.Time) error {
	if digest == "" {
		return usercmd.ErrInvalid
	}
	res, err := i.users.db.ExecContext(ctx, i.users.bind(`UPDATE balda_installation SET code_hash = ?, expires_at = ?
		WHERE singleton = 1 AND fingerprint = ? AND phase = 'pending'
		AND NOT EXISTS (SELECT 1 FROM balda_users) AND NOT EXISTS (SELECT 1 FROM balda_security_audit_events)`),
		digest, expires.Unix(), i.fingerprint)
	return i.changed(res, err)
}

// Claim serializes proof verification with issuance and administrator creation.
// SQLite uses immediate transactions. PostgreSQL locks the singleton row.
func (i *Installation) Claim(ctx context.Context, digest string, user usercmd.User, hash func() (string, error), audit usercmd.AuditEvent) error {
	if !user.Primary || user.Username != usercmd.PrimaryUsername || user.Role != usercmd.RoleAdministrator ||
		user.Status != usercmd.StatusActive || user.Credential.State != usercmd.CredentialStateActive ||
		user.Binding != nil || hash == nil || audit.TargetID != user.ID {
		return usercmd.ErrInvalid
	}
	if err := usercmd.ValidateAuditEvent(audit); err != nil {
		return err
	}
	s := i.users
	tx, err := s.begin(ctx)
	if err != nil {
		return s.wrapError("begin setup", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := i.consume(ctx, tx, digest); err != nil {
		return err
	}
	// Only a valid, unconsumed proof may trigger expensive password hashing.
	encoded, err := hash()
	if err != nil {
		return err
	}
	if encoded == "" {
		return usercmd.ErrInvalid
	}
	secret := usercmd.CredentialSecret{UserID: user.ID, PasswordHash: encoded}
	if err := s.insertUser(ctx, tx, user, secret, audit); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return s.wrapError("commit setup", err)
	}
	return nil
}

func (i *Installation) consume(ctx context.Context, tx *sql.Tx, digest string) error {
	s := i.users
	var stored string
	var expires, retry int64
	var attempts int
	err := tx.QueryRowContext(ctx, s.bind(`SELECT code_hash, expires_at, attempts, retry_at
		FROM balda_installation WHERE singleton = 1 AND fingerprint = ? AND phase = 'pending'
		AND NOT EXISTS (SELECT 1 FROM balda_users) AND NOT EXISTS (SELECT 1 FROM balda_security_audit_events)`)+s.forUpdate,
		i.fingerprint).Scan(&stored, &expires, &attempts, &retry)
	if errors.Is(err, sql.ErrNoRows) {
		return usercmd.ErrConflict
	}
	if err != nil {
		return s.wrapError("lock setup", err)
	}
	now := time.Now().Unix()
	if now < retry {
		return usercmd.ErrSetupRateLimited
	}
	if stored == "" || now >= expires || subtle.ConstantTimeCompare([]byte(stored), []byte(digest)) != 1 {
		attempts++
		delay := int64(1)
		if attempts >= 5 {
			delay, attempts = 60, 0
		}
		if _, err := tx.ExecContext(ctx, s.bind(`UPDATE balda_installation SET attempts = ?, retry_at = ? WHERE singleton = 1`), attempts, now+delay); err != nil {
			return s.wrapError("record setup attempt", err)
		}
		if err := tx.Commit(); err != nil {
			return s.wrapError("commit setup attempt", err)
		}
		return usercmd.ErrForbidden
	}
	res, err := tx.ExecContext(ctx, `UPDATE balda_installation SET phase = 'claimed', code_hash = '', expires_at = 0 WHERE singleton = 1`)
	return i.changed(res, err)
}
