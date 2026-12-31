package backoffice

import (
	"context"
	"strings"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"github.com/baldaworks/balda/core/internal/apps/balda/providers"
	"github.com/baldaworks/balda/core/internal/apps/balda/schedulecmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
)

// ListJobProviders exposes the safe selection shared by job and integration editors.
func (a *coreApplication) ListJobProviders(ctx context.Context) (coreapi.ListJobProvidersRes, error) {
	if _, err := a.providerPrincipal(ctx); err != nil {
		return nil, err
	}
	page, err := a.jobProviders(ctx)
	if err != nil {
		return nil, err
	}
	return page, nil
}

func (a *coreApplication) jobProviders(ctx context.Context) (*coreapi.JobProviders, error) {
	if a.providers == nil {
		return nil, schedulecmd.ErrUnavailable
	}
	inventory, err := a.providers.InventoryByFilter(ctx, providers.InventoryActive)
	if err != nil {
		return nil, schedulecmd.ErrUnavailable
	}
	items := make([]coreapi.JobProvider, 0, len(inventory.Items))
	for _, item := range inventory.Items {
		if item.Record.Enabled && !item.Record.Deleted {
			id := item.Record.ID
			items = append(items, coreapi.JobProvider{ID: id, Label: id + " (" + item.Revision.DriverType + ")"})
		}
	}
	return &coreapi.JobProviders{Items: items, DefaultProviderID: coreapi.NewOptString(inventory.Default.ID)}, nil
}

func (a *coreApplication) validateJobProvider(ctx context.Context, id string) error {
	if id == "" {
		return nil
	}
	if id != strings.TrimSpace(id) {
		return usercmd.ErrInvalid
	}
	page, err := a.jobProviders(ctx)
	if err != nil {
		return err
	}
	for _, item := range page.Items {
		if id == item.ID {
			return nil
		}
	}
	return usercmd.ErrInvalid
}
