package backoffice

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/backoffice/security"
	"github.com/baldaworks/balda/core/internal/apps/balda/memorycmd"
)

// FactMemoryOperations is Backoffice's consuming port for global fact management.
type FactMemoryOperations interface {
	Inventory(ctx context.Context, query string, authority memorycmd.Authority) (memorycmd.Inventory, error)
	Get(ctx context.Context, id int64, authority memorycmd.Authority) (memorycmd.Editor, error)
	Create(ctx context.Context, request memorycmd.Create) (memorycmd.Fact, error)
	Edit(ctx context.Context, request memorycmd.Edit) (memorycmd.Fact, error)
	Delete(ctx context.Context, request memorycmd.Delete) error
}

// ConfigureFactMemoryOperations binds the host's shared fact owner before serving.
func (r *Runtime) ConfigureFactMemoryOperations(operations FactMemoryOperations) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.handlerStarted || operations == nil {
		return fmt.Errorf("fact memory operations must be configured before Backoffice start")
	}
	r.factMemory = operations
	return nil
}

func factMemoryAuthority(p security.Principal) memorycmd.Authority {
	return memorycmd.Authority{ServiceAccountDigest: p.ServiceAccountDigest, UserID: p.User.ID, UserVersion: p.User.Version,
		CredentialVersion: p.User.Credential.Version, MFAVersion: p.MFAVersion,
		SessionID: p.FamilyID, SessionVersion: p.Version, At: time.Now().UTC()}
}

func factMemoryID(raw string) (int64, error) {
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 || strconv.FormatInt(id, 10) != raw {
		return 0, memorycmd.ErrInvalid
	}
	return id, nil
}
