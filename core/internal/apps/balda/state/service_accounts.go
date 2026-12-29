package state

import (
	"context"
	"database/sql"
	"errors"

	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
)

func (s *sqlUserStore) CreateServiceAccount(ctx context.Context, name string, role usercmd.Role, digest string) error {
	_, err := s.db.ExecContext(ctx, s.bind("INSERT INTO balda_core_service_accounts (name, role, token_digest) VALUES (?, ?, ?)"), name, role, digest)
	if err != nil {
		return s.mutationError("create service account", err)
	}
	return nil
}

const serviceAccountByDigest = "SELECT name, role FROM balda_core_service_accounts WHERE token_digest = ?"

func (s *sqlUserStore) FindServiceAccount(ctx context.Context, digest string) (string, usercmd.Role, error) {
	var name string
	var role usercmd.Role
	err := s.db.QueryRowContext(ctx, s.bind(serviceAccountByDigest), digest).Scan(&name, &role)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", usercmd.ErrNotFound
	}
	return name, role, err
}

func (s *sqlUserStore) lockAdministratorServiceAccount(ctx context.Context, tx *sql.Tx, digest string) (string, error) {
	var name string
	var role usercmd.Role
	err := tx.QueryRowContext(ctx, s.bind(serviceAccountByDigest)+s.forUpdate, digest).Scan(&name, &role)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return "", usercmd.ErrForbidden
	case err != nil:
		return "", err
	case role != usercmd.RoleAdministrator:
		return "", usercmd.ErrForbidden
	}
	return name, nil
}
func (s *sqlUserStore) RevokeServiceAccount(ctx context.Context, name string) error {
	res, err := s.db.ExecContext(ctx, s.bind("DELETE FROM balda_core_service_accounts WHERE name = ?"), name)
	if err != nil {
		return err
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		return usercmd.ErrNotFound
	}
	return nil
}
