package backoffice

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/backoffice/security"
	"github.com/baldaworks/balda/core/internal/apps/balda/aliascmd"
)

// AliasesOperations is Backoffice's consuming port for managed destinations.
type AliasesOperations interface {
	List(ctx context.Context, authority aliascmd.Authority) ([]aliascmd.Record, error)
	Get(ctx context.Context, name string, authority aliascmd.Authority) (aliascmd.Record, error)
	Create(ctx context.Context, request aliascmd.Create) (aliascmd.Record, error)
	Retarget(ctx context.Context, request aliascmd.Retarget) (aliascmd.Record, error)
	Delete(ctx context.Context, request aliascmd.Delete) error
}

// ConfigureAliasesOperations binds host policy before Backoffice starts.
func (r *Runtime) ConfigureAliasesOperations(operations AliasesOperations) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.handlerStarted || operations == nil {
		return fmt.Errorf("alias operations must be configured before Backoffice start")
	}
	r.aliases = operations
	return nil
}

func aliasAuthority(p security.Principal) aliascmd.Authority {
	return aliascmd.Authority{ServiceAccountDigest: p.ServiceAccountDigest, UserID: p.User.ID, UserVersion: p.User.Version,
		CredentialVersion: p.User.Credential.Version, MFAVersion: p.MFAVersion,
		SessionID: p.FamilyID, SessionVersion: p.Version, At: time.Now().UTC()}
}

func aliasVersion(value string) (uint64, error) {
	version, err := strconv.ParseUint(strings.TrimSpace(value), 10, 64)
	if err != nil || version == 0 {
		return 0, aliascmd.ErrInvalid
	}
	return version, nil
}
