//go:build integration

package backoffice

import (
	"context"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/mcpcmd"
)

type mcpHTTPFixture struct {
	inventoryErr          error
	providerIDsErr        error
	items                 []mcpcmd.Item
	err                   error
	creates               []mcpcmd.CreateDefinition
	updates               []mcpcmd.UpdateDefinition
	selections            []mcpcmd.ChangeSelection
	probes                int
	diagnosticIDs         []string
	diagnosticAuthorities []mcpcmd.Authority
	diagnosticResult      mcpcmd.DiagnosticResult
	diagnosticErr         error
}

func (f *mcpHTTPFixture) result() (mcpcmd.Item, error) {
	if f.err != nil {
		return mcpcmd.Item{}, f.err
	}
	return f.items[0], nil
}

func (f *mcpHTTPFixture) InventoryByScope(_ context.Context, scope mcpcmd.InventoryScope) ([]mcpcmd.Item, error) {
	var items []mcpcmd.Item
	for _, item := range f.items {
		if scope == mcpcmd.InventoryActive && item.Connection.Deleted || scope == mcpcmd.InventoryDeleted && !item.Connection.Deleted {
			continue
		}
		items = append(items, item)
	}
	return items, f.inventoryErr
}
func (f *mcpHTTPFixture) Get(_ context.Context, id string) (mcpcmd.Item, error) {
	for _, item := range f.items {
		if item.Connection.ID == id {
			return item, f.inventoryErr
		}
	}
	return mcpcmd.Item{}, mcpcmd.ErrNotFound
}
func (f *mcpHTTPFixture) ProviderIDs(context.Context) ([]string, error) {
	return []string{"alpha", "beta"}, f.providerIDsErr
}
func (f *mcpHTTPFixture) Create(_ context.Context, r mcpcmd.CreateDefinition) (mcpcmd.Item, error) {
	f.creates = append(f.creates, r)
	return f.result()
}
func (f *mcpHTTPFixture) Update(_ context.Context, r mcpcmd.UpdateDefinition) (mcpcmd.Item, error) {
	f.updates = append(f.updates, r)
	return f.result()
}
func (f *mcpHTTPFixture) SetEnabled(_ context.Context, r mcpcmd.ChangeSelection) (mcpcmd.Item, error) {
	f.selections = append(f.selections, r)
	return f.result()
}
func (f *mcpHTTPFixture) Delete(_ context.Context, r mcpcmd.ChangeSelection) (mcpcmd.Item, error) {
	f.selections = append(f.selections, r)
	return f.result()
}
func (f *mcpHTTPFixture) Probe(context.Context, mcpcmd.CreateDefinition) (mcpcmd.Item, error) {
	f.probes++
	return f.result()
}
func (f *mcpHTTPFixture) ProbeUpdate(context.Context, mcpcmd.UpdateDefinition) (mcpcmd.Item, error) {
	f.probes++
	return f.result()
}
func (f *mcpHTTPFixture) DiagnoseCurrent(_ context.Context, id string, authority mcpcmd.Authority) (mcpcmd.DiagnosticResult, error) {
	f.diagnosticIDs = append(f.diagnosticIDs, id)
	f.diagnosticAuthorities = append(f.diagnosticAuthorities, authority)
	if f.diagnosticErr == nil {
		result := f.diagnosticResult
		if result.CheckedAt.IsZero() {
			result.CheckedAt = time.Date(2026, 10, 15, 8, 30, 0, 0, time.UTC)
		}
		f.diagnosticResult = result
		for i := range f.items {
			if f.items[i].Connection.ID == id {
				f.items[i].LastDiagnostic = &result
			}
		}
	}
	return f.diagnosticResult, f.diagnosticErr
}
