//go:build unit || (!integration && !e2e)

package webhookmanagement

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/webhookroutecmd"
)

type memoryStore struct {
	routes       map[string]webhookroutecmd.Record
	mutations    []webhookroutecmd.Mutation
	reconciled   []webhookroutecmd.Record
	authorityErr error
}

func (s *memoryStore) Get(_ context.Context, name string) (webhookroutecmd.Record, bool, error) {
	r, ok := s.routes[name]
	r.SecretVerifier = ""
	return r, ok, nil
}

func (s *memoryStore) List(context.Context) ([]webhookroutecmd.Record, error) {
	var routes []webhookroutecmd.Record
	for _, r := range s.routes {
		r.SecretVerifier = ""
		routes = append(routes, r)
	}
	return routes, nil
}

func (s *memoryStore) ReconcileConfig(_ context.Context, routes []webhookroutecmd.Record) error {
	s.reconciled = routes
	return nil
}

func (s *memoryStore) CheckAuthority(context.Context, webhookroutecmd.Authority) error {
	return s.authorityErr
}

func (s *memoryStore) Save(_ context.Context, m webhookroutecmd.Mutation) error {
	if r, ok := s.routes[m.Record.Name]; ok {
		if r.Source != webhookroutecmd.SourceManaged {
			return webhookroutecmd.ErrForbidden
		}
		if m.Kind == webhookroutecmd.MutationCreate || r.Version != m.ExpectedVersion ||
			m.Kind == webhookroutecmd.MutationRecreate && !r.Deleted {
			return webhookroutecmd.ErrConflict
		}
	} else if m.Kind != webhookroutecmd.MutationCreate {
		return webhookroutecmd.ErrNotFound
	}
	s.mutations = append(s.mutations, m)
	s.routes[m.Record.Name] = m.Record
	return nil
}

func TestInventoryLifecycleFilters(t *testing.T) {
	store := &memoryStore{routes: map[string]webhookroutecmd.Record{
		"configured": {Name: "configured", Source: webhookroutecmd.SourceConfig, Enabled: true},
		"active":     {Name: "active", Source: webhookroutecmd.SourceManaged, Enabled: true},
		"deleted":    {Name: "deleted", Source: webhookroutecmd.SourceManaged, Deleted: true},
		"reserved":   {Name: "reserved", Source: webhookroutecmd.SourceConfig, Deleted: true},
	}}
	service := New(store)
	authority := testAuthority()
	for _, tc := range []struct {
		name   string
		filter webhookroutecmd.InventoryFilter
		want   map[string]bool
	}{
		{name: "active", filter: webhookroutecmd.InventoryActive, want: map[string]bool{"configured": true, "active": true}},
		{name: "deleted", filter: webhookroutecmd.InventoryDeleted, want: map[string]bool{"deleted": true}},
		{name: "all", filter: webhookroutecmd.InventoryAll, want: map[string]bool{"configured": true, "active": true, "deleted": true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			items, err := service.InventoryByFilter(t.Context(), authority, tc.filter)
			if err != nil {
				t.Fatal(err)
			}
			got := make(map[string]bool, len(items))
			for _, item := range items {
				got[item.Definition.Name] = true
			}
			if len(got) != len(tc.want) {
				t.Fatalf("names = %v, want %v", got, tc.want)
			}
			for name := range tc.want {
				if !got[name] {
					t.Fatalf("names = %v, missing %q", got, name)
				}
			}
		})
	}
	if _, err := service.InventoryByFilter(t.Context(), authority, "unexpected"); !errors.Is(err, webhookroutecmd.ErrInvalid) {
		t.Fatalf("invalid filter = %v", err)
	}
}

func testAuthority() webhookroutecmd.Authority {
	return webhookroutecmd.Authority{UserID: "admin", UserVersion: 1,
		CredentialVersion: 1, MFAVersion: 1, SessionID: "browser",
		SessionVersion: 1, At: time.Now().UTC()}
}

func testDefinition() webhookroutecmd.Definition {
	return webhookroutecmd.Definition{Name: "events",
		PromptTemplate: "{{ .RawBody }}", ReportTo: "main_chat", DedupeSource: webhookroutecmd.DedupeSourceBodySHA}
}

func TestManagedRouteLifecycleAndOneTimeSecret(t *testing.T) {
	store := &memoryStore{routes: make(map[string]webhookroutecmd.Record)}
	service := New(store)
	authority := testAuthority()
	created, err := service.Create(t.Context(), webhookroutecmd.Create{Definition: testDefinition(), Authority: authority})
	if err != nil {
		t.Fatal(err)
	}
	if created.Secret == "" || strings.Contains(created.Secret, "=") || created.Item.Version != 1 {
		t.Fatalf("created result = %+v", created.Item)
	}
	digest := sha256.Sum256([]byte(created.Secret))
	if got, want := store.mutations[0].Record.SecretVerifier, hex.EncodeToString(digest[:]); got != want {
		t.Fatalf("stored verifier = %q, want %q", got, want)
	}
	if strings.Contains(store.mutations[0].Audit.Reason, created.Secret) ||
		store.mutations[0].Audit.TargetID != "events" {
		t.Fatal("audit includes secret or wrong target")
	}
	if created.Item.ReportToKind != "managed_alias" || created.Item.Definition.ReportTo != "main_chat" {
		t.Fatalf("report target = %+v", created.Item)
	}
	item, err := service.Get(t.Context(), "events", authority)
	if err != nil || item.Version != 1 {
		t.Fatalf("GET = %+v, %v", item, err)
	}
	definition := testDefinition()
	definition.ReportTo = "telegram:-1003953132277:0"
	updated, err := service.Update(t.Context(), webhookroutecmd.Update{Name: "events", ExpectedVersion: 1,
		Definition: definition, Authority: authority})
	if err != nil || updated.Version != 2 || updated.ReportToKind != "locator" {
		t.Fatalf("update = %+v, %v", updated, err)
	}
	rotated, err := service.Rotate(t.Context(), webhookroutecmd.Rotate{Name: "events", ExpectedVersion: 2, Authority: authority})
	if err != nil || rotated.Secret == created.Secret || rotated.Item.Version != 3 {
		t.Fatalf("rotate = %+v, %v", rotated.Item, err)
	}
	if got := store.routes["events"].SecretVerifier; got == hex.EncodeToString(digest[:]) {
		t.Fatal("rotation retained old verifier")
	}
	if _, err := service.Rotate(t.Context(), webhookroutecmd.Rotate{Name: "events", ExpectedVersion: 2,
		Authority: authority}); !errors.Is(err, webhookroutecmd.ErrConflict) {
		t.Fatalf("stale rotation = %v", err)
	}
	disabled, err := service.SetEnabled(t.Context(), webhookroutecmd.ChangeSelection{Name: "events",
		ExpectedVersion: 3, Enabled: false, Authority: authority})
	if err != nil || disabled.Enabled || disabled.Version != 4 {
		t.Fatalf("disable = %+v, %v", disabled, err)
	}
	archived, err := service.Delete(t.Context(), webhookroutecmd.Delete{Name: "events", ExpectedVersion: 4,
		Authority: authority})
	if err != nil || !archived.Deleted || archived.Enabled || archived.Version != 5 {
		t.Fatalf("delete = %+v, %v", archived, err)
	}
	if got, err := service.Get(t.Context(), "events", authority); err != nil || !got.Deleted {
		t.Fatalf("archived GET = %+v, %v", got, err)
	}
	if len(store.mutations) != 5 {
		t.Fatalf("archived GET mutated store %d times", len(store.mutations))
	}
	recreatedDefinition := testDefinition()
	recreatedDefinition.PromptTemplate = "new generation: {{ .RawBody }}"
	recreated, err := service.Create(t.Context(), webhookroutecmd.Create{
		Definition: recreatedDefinition, Authority: authority,
	})
	if err != nil || recreated.Item.Version != 6 || !recreated.Item.Enabled || recreated.Item.Deleted {
		t.Fatalf("recreate = %+v, %v", recreated.Item, err)
	}
	if recreated.Secret == created.Secret || store.mutations[5].Kind != webhookroutecmd.MutationRecreate ||
		store.mutations[5].ExpectedVersion != 5 ||
		store.mutations[5].Record.SecretVerifier == hex.EncodeToString(digest[:]) {
		t.Fatal("recreate reused the archived generation or verifier")
	}
	if _, err := service.Delete(t.Context(), webhookroutecmd.Delete{Name: "events", ExpectedVersion: 5,
		Authority: authority}); !errors.Is(err, webhookroutecmd.ErrConflict) {
		t.Fatalf("stale pre-recreate delete = %v", err)
	}
	if _, err := service.Create(t.Context(), webhookroutecmd.Create{Definition: recreatedDefinition,
		Authority: authority}); !errors.Is(err, webhookroutecmd.ErrConflict) {
		t.Fatalf("active name collision = %v", err)
	}
}

func TestConfiguredNamesRemainReservedForManagedCreate(t *testing.T) {
	for _, deleted := range []bool{false, true} {
		store := &memoryStore{routes: map[string]webhookroutecmd.Record{
			"events": {Name: "events", Source: webhookroutecmd.SourceConfig, Deleted: deleted, Version: 4},
		}}
		_, err := New(store).Create(t.Context(), webhookroutecmd.Create{
			Definition: testDefinition(), Authority: testAuthority(),
		})
		if !errors.Is(err, webhookroutecmd.ErrConflict) {
			t.Fatalf("configured deleted=%t create = %v", deleted, err)
		}
		if len(store.mutations) != 0 {
			t.Fatalf("configured deleted=%t mutated store", deleted)
		}
	}
}

func TestManagedRouteValidationAndAuthority(t *testing.T) {
	store := &memoryStore{routes: make(map[string]webhookroutecmd.Record)}
	service := New(store)
	authority := testAuthority()
	for _, tc := range []struct {
		name   string
		change func(*webhookroutecmd.Definition)
	}{
		{"invalid name", func(d *webhookroutecmd.Definition) { d.Name = "a/b" }},
		{"invalid template", func(d *webhookroutecmd.Definition) { d.PromptTemplate = "{{" }},
		{"ack without report", func(d *webhookroutecmd.Definition) { d.ReportTo, d.AckOnDelivery = "", true }},
		{"invalid report", func(d *webhookroutecmd.Definition) { d.ReportTo = "not a locator" }},
		{"secret dedupe", func(d *webhookroutecmd.Definition) {
			d.DedupeSource, d.DedupeHeader = webhookroutecmd.DedupeSourceHeader, webhookroutecmd.ManagedSecretHeader
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			definition := testDefinition()
			tc.change(&definition)
			if _, err := service.Create(t.Context(), webhookroutecmd.Create{Definition: definition,
				Authority: authority}); !errors.Is(err, webhookroutecmd.ErrInvalid) {
				t.Fatalf("create = %v, want invalid", err)
			}
		})
	}
	if len(store.mutations) != 0 {
		t.Fatalf("invalid inputs mutated store %d times", len(store.mutations))
	}
	store.authorityErr = webhookroutecmd.ErrForbidden
	if _, err := service.Create(t.Context(), webhookroutecmd.Create{Definition: testDefinition(),
		Authority: authority}); !errors.Is(err, webhookroutecmd.ErrForbidden) {
		t.Fatalf("forbidden create = %v", err)
	}
	if _, err := service.Inventory(t.Context(), authority); !errors.Is(err, webhookroutecmd.ErrForbidden) {
		t.Fatalf("forbidden inventory = %v", err)
	}
}

func TestConfiguredRouteReconciliationRetainsDisabledDeclarations(t *testing.T) {
	store := &memoryStore{routes: make(map[string]webhookroutecmd.Record)}
	service := New(store)
	err := service.ReconcileConfig(t.Context(), []webhookroutecmd.ConfiguredRoute{{
		Name: "configured", PromptTemplate: "{{.RawBody}}",
		ReportToKind: "alias", ReportToKey: "owner", AuthType: webhookroutecmd.AuthTypeHeader,
		AuthHeader: "X-Signature", Enabled: false,
	}})
	if err != nil {
		t.Fatal(err)
	}
	if len(store.reconciled) != 1 || store.reconciled[0].Enabled ||
		store.reconciled[0].ReportToKind != "alias" || store.reconciled[0].SecretVerifier != "" {
		t.Fatalf("reconciled = %+v", store.reconciled)
	}
}

func TestConfigOwnedRouteIsReadOnly(t *testing.T) {
	store := &memoryStore{routes: map[string]webhookroutecmd.Record{
		"configured": {Name: "configured", Source: webhookroutecmd.SourceConfig,
			PromptTemplate: "{{.RawBody}}", Enabled: true, Version: 1},
	}}
	service := New(store)
	authority := testAuthority()
	item, err := service.Get(t.Context(), "configured", authority)
	if err != nil || item.Source != webhookroutecmd.SourceConfig {
		t.Fatalf("config route detail = %+v, %v", item, err)
	}
	if _, err := service.SetEnabled(t.Context(), webhookroutecmd.ChangeSelection{
		Name: "configured", ExpectedVersion: 1, Enabled: false, Authority: authority,
	}); !errors.Is(err, webhookroutecmd.ErrForbidden) {
		t.Fatalf("config selection = %v, want forbidden", err)
	}
	if len(store.mutations) != 0 {
		t.Fatalf("config route mutated %d times", len(store.mutations))
	}
}

func TestManagedNameIsImmutable(t *testing.T) {
	store := &memoryStore{routes: make(map[string]webhookroutecmd.Record)}
	service := New(store)
	authority := testAuthority()
	created, err := service.Create(t.Context(), webhookroutecmd.Create{Definition: testDefinition(), Authority: authority})
	if err != nil {
		t.Fatal(err)
	}
	definition := testDefinition()
	definition.Name = "renamed"
	_, err = service.Update(t.Context(), webhookroutecmd.Update{Name: "events", ExpectedVersion: created.Item.Version, Definition: definition, Authority: authority})
	if !errors.Is(err, webhookroutecmd.ErrInvalid) {
		t.Fatalf("rename = %v, want invalid", err)
	}
	if len(store.mutations) != 1 || store.routes["events"].Version != 1 {
		t.Fatal("rename mutated original route")
	}
}

func TestDisabledConfigRequiresValidDefinition(t *testing.T) {
	for _, route := range []webhookroutecmd.ConfiguredRoute{
		{Name: "invalid/slug", PromptTemplate: "{{.RawBody}}"},
		{Name: "orders", PromptTemplate: "{{"},
		{Name: "orders"},
	} {
		store := &memoryStore{routes: make(map[string]webhookroutecmd.Record)}
		err := New(store).ReconcileConfig(t.Context(), []webhookroutecmd.ConfiguredRoute{route})
		if !errors.Is(err, webhookroutecmd.ErrInvalid) || len(store.reconciled) != 0 {
			t.Fatalf("invalid disabled config = %v, reconciled=%v", err, store.reconciled)
		}
	}
}

func TestManagedRouteProviderSelectionPreservesReportTarget(t *testing.T) {
	ctx := t.Context()
	store := &memoryStore{routes: make(map[string]webhookroutecmd.Record)}
	service := New(store)
	authority := testAuthority()
	definition := testDefinition()
	definition.ProviderID = "alpha"
	created, err := service.Create(ctx, webhookroutecmd.Create{Definition: definition, Authority: authority})
	if err != nil || created.Item.Definition != definition {
		t.Fatalf("created = %+v, err=%v", created.Item, err)
	}
	request := webhookroutecmd.Update{Name: definition.Name, ExpectedVersion: created.Item.Version,
		Definition: definition, Authority: authority}
	request.Definition.ProviderID = ""
	request.Definition.PromptTemplate = "updated {{ .RawBody }}"
	preserved, err := service.Update(ctx, request)
	if err != nil || preserved.Definition.ProviderID != "alpha" || preserved.Definition.ReportTo != definition.ReportTo {
		t.Fatalf("omitted provider = %+v, err=%v", preserved, err)
	}
	request.ProviderSpecified = true
	request.Definition.ProviderID = "beta"
	if _, err := service.Update(ctx, request); !errors.Is(err, webhookroutecmd.ErrConflict) {
		t.Fatalf("stale provider change = %v", err)
	}
	current, err := service.Get(ctx, definition.Name, authority)
	if err != nil || current.Definition != preserved.Definition || current.Version != preserved.Version {
		t.Fatalf("stale edit changed route = %+v, err=%v", current, err)
	}
	request.ExpectedVersion = current.Version
	switched, err := service.Update(ctx, request)
	if err != nil || switched.Definition != request.Definition {
		t.Fatalf("switched = %+v, err=%v", switched, err)
	}
	request.ExpectedVersion = switched.Version
	request.Definition.ProviderID = ""
	automatic, err := service.Update(ctx, request)
	if err != nil || automatic.Definition != request.Definition {
		t.Fatalf("explicit automatic selection = %+v, err=%v", automatic, err)
	}
}
