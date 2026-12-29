//go:build unit || (!integration && !e2e)

package mcpfx

import (
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/mcpruntime"
	"github.com/baldaworks/balda/core/internal/apps/balda/runtimecatalogcmd"
	"github.com/baldaworks/runtime/v2/mcpregistry"
)

func TestManagedProjectionFailsClosedWhenProviderCannotEnforceCredentialOrigin(t *testing.T) {
	registry := mcpregistry.New(nil)
	projector, err := NewRegistryProjector(registry)
	if err != nil {
		t.Fatal(err)
	}
	key := mcpruntime.InstanceKey{Name: "worker"}
	config := mcpruntime.LaunchConfig{Transport: transportStreamableHTTP, URL: "https://worker.example/mcp",
		Headers: map[string]string{"Authorization": "protected-runtime-fixture"}, EnforceHTTPOrigin: true}
	outcome, err := projector.Project(t.Context(), key, config)
	_, published := registry.Get(RegistryID(key))
	if err == nil || outcome != runtimecatalogcmd.MCPProjectionUnsupported || published {
		t.Fatal("provider projection silently discarded the credential boundary")
	}
}
