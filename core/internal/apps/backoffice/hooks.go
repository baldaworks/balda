package backoffice

import (
	"context"
	"fmt"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/backoffice/security"
	"github.com/baldaworks/balda/core/internal/apps/balda/hookcmd"
)

// HookOperations is Backoffice's consuming port for managed hook configuration.
type HookOperations interface {
	Inventory(ctx context.Context, authority hookcmd.Authority) (hookcmd.Record, error)
	Save(ctx context.Context, request hookcmd.Save) error
	Delete(ctx context.Context, request hookcmd.Delete) error
}

// ConfigureHookOperations binds the shared host owner before HTTP starts.
func (r *Runtime) ConfigureHookOperations(operations HookOperations) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.handlerStarted || operations == nil {
		return fmt.Errorf("hook operations must be configured before Backoffice start")
	}
	r.hooks = operations
	return nil
}

func hookAuthority(p security.Principal) hookcmd.Authority {
	return hookcmd.Authority{ServiceAccountDigest: p.ServiceAccountDigest, UserID: p.User.ID, UserVersion: p.User.Version, CredentialVersion: p.User.Credential.Version, MFAVersion: p.MFAVersion, SessionID: p.FamilyID, SessionVersion: p.Version, At: time.Now().UTC()}
}
