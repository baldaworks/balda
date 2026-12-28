//go:build integration && postgres

package catalogapp

import (
	"os"
	"reflect"
	"strconv"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/commandcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/runtimecatalogcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/state"
	"github.com/baldaworks/runtime/v2/agentconfig"
	"github.com/baldaworks/runtime/v2/mcpregistry"
)

func TestPostgresConfiguredPinRestore(t *testing.T) {
	if os.Getenv("BALDA_TEST_PIN_PORT") == "" {
		t.Skip("requires disposable PostgreSQL")
	}
	port, err := strconv.Atoi(os.Getenv("BALDA_TEST_PIN_PORT"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	p, err := state.NewPostgresProvider(ctx, state.PostgresConfig{
		Host: "127.0.0.1", Port: port, User: "postgres", Name: "postgres",
		Password: "balda-test-only", SSLMode: "disable",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = p.Close() }()
	configs := map[string]agentconfig.MCPServerConfig{
		"worker-tools": {Type: agentconfig.MCPServerTypeStdio, Cmd: []string{"fixture"}},
	}
	open := func() *Runtime {
		dir := t.TempDir()
		t.Cleanup(func() { makeWritable(dir) })
		r, err := NewRuntime(dir, "", "", p, nil, configs, mcpregistry.New(nil), commandcmd.NewRegistry(), nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := r.configureProviderMCP(map[string]agentconfig.Config{"alpha": {MCPServers: []string{"worker-tools"}}}, "alpha", nil); err != nil {
			t.Fatal(err)
		}
		return r
	}
	r := open()
	old := configuredUpgradeSnapshot(t, configs)
	if err := r.persistSnapshot(ctx, old); err != nil {
		t.Fatal(err)
	}
	for _, d := range old.MCPServers {
		key := configuredUpgradeKeyPrefix + d.Name + ":" + string(d.Revision)
		if err := p.AppKV().SetJSON(ctx, key, map[string]any{"version": 1, "descriptor": d}); err != nil {
			t.Fatal(err)
		}
	}
	row := state.SessionRecord{SessionID: "upgrade", UserID: "fixture", ChannelType: "telegram", AddressKey: "1:0", AddressJSON: "{}", AgentName: "agent", RuntimeSnapshotID: string(old.ID)}
	if err := p.Sessions().Upsert(ctx, row); err != nil {
		t.Fatal(err)
	}
	if err := r.migrateConfiguredPins(ctx); err != nil {
		t.Fatal(err)
	}
	restarted := open()
	if err := restarted.migrateConfiguredPins(ctx); err != nil {
		t.Fatal(err)
	}
	got, found, err := p.Sessions().GetBySessionID(ctx, row.SessionID)
	if err != nil || !found || got.RuntimeSnapshotID == row.RuntimeSnapshotID {
		t.Fatalf("missing converted session: %v", err)
	}
	next, err := restarted.retainedSnapshot(ctx, runtimecatalogcmd.SnapshotID(got.RuntimeSnapshotID))
	if err != nil || len(next.MCPServers) != 1 {
		t.Fatalf("reload migrated snapshot: %v", err)
	}
	for _, d := range next.MCPServers {
		if !reflect.DeepEqual(d, restarted.configuredMCP[0].MCPServers[0]) {
			t.Fatal("migration lost provider selection or exact revision")
		}
	}
}
