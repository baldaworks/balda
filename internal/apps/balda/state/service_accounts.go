package state

import (
	"context"
	"database/sql"
	"errors"

	"github.com/baldaworks/balda/internal/apps/balda/usercmd"
)

func (s *sqlUserStore) CreateServiceAccount(ctx context.Context, name string, role usercmd.Role, digest string) error {
	_, err := s.db.ExecContext(ctx, s.bind("INSERT INTO balda_core_service_accounts (name, role, token_digest) VALUES (?, ?, ?)"), name, role, digest)
	if err != nil {
		return s.mutationError("create service account", err)
	}
	return nil
}
func (s *sqlUserStore) ServiceAccountRole(ctx context.Context, digest string) (usercmd.Role, error) {
	var role usercmd.Role
	err := s.db.QueryRowContext(ctx, s.bind("SELECT role FROM balda_core_service_accounts WHERE token_digest = ?"), digest).Scan(&role)
	if errors.Is(err, sql.ErrNoRows) {
		return "", usercmd.ErrNotFound
	}
	return role, err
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
