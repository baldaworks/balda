package hooknativeapp_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/baldaworks/balda/internal/apps/balda/hookcmd"
	"github.com/baldaworks/balda/internal/apps/balda/hooknative"
	"github.com/baldaworks/balda/internal/apps/balda/hooknative/claude"
	"github.com/baldaworks/balda/internal/apps/balda/hooknativeapp"
	"github.com/baldaworks/balda/internal/apps/balda/hooks"
	"github.com/baldaworks/runtime/v2/agentconfig"
)

type store struct{ record hookcmd.Record }

func (s store) Load(context.Context) (hookcmd.Record, error) { return s.record, nil }
func (s store) Save(context.Context, hookcmd.Record, int64) (hookcmd.Record, error) {
	return hookcmd.Record{}, errors.New("unused")
}

func TestActivationRequiresPreparedSession(t *testing.T) {
	definition := hookcmd.Definition{Name: "guard", Event: hookcmd.PreToolUse, Enabled: true, Command: "true", TimeoutSeconds: 1}
	record := hookcmd.Record{Version: 1, UpdatedAt: time.Now().UTC().Format(time.RFC3339Nano), Definitions: []hookcmd.Definition{definition}}
	provider := agentconfig.Config{Type: agentconfig.AgentTypeClaudeCodeACP, ClaudeCodeACP: &agentconfig.ACPConfig{Cmd: []string{"fixture"}}}
	service, err := hooknativeapp.New(hooks.NewManagedRunner(store{record}), hooks.ManagedExecutionSnapshotReader(store{record}), "provider", map[string]agentconfig.Config{"provider": provider}, claude.New)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = service.Close() })
	if err := service.VerifySession(t.Context(), "session", "provider"); !errors.Is(err, hookcmd.ErrSessionReset) {
		t.Fatalf("before preparation = %v", err)
	}
	prepared, err := service.Prepare(t.Context(), hooknative.LeafRequest{SessionID: "session", ProviderID: "provider", LeafID: "provider", CWD: t.TempDir(), Config: provider})
	if err != nil {
		t.Fatal(err)
	}
	if err := service.VerifySession(t.Context(), "session", "provider"); err != nil {
		t.Fatal(err)
	}
	if err := prepared.Release(); err != nil {
		t.Fatal(err)
	}
	if err := service.VerifySession(t.Context(), "session", "provider"); !errors.Is(err, hookcmd.ErrSessionReset) {
		t.Fatalf("after release = %v", err)
	}
}

func TestDisabledHooksDoNotRequireNativePreparation(t *testing.T) {
	service, err := hooknativeapp.New(hooks.NewManagedRunner(store{}), hooks.ManagedExecutionSnapshotReader(store{}), "provider", map[string]agentconfig.Config{}, claude.New)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = service.Close() }()
	required, err := service.Required(t.Context(), "provider")
	if err != nil || required {
		t.Fatalf("Required = %v, %v", required, err)
	}
	if err := service.VerifySession(t.Context(), "session", "provider"); err != nil {
		t.Fatal(err)
	}
}

func TestValidationRejectsUnsupportedDirectACP(t *testing.T) {
	record := hookcmd.Record{Version: 1, UpdatedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	service, err := hooknativeapp.New(hooks.NewManagedRunner(store{record}), hooks.ManagedExecutionSnapshotReader(store{record}), "provider", map[string]agentconfig.Config{"provider": {Type: agentconfig.AgentTypeGenericACP, GenericACP: &agentconfig.ACPConfig{Cmd: []string{"fixture"}}}}, claude.New)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = service.Close() }()
	err = service.ValidateDefinition(t.Context(), hookcmd.Definition{Name: "guard", Event: hookcmd.PreToolUse, Enabled: true})
	if !errors.Is(err, hookcmd.ErrUnsupported) {
		t.Fatalf("generic ACP validation = %v", err)
	}
}

type packageOnly struct{}

func (packageOnly) LoadExecutionSnapshot(context.Context) (hookcmd.ExecutionSnapshot, error) {
	return hookcmd.ExecutionSnapshot{Definitions: []hookcmd.EffectiveDefinition{{
		ID: "plugin/demo/guard", Providers: []string{"selected"},
		Definition: hookcmd.Definition{Enabled: true, Event: hookcmd.PreToolUse, Name: "guard"},
	}}}, nil
}

func TestPackageOnlyNativeScope(t *testing.T) {
	s, err := hooknativeapp.New(hooks.NewRunner(packageOnly{}), packageOnly{}, "default", nil, claude.New)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if required, err := s.Required(t.Context(), "selected"); err != nil || !required {
		t.Fatal("package hook skipped native preparation")
	}
	if !errors.Is(s.VerifySession(t.Context(), "old", "selected"), hookcmd.ErrSessionReset) {
		t.Fatal("existing runtime bypassed package policy")
	}
	release := s.TrackHosted("old", "selected")
	if err := s.VerifySession(t.Context(), "old", "selected"); err != nil {
		t.Fatal(err)
	}
	if err := release(); err != nil || !errors.Is(s.VerifySession(t.Context(), "old", "selected"), hookcmd.ErrSessionReset) {
		t.Fatal("hosted approval leaked past runtime release")
	}
	if err := s.VerifySession(t.Context(), "other", "default"); err != nil {
		t.Fatal(err)
	}
}
