package backoffice

import (
	"context"
	"fmt"
	"net/url"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/backoffice/security"
	"github.com/baldaworks/balda/core/internal/apps/balda/schedulecmd"
	"github.com/google/uuid"
)

const scheduleHistoryPageSize = 20

// SchedulesOperations is Backoffice's port to host-owned schedule policy.
type SchedulesOperations interface {
	InventoryByFilter(ctx context.Context, authority schedulecmd.Authority, filter schedulecmd.InventoryFilter) ([]schedulecmd.Item, error)
	Get(ctx context.Context, id string, authority schedulecmd.Authority) (schedulecmd.Item, error)
	Create(ctx context.Context, request schedulecmd.Create) (schedulecmd.Item, error)
	Update(ctx context.Context, request schedulecmd.Update) (schedulecmd.Item, error)
	SetEnabled(ctx context.Context, request schedulecmd.ChangeSelection) (schedulecmd.Item, error)
	Delete(ctx context.Context, request schedulecmd.Delete) (schedulecmd.Item, error)
	RunNow(ctx context.Context, request schedulecmd.RunNow) (schedulecmd.RunItem, error)
	History(ctx context.Context, id string, beforeAt time.Time, beforeID string, limit int, authority schedulecmd.Authority) ([]schedulecmd.RunItem, error)
	RunDetail(ctx context.Context, scheduleID, runID string, authority schedulecmd.Authority) (schedulecmd.RunDetail, error)
}

// ConfigureSchedulesOperations wires host policy before Backoffice starts.
func (r *Runtime) ConfigureSchedulesOperations(operations SchedulesOperations) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.handlerStarted || operations == nil {
		return fmt.Errorf("schedule operations must be configured before Backoffice start")
	}
	r.schedules = operations
	return nil
}

func scheduleHistoryCursor(query url.Values) (time.Time, string, error) {
	if query.Get("before_at") == "" && query.Get("before_id") == "" {
		return time.Time{}, "", nil
	}
	beforeAt, err := time.Parse(time.RFC3339Nano, query.Get("before_at"))
	if err != nil || beforeAt.IsZero() {
		return time.Time{}, "", schedulecmd.ErrInvalid
	}
	if _, err := uuid.Parse(query.Get("before_id")); err != nil {
		return time.Time{}, "", schedulecmd.ErrInvalid
	}
	return beforeAt.UTC(), query.Get("before_id"), nil
}

func scheduleAuthority(p security.Principal) schedulecmd.Authority {
	if p.ServiceAccountDigest != "" {
		return schedulecmd.Authority{ServiceAccountDigest: p.ServiceAccountDigest, At: time.Now().UTC()}
	}
	return schedulecmd.Authority{UserID: p.User.ID, UserVersion: p.User.Version,
		CredentialVersion: p.User.Credential.Version, MFAVersion: p.MFAVersion,
		SessionID: p.FamilyID, SessionVersion: p.Version, At: time.Now().UTC()}
}
