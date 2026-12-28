package backoffice

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/backoffice/security"
	"github.com/baldaworks/balda/core/internal/apps/balda/webhookroutecmd"
)

const webhookHistoryPageSize = 20

// WebhooksOperations is Backoffice's consuming port for webhook route policy.
type WebhooksOperations interface {
	InventoryByFilter(ctx context.Context, authority webhookroutecmd.Authority, filter webhookroutecmd.InventoryFilter) ([]webhookroutecmd.Item, error)
	Get(ctx context.Context, name string, authority webhookroutecmd.Authority) (webhookroutecmd.Item, error)
	Create(ctx context.Context, request webhookroutecmd.Create) (webhookroutecmd.SecretResult, error)
	Update(ctx context.Context, request webhookroutecmd.Update) (webhookroutecmd.Item, error)
	SetEnabled(ctx context.Context, request webhookroutecmd.ChangeSelection) (webhookroutecmd.Item, error)
	Delete(ctx context.Context, request webhookroutecmd.Delete) (webhookroutecmd.Item, error)
	Rotate(ctx context.Context, request webhookroutecmd.Rotate) (webhookroutecmd.SecretResult, error)
	TestPost(ctx context.Context, request webhookroutecmd.TestPost) (webhookroutecmd.TestResult, error)
	History(ctx context.Context, name string, beforeAt time.Time, beforeJobID string, limit int,
		authority webhookroutecmd.Authority) ([]webhookroutecmd.HistoryItem, error)
	HistoryDetail(ctx context.Context, name, jobID string,
		authority webhookroutecmd.Authority) (webhookroutecmd.HistoryItem, error)
}

// ConfigureWebhooksOperations binds host policy before Backoffice starts.
func (r *Runtime) ConfigureWebhooksOperations(operations WebhooksOperations) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.handlerStarted || operations == nil {
		return fmt.Errorf("webhook operations must be configured before Backoffice start")
	}
	r.webhooks = operations
	return nil
}

func webhookAuthority(p security.Principal) webhookroutecmd.Authority {
	return webhookroutecmd.Authority{ServiceAccountDigest: p.ServiceAccountDigest, UserID: p.User.ID, UserVersion: p.User.Version,
		CredentialVersion: p.User.Credential.Version, MFAVersion: p.MFAVersion,
		SessionID: p.FamilyID, SessionVersion: p.Version, At: time.Now().UTC()}
}

func webhookVersion(form url.Values) (uint64, error) {
	version, err := strconv.ParseUint(strings.TrimSpace(form.Get("expected_version")), 10, 64)
	if err != nil || version == 0 {
		return 0, webhookroutecmd.ErrInvalid
	}
	return version, nil
}
