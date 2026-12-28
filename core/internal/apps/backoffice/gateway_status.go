package backoffice

import (
	"context"
	"errors"
	"net/http"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"github.com/baldaworks/balda/api/ingress"
	"github.com/baldaworks/balda/core/internal/apps/backoffice/internal/projection"
	"github.com/baldaworks/balda/core/internal/apps/backoffice/security"
	"github.com/baldaworks/balda/core/internal/apps/balda/webhookroutecmd"
)

// GatewayStatus restricts the public projection to a single authorized job.
func (r *Runtime) GatewayStatus(ctx context.Context, token, name, id string) (ingress.Job, int) {
	var empty ingress.Job
	if !isServiceToken(token) {
		return empty, http.StatusUnauthorized
	}
	p, err := authenticateService(ctx, r.provider.Users(), token)
	switch {
	case errors.Is(err, security.ErrUnauthenticated):
		return empty, http.StatusUnauthorized
	case errors.Is(err, security.ErrForbidden):
		return empty, http.StatusForbidden
	case err != nil || r.webhooks == nil:
		return empty, http.StatusServiceUnavailable
	}
	if _, err = authorizeCore(ctx, coreapi.GetWebhookHistoryOperation, "", p); err != nil {
		return empty, http.StatusForbidden
	}
	item, err := r.webhooks.HistoryDetail(ctx, name, id, webhookAuthority(p))
	switch {
	case errors.Is(err, webhookroutecmd.ErrForbidden):
		return empty, http.StatusForbidden
	case errors.Is(err, webhookroutecmd.ErrNotFound):
		return empty, http.StatusNotFound
	case err != nil:
		return empty, http.StatusServiceUnavailable
	}
	row := projection.ProjectWebhookHistoryRow(item, "")
	return ingress.Job{ID: item.JobID, Requested: item.CreatedAt, State: row.State, Delivery: row.DeliveryState}, http.StatusOK
}
