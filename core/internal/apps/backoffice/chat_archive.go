package backoffice

import (
	"context"
	"fmt"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/backoffice/security"
	"github.com/baldaworks/balda/core/internal/apps/balda/chatarchivecmd"
)

// ChatArchiveOperations is the SQL-only archive read port consumed by Backoffice.
type ChatArchiveOperations interface {
	Inventory(ctx context.Context, query chatarchivecmd.BrowseQuery, authority chatarchivecmd.Authority) (chatarchivecmd.Inventory, error)
	Transcript(ctx context.Context, id, cursor string, authority chatarchivecmd.Authority) (chatarchivecmd.Transcript, error)
}

// ConfigureChatArchiveOperations binds passive reads before serving HTTP.
func (r *Runtime) ConfigureChatArchiveOperations(operations ChatArchiveOperations) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.handlerStarted || operations == nil {
		return fmt.Errorf("chat archive operations must be configured before Backoffice start")
	}
	r.chatArchive = operations
	return nil
}

func archiveAuthority(p security.Principal) chatarchivecmd.Authority {
	return chatarchivecmd.Authority{ServiceAccountDigest: p.ServiceAccountDigest, UserID: p.User.ID, UserVersion: p.User.Version, CredentialVersion: p.User.Credential.Version, MFAVersion: p.MFAVersion, SessionID: p.FamilyID, SessionVersion: p.Version, At: time.Now().UTC()}
}
