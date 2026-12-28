//go:build unit || (!integration && !e2e)

package aliases

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/aliascmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/integrationcmd"
)

func TestManagedAliasValidationAndResolution(t *testing.T) {
	store := &memoryStore{records: map[string]aliascmd.Record{}}
	service := New(store)
	a := aliascmd.Authority{UserID: "admin", UserVersion: 1, CredentialVersion: 1,
		SessionID: "browser", SessionVersion: 1, At: time.Now().UTC()}
	for _, name := range []string{"owner", "collaborator", "owner@telegram", "Upper", "-bad"} {
		_, err := service.Create(t.Context(), aliascmd.Create{Name: name, LocatorRef: "telegram:1:0", Authority: a})
		if !errors.Is(err, aliascmd.ErrInvalid) {
			t.Errorf("create %q = %v, want invalid", name, err)
		}
	}
	_, err := service.Create(t.Context(), aliascmd.Create{Name: "main_chat", LocatorRef: "telegram:bad", Authority: a})
	if !errors.Is(err, aliascmd.ErrInvalid) {
		t.Fatalf("invalid locator = %v", err)
	}
	if len(store.records) != 0 {
		t.Fatalf("invalid saves changed records: %+v", store.records)
	}
	created, err := service.Create(t.Context(), aliascmd.Create{Name: "main_chat", LocatorRef: " TELEGRAM:-1003953132277:0 ", Authority: a})
	if err != nil {
		t.Fatal(err)
	}
	if created.LocatorRef != "telegram:-1003953132277:0" {
		t.Fatalf("canonical locator = %q", created.LocatorRef)
	}
	locator, err := service.Resolve(t.Context(), "main_chat")
	if err != nil || locator.AddressKey != "-1003953132277:0" {
		t.Fatalf("resolved locator = %+v, %v", locator, err)
	}
	if err := service.Delete(t.Context(), aliascmd.Delete{Name: "main_chat", ExpectedVersion: 1, Authority: a}); err != nil {
		t.Fatal(err)
	}
	_, err = service.Resolve(t.Context(), "main_chat")
	if !errors.Is(err, aliascmd.ErrNotFound) {
		t.Fatalf("deleted alias resolution = %v", err)
	}
}

type memoryStore struct{ records map[string]aliascmd.Record }

func (s *memoryStore) CheckAuthority(context.Context, aliascmd.Authority) error { return nil }
func (s *memoryStore) Get(_ context.Context, name string) (aliascmd.Record, bool, error) {
	r, ok := s.records[name]
	return r, ok, nil
}
func (s *memoryStore) List(context.Context) ([]aliascmd.Record, error) { return nil, nil }
func (s *memoryStore) Save(_ context.Context, m aliascmd.Mutation) error {
	switch m.Kind {
	case aliascmd.MutationCreate, aliascmd.MutationRetarget:
		s.records[m.Record.Name] = m.Record
	case aliascmd.MutationDelete:
		delete(s.records, m.Record.Name)
	}
	return nil
}

type testConnections struct{ set integrationcmd.DestinationSet }

func (c *testConnections) Destinations(context.Context, string) (integrationcmd.DestinationSet, error) {
	return c.set, nil
}

func TestAliasRequiresStableConnection(t *testing.T) {
	ctx := t.Context()
	store := &memoryStore{records: map[string]aliascmd.Record{}}
	connections := &testConnections{set: integrationcmd.DestinationSet{
		Imported: true, OriginID: "a",
		Connections: []integrationcmd.Destination{{ID: "a", Enabled: true}, {ID: "b", Enabled: true}},
	}}
	svc := NewWithConnections(store, connections)
	req := aliascmd.Create{Name: "office", LocatorRef: "telegram:7:9"}
	if _, err := svc.Create(ctx, req); !errors.Is(err, aliascmd.ErrInvalid) || !errors.Is(err, aliascmd.ErrAmbiguous) {
		t.Fatalf("ambiguous destination: %v", err)
	}
	req.IntegrationID = "a"
	if _, err := svc.Create(ctx, req); err != nil {
		t.Fatal(err)
	}
	store.records["imported"] = aliascmd.Record{Name: "imported", LocatorRef: req.LocatorRef}
	for _, name := range []string{"imported", "office"} {
		if got, err := svc.Resolve(ctx, name); err != nil || got.IntegrationID != "a" || got.AddressKey != "7:9" {
			t.Fatalf("resolve %s: %+v, %v", name, got, err)
		}
	}
	connections.set.Connections[0].Enabled = false
	if _, err := svc.Resolve(ctx, "office"); !errors.Is(err, aliascmd.ErrInvalid) {
		t.Fatalf("disabled recipient: %v", err)
	}
	connections.set.Connections = connections.set.Connections[1:]
	for _, name := range []string{"imported", "office"} {
		if _, err := svc.Resolve(ctx, name); !errors.Is(err, aliascmd.ErrInvalid) {
			t.Fatalf("deleted recipient %s: %v", name, err)
		}
	}
	if _, err := svc.Retarget(ctx, aliascmd.Retarget{Name: "office", LocatorRef: req.LocatorRef, IntegrationID: "b", ExpectedVersion: 1}); err != nil {
		t.Fatal(err)
	}
	if got, err := svc.Resolve(ctx, "office"); err != nil || got.IntegrationID != "b" {
		t.Fatalf("explicit retarget: %v, %v", got, err)
	}
}
