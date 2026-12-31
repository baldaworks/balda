//go:build unit || (!integration && !e2e)

package catalogapp

import (
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/runtimecatalogcmd"

	"github.com/baldaworks/runtime/v2/agentconfig"
)

func TestProviderMCPDefaultsValidatesSelectedGraph(t *testing.T) {
	valid := agentconfig.Config{Type: agentconfig.AgentTypeOpenAI, OpenAI: &agentconfig.LocalAPIConfig{APIKey: "fixture-key", Model: "fixture-model"}}
	invalid := agentconfig.Config{Type: "fixture-unsupported", OpenAI: &agentconfig.LocalAPIConfig{APIKey: "fixture-key"}}
	for _, tc := range []struct {
		name            string
		selected, other agentconfig.Config
		wantError       bool
	}{
		{"valid graph", valid, valid, false},
		{"invalid selected member", invalid, valid, true},
		{"missing selected key", agentconfig.Config{Type: agentconfig.AgentTypeOpenAI, OpenAI: &agentconfig.LocalAPIConfig{Model: "fixture"}}, valid, true},
		{"missing selected model", agentconfig.Config{Type: agentconfig.AgentTypeOpenAI, OpenAI: &agentconfig.LocalAPIConfig{APIKey: "fixture"}}, valid, true},
		{"invalid unselected member", valid, invalid, false},
		{"nested selected pool", agentconfig.Config{Type: agentconfig.AgentTypePool, PoolConfig: &agentconfig.PoolConfig{Members: []string{"other"}}}, valid, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			providers := map[string]agentconfig.Config{
				"pool":     {Type: agentconfig.AgentTypePool, PoolConfig: &agentconfig.PoolConfig{Members: []string{"selected"}}},
				"selected": tc.selected, "other": tc.other,
			}
			_, err := providerMCPDefaults(providers, "pool", nil)
			if (err != nil) != tc.wantError {
				t.Fatalf("selected graph error = %v, want failure %t", err, tc.wantError)
			}
		})
	}
}

func TestConfiguredMCPTargetsFollowBoundGraph(t *testing.T) {
	server := func(name string) runtimecatalogcmd.MCPServerDescriptor {
		source := runtimecatalogcmd.SourceID{Kind: runtimecatalogcmd.SourceKindConfiguredMCP, Name: name}
		return runtimecatalogcmd.MCPServerDescriptor{ID: runtimecatalogcmd.ContributionID{Source: source, Name: name}, Name: name, Revision: "1", TargetingKnown: true}
	}
	shared, private := server("shared"), server("private")
	shared.SessionRoot = true
	private.TargetProviderIDs = []string{"alpha"}
	snapshot := runtimecatalogcmd.Snapshot{MCPServers: map[runtimecatalogcmd.ContributionID]runtimecatalogcmd.MCPServerDescriptor{shared.ID: shared, private.ID: private}}
	r := &Runtime{}
	for _, id := range []string{"alpha", "beta", "alpha"} {
		ids, _, err := r.selectProviderMCPServerIDs(t.Context(), snapshot, map[string][]string{id: {"shared"}})
		want := 1
		if id == "alpha" {
			want++
		}
		if err != nil || len(ids[id]) != want || id == "beta" && ids[id][0] != descriptorRegistryID(shared) {
			t.Fatalf("%s grants = %v, error = %v", id, ids, err)
		}
	}
}
