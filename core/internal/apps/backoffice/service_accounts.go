package backoffice

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/baldaworks/balda/core/internal/apps/backoffice/security"
	"github.com/baldaworks/balda/core/internal/apps/balda/schedulecmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
)

const serviceTokenPrefix = "balda_sa_"

var serviceAccountName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$`)

func serviceTokenDigest(token string) string {
	hash := sha256.Sum256([]byte(token))
	return hex.EncodeToString(hash[:])
}
func (r *Runtime) CreateServiceAccount(ctx context.Context, name string, role usercmd.Role) (string, error) {
	if !serviceAccountName.MatchString(name) || (role != usercmd.RoleOperator && role != usercmd.RoleAdministrator) {
		return "", fmt.Errorf("invalid service account name or role")
	}
	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return "", err
	}
	token := serviceTokenPrefix + base64.RawURLEncoding.EncodeToString(secret[:])
	if err := r.provider.Users().CreateServiceAccount(ctx, name, role, serviceTokenDigest(token)); err != nil {
		return "", err
	}
	return token, nil
}
func (r *Runtime) RevokeServiceAccount(ctx context.Context, name string) error {
	return r.provider.Users().RevokeServiceAccount(ctx, name)
}
func authenticateService(ctx context.Context, store usercmd.ServiceAccountStore, token string) (security.Principal, error) {
	return lookupServiceAccount(ctx, store, serviceTokenDigest(token))
}

func lookupServiceAccount(ctx context.Context, store usercmd.ServiceAccountStore, digest string) (security.Principal, error) {
	name, role, err := store.FindServiceAccount(ctx, digest)
	if errors.Is(err, usercmd.ErrNotFound) {
		return security.Principal{}, security.ErrUnauthenticated
	}
	if err != nil {
		return security.Principal{}, schedulecmd.ErrUnavailable
	}
	if role != usercmd.RoleAdministrator {
		return security.Principal{}, security.ErrForbidden
	}
	return security.Principal{
		User:                 usercmd.User{ID: usercmd.ServiceAccountActorID(name), Username: name, Role: role, Status: usercmd.StatusActive},
		ServiceAccountDigest: digest,
		Assurance:            usercmd.SessionAssuranceNormal,
	}, nil
}
func isServiceToken(token string) bool { return strings.HasPrefix(token, serviceTokenPrefix) }
