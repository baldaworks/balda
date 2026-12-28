//go:build integration

package hooknativeapp_test

import (
	"errors"
	"testing"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/hookcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/hooknative"
	"github.com/baldaworks/balda/core/internal/apps/balda/hooknative/claude"
	"github.com/baldaworks/balda/core/internal/apps/balda/hooknativeapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/hooks"
	"github.com/baldaworks/runtime/v2/agentconfig"
)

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
