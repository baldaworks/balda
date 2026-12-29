//go:build integration

package aliasfx

import (
	"errors"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/envelopetarget"
	"github.com/baldaworks/balda/core/internal/apps/balda/integrationcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/state"
	"github.com/baldaworks/balda/core/internal/apps/balda/statetest"
)

func TestConnectionResolutionForSharedAddress(t *testing.T) {
	ctx := t.Context()
	p, err := state.NewSQLiteProvider(ctx, statetest.TempSQLite(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = p.Close() }()
	const first = "02c6074d-6a2e-4ade-afd1-52ce2d229ed0"
	const second = "999263c9-9b22-410b-b02c-b66159780d50"
	insert := func(id string) {
		t.Helper()
		err := p.Integrations().Create(ctx, integrationcmd.Record{
			Revision:    integrationcmd.Revision{ID: integrationcmd.ID(id), Version: 1},
			ChannelType: "telegram", AccountKey: id, DisplayName: id, SettingsJSON: "{}", Enabled: true,
		}, nil)
		if err != nil {
			t.Fatal(err)
		}
	}
	resolver := NewDestinationResolver(nil, p, NewService(p))
	target := envelopetarget.Target{Target: envelopetarget.TargetLocator, Key: "telegram:7:9"}
	insert(first)
	a, err := envelopetarget.Resolve(ctx, resolver, target)
	if err != nil || a.Locator.IntegrationID != first {
		t.Fatalf("unique recipient = %+v, %v", a, err)
	}
	old := a.Locator
	old.IntegrationID = ""
	if _, err := envelopetarget.Restore(ctx, resolver, old); !errors.Is(err, envelopetarget.ErrDestinationUnavailable) {
		t.Fatalf("unmapped saved recipient = %v", err)
	}
	insert(second)
	if _, err := envelopetarget.Resolve(ctx, resolver, target); !errors.Is(err, envelopetarget.ErrDestinationUnavailable) {
		t.Fatalf("ambiguous recipient = %v", err)
	}
	target.IntegrationID = second
	b, err := envelopetarget.Resolve(ctx, resolver, target)
	if err != nil || b.Locator.IntegrationID != second || b.Locator.SessionID == a.Locator.SessionID {
		t.Fatalf("explicit recipient = %+v, %v", b, err)
	}
	mixed := a.Locator
	mixed.SessionID = b.Locator.SessionID
	if _, err := envelopetarget.Restore(ctx, resolver, mixed); !errors.Is(err, envelopetarget.ErrDestinationUnavailable) {
		t.Fatalf("mismatched session = %v", err)
	}
	if _, err := p.Integrations().SetEnabled(ctx, integrationcmd.SetEnabled{Expected: integrationcmd.Revision{ID: first, Version: 1}}); err != nil {
		t.Fatal(err)
	}
	if _, err := envelopetarget.Restore(ctx, resolver, a.Locator); !errors.Is(err, envelopetarget.ErrDestinationUnavailable) {
		t.Fatalf("disabled recipient = %v", err)
	}
	if got, err := envelopetarget.Restore(ctx, resolver, b.Locator); err != nil || got != b.Locator {
		t.Fatalf("second recipient = %+v, %v", got, err)
	}
}
