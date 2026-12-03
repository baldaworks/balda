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
	"time"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"github.com/baldaworks/balda/internal/apps/backoffice/security"
	"github.com/baldaworks/balda/internal/apps/balda/schedulecmd"
	"github.com/baldaworks/balda/internal/apps/balda/usercmd"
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
func (a *coreApplication) authenticateService(ctx context.Context, operation coreapi.OperationName, token string) (context.Context, error) {
	digest := serviceTokenDigest(token)
	role, err := a.accounts.ServiceAccountRole(ctx, digest)
	if errors.Is(err, usercmd.ErrNotFound) {
		return nil, security.ErrUnauthenticated
	}
	if err != nil {
		return nil, schedulecmd.ErrUnavailable
	}
	if role != usercmd.RoleAdministrator {
		return nil, security.ErrForbidden
	}
	switch operation {
	case coreapi.ListSchedulesOperation, coreapi.GetScheduleOperation, coreapi.CreateScheduleOperation,
		coreapi.UpdateScheduleOperation, coreapi.DeleteScheduleOperation, coreapi.SetScheduleEnabledOperation,
		coreapi.RunScheduleOperation, coreapi.ListScheduleRunsOperation, coreapi.GetScheduleRunOperation:
		return context.WithValue(ctx, authorityKey{}, schedulecmd.Authority{
			ServiceAccountDigest: digest, At: time.Now().UTC(),
		}), nil
	default:
		return nil, security.ErrForbidden
	}
}
func isServiceToken(token string) bool { return strings.HasPrefix(token, serviceTokenPrefix) }
