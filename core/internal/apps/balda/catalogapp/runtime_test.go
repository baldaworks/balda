//go:build unit || (!integration && !e2e)

package catalogapp

import (
	"path/filepath"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/runtimecatalogcmd"
)

func TestAgentSkillsDir(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		home string
		want string
	}{
		{name: "empty", home: "  ", want: ""},
		{name: "home", home: filepath.Join("tmp", "runtime-home"), want: filepath.Join("tmp", "runtime-home", ".agents", "skills")},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := agentSkillsDir(test.home); got != test.want {
				t.Fatalf("agentSkillsDir(%q) = %q, want %q", test.home, got, test.want)
			}
		})
	}
}

func TestCodexSkillsDir(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		home      string
		codexHome string
		want      string
	}{
		{name: "empty", home: "  ", want: ""},
		{name: "default", home: filepath.Join("tmp", "runtime-home"), want: filepath.Join("tmp", "runtime-home", ".codex", "skills")},
		{name: "explicit", home: filepath.Join("tmp", "ignored"), codexHome: filepath.Join("opt", "codex"), want: filepath.Join("opt", "codex", "skills")},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := codexSkillsDir(test.home, test.codexHome); got != test.want {
				t.Fatalf("codexSkillsDir(%q, %q) = %q, want %q", test.home, test.codexHome, got, test.want)
			}
		})
	}
}

func TestMCPServerPublicNamesHideRegistryIdentity(t *testing.T) {
	t.Parallel()
	descriptor := runtimecatalogcmd.MCPServerDescriptor{
		ID: runtimecatalogcmd.ContributionID{
			Source: runtimecatalogcmd.SourceID{Kind: runtimecatalogcmd.SourceKindConfiguredMCP, Name: "knowl-source"},
			Kind:   runtimecatalogcmd.ContributionKindMCPServer,
			Name:   "knowl",
		},
		Revision: "revision",
		Name:     "knowl",
	}
	names := mcpServerPublicNames(runtimecatalogcmd.Snapshot{
		MCPServers: map[runtimecatalogcmd.ContributionID]runtimecatalogcmd.MCPServerDescriptor{descriptor.ID: descriptor},
	})
	registryID := descriptorRegistryID(descriptor)
	if got := names[registryID]; got != "knowl" {
		t.Fatalf("public name for %q = %q, want knowl", registryID, got)
	}
}
