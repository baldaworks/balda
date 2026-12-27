package state

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"sync"

	"github.com/baldaworks/balda/internal/apps/balda/sshconnections"
	"github.com/baldaworks/balda/internal/apps/balda/usercmd"
)

type sqlSSHConnectionStore struct {
	users *sqlUserStore
	mu    sync.Mutex
	inUse map[string]int
}

const activeSSHConnections = `SELECT id, name, host, port, ssh_user, fingerprint, version, key_version, encrypted_key
	FROM balda_ssh_connections WHERE deleted = 0`

func scanSSHConnection(row rowScanner) (sshconnections.Record, error) {
	var r sshconnections.Record
	err := row.Scan(&r.ID, &r.Name, &r.Host, &r.Port, &r.User, &r.Fingerprint, &r.Version, &r.KeyVersion, &r.Ciphertext)
	if errors.Is(err, sql.ErrNoRows) {
		return sshconnections.Record{}, sshconnections.ErrNotFound
	}
	if err != nil {
		return sshconnections.Record{}, sshconnections.ErrUnavailable
	}
	return r, nil
}

func (s *sqlSSHConnectionStore) Get(ctx context.Context, id string) (sshconnections.Record, error) {
	return scanSSHConnection(s.users.db.QueryRowContext(ctx, s.users.bind(activeSSHConnections+" AND id = ?"), id))
}

// Acquire serializes key access with deletion and holds a process-local
// reference until release. The SQL transaction never spans an SSH call.
// Both paths enter the shared state transaction before taking mu.
func (s *sqlSSHConnectionStore) Acquire(ctx context.Context, id string) (sshconnections.Record, func(), error) {
	tx, err := s.users.begin(ctx)
	if err != nil {
		return sshconnections.Record{}, nil, sshconnections.ErrUnavailable
	}
	defer func() { _ = tx.Rollback() }()
	row := tx.QueryRowContext(ctx, s.users.bind(activeSSHConnections+" AND id = ?")+s.users.forUpdate, id)
	r, err := scanSSHConnection(row)
	if err != nil {
		return sshconnections.Record{}, nil, sshconnections.ErrUnavailable
	}
	s.mu.Lock()
	if s.inUse == nil {
		s.inUse = make(map[string]int)
	}
	s.inUse[id]++
	s.mu.Unlock()
	release := sync.OnceFunc(func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.inUse[id]--
		if s.inUse[id] == 0 {
			delete(s.inUse, id)
		}
	})
	if tx.Commit() != nil {
		release()
		return sshconnections.Record{}, nil, sshconnections.ErrUnavailable
	}
	return r, release, nil
}

func (s *sqlSSHConnectionStore) List(ctx context.Context) ([]sshconnections.Record, error) {
	rows, err := s.users.db.QueryContext(ctx, activeSSHConnections+" ORDER BY name, id")
	if err != nil {
		return nil, sshconnections.ErrUnavailable
	}
	defer func() { _ = rows.Close() }()
	var records []sshconnections.Record
	for rows.Next() {
		r, err := scanSSHConnection(rows)
		if err != nil {
			return nil, err
		}
		records = append(records, r)
	}
	if rows.Err() != nil {
		return nil, sshconnections.ErrUnavailable
	}
	return records, nil
}

func (s *sqlSSHConnectionStore) Apply(ctx context.Context, m sshconnections.Mutation) error {
	audit, r := m.Audit, m.Record
	if usercmd.ValidateAuditEvent(audit) != nil || audit.Action != usercmd.AuditActionSSHConnectionChanged ||
		audit.TargetType != usercmd.AuditTargetSSHConnection || audit.TargetID != r.ID || audit.Outcome != usercmd.AuditOutcomeSucceeded {
		return sshconnections.ErrInvalid
	}
	if r.ID == "" || r.Name == "" || r.Host == "" || r.User == "" || r.Fingerprint == "" || r.Port < 1 || r.Port > 65535 ||
		r.Version < 1 || r.Version-1 != m.ExpectedVersion || r.KeyVersion < 1 || r.KeyVersion > r.Version ||
		r.Deleted != (len(r.Ciphertext) == 0) || (m.ExpectedVersion == 0 && r.Deleted) {
		return sshconnections.ErrInvalid
	}
	// Share the same serialization boundary as managed provider writes.
	tx, err := s.users.begin(ctx)
	if err != nil {
		return sshconnections.ErrUnavailable
	}
	defer func() { _ = tx.Rollback() }()
	result, err := s.write(ctx, tx, m)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return sshconnections.ErrUnavailable
	}
	if n != 1 {
		return sshconnections.ErrConflict
	}
	if s.users.insertAudit(ctx, tx, audit) != nil || tx.Commit() != nil {
		return sshconnections.ErrUnavailable
	}
	return nil
}

func (s *sqlSSHConnectionStore) write(ctx context.Context, tx *sql.Tx, m sshconnections.Mutation) (sql.Result, error) {
	r := m.Record
	exec := func(query string, args ...any) (sql.Result, error) {
		result, err := tx.ExecContext(ctx, s.users.bind(query), args...)
		if err != nil {
			return nil, sshconnections.ErrUnavailable
		}
		return result, nil
	}
	if m.ExpectedVersion == 0 {
		return exec(`INSERT INTO balda_ssh_connections
			(id, name, host, port, ssh_user, fingerprint, version, key_version, encrypted_key, deleted)
			VALUES (?, ?, ?, ?, ?, ?, 1, 1, ?, 0) ON CONFLICT (id) DO NOTHING`,
			r.ID, r.Name, r.Host, r.Port, r.User, r.Fingerprint, r.Ciphertext)
	}
	row := tx.QueryRowContext(ctx, s.users.bind(activeSSHConnections+" AND id = ?")+s.users.forUpdate, r.ID)
	prior, err := scanSSHConnection(row)
	if errors.Is(err, sshconnections.ErrNotFound) || (err == nil && prior.Version != m.ExpectedVersion) {
		return nil, sshconnections.ErrConflict
	}
	if err != nil {
		return nil, err
	}
	if r.Host != prior.Host || r.Port != prior.Port || r.User != prior.User || r.Fingerprint != prior.Fingerprint {
		return nil, sshconnections.ErrInvalid
	}
	if r.Deleted {
		if r.KeyVersion != prior.KeyVersion {
			return nil, sshconnections.ErrInvalid
		}
		refs, err := s.references(ctx, tx, r.ID)
		if err != nil {
			return nil, err
		}
		s.mu.Lock()
		held := s.inUse[r.ID] > 0
		s.mu.Unlock()
		if held || len(refs) != 0 {
			return nil, &sshconnections.InUseError{ProviderIDs: refs}
		}
		return exec(`UPDATE balda_ssh_connections SET deleted = 1, version = ?, encrypted_key = NULL
			WHERE id = ? AND version = ? AND deleted = 0`, r.Version, r.ID, prior.Version)
	}
	keyVersion := prior.KeyVersion
	if !bytes.Equal(r.Ciphertext, prior.Ciphertext) {
		keyVersion++
	}
	if r.KeyVersion != keyVersion {
		return nil, sshconnections.ErrInvalid
	}
	return exec(`UPDATE balda_ssh_connections SET name = ?, version = ?, key_version = ?, encrypted_key = ?
		WHERE id = ? AND version = ? AND deleted = 0`, r.Name, r.Version, r.KeyVersion, r.Ciphertext, r.ID, prior.Version)
}
