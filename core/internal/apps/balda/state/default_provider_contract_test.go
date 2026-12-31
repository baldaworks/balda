//go:build integration && (sqlite || postgres)

package state

import (
	"errors"
	"testing"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/providers"
	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
	"github.com/baldaworks/runtime/v2/agentconfig"
)

func checkDefaultProvider(t *testing.T, open contractOpener) {
	ctx := t.Context()
	p, peer := sshStatePair(t, open)
	store := p.ProviderManagement()
	svc := providers.New(nil, store, nil)
	audit := func(id string) usercmd.AuditEvent {
		return usercmd.AuditEvent{ID: id, Source: "test", OccurredAt: time.Now().UTC()}
	}
	cfg := agentconfig.Config{Type: agentconfig.AgentTypeCodexACP, CodexACP: &agentconfig.ACPConfig{}}
	create := func(s *providers.Service, id string, v providers.StateVersion) error {
		_, err := s.Create(ctx, providers.Change{ID: id, ExpectedVersion: v, Config: cfg, Audit: audit(id)})
		return err
	}
	other := providers.New(nil, peer.ProviderManagement(), nil)
	done := make(chan error, 1)
	go func() { done <- create(svc, "a", 0) }()
	b := create(other, "b", 0)
	a := <-done
	winner, loser := "a", "b"
	if a != nil {
		a, b = b, a
		winner, loser = loser, winner
	}
	if a != nil || !errors.Is(b, providers.ErrConflict) {
		t.Fatalf("concurrent creates: %v, %v", a, b)
	}
	check := func(id string, version providers.StateVersion, records int) {
		t.Helper()
		state, err := store.Read(ctx)
		if err != nil || state.DefaultID != id || state.Version != version || len(state.Records) != records || len(state.Revisions) != records {
			t.Fatalf("default=%q version=%d records=%d revisions=%d err=%v", state.DefaultID, state.Version, len(state.Records), len(state.Revisions), err)
		}
	}
	check(winner, 1, 1)
	if err := create(svc, loser, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Delete(ctx, 2, winner, audit("delete")); !errors.Is(err, providers.ErrConflict) {
		t.Fatalf("delete default: %v", err)
	}
	if _, err := svc.SetEnabled(ctx, 2, winner, false, audit("disable")); !errors.Is(err, providers.ErrConflict) {
		t.Fatalf("disable default: %v", err)
	}
	if _, err := svc.SetDefault(ctx, 2, loser, audit(winner)); err == nil {
		t.Fatal("expected duplicate audit ID to abort replacement")
	}
	check(winner, 2, 2)
	go func() { _, err := svc.SetDefault(ctx, 2, loser, audit("switch")); done <- err }()
	_, disable := other.SetEnabled(ctx, 2, loser, false, audit("disable"))
	switchErr := <-done
	switch {
	case switchErr == nil && errors.Is(disable, providers.ErrConflict):
		check(loser, 3, 2)
	case disable == nil && errors.Is(switchErr, providers.ErrConflict):
		check(winner, 3, 2)
	default:
		t.Fatalf("switch/disable: %v, %v", switchErr, disable)
	}
	configured := providers.New(map[string]agentconfig.Config{"yaml": cfg}, store, nil)
	if _, err := configured.SetDefault(ctx, 3, "yaml", audit("configured")); err != nil {
		t.Fatal(err)
	}
	check("yaml", 4, 2)
	if err := configured.ImportDefault(ctx, "stale"); err != nil {
		t.Fatal(err)
	}
	check("yaml", 5, 2)
	if err := configured.ImportDefault(ctx, "other"); err != nil {
		t.Fatal(err)
	}
	check("yaml", 5, 2)
}
