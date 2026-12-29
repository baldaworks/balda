//go:build integration

package mcpfx

import (
	"errors"
	"strings"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/mcpbridge"
	"github.com/baldaworks/balda/core/internal/apps/balda/mcpcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/mcpruntime"
	"github.com/baldaworks/balda/core/internal/apps/balda/runtimecatalogcmd"
	"github.com/baldaworks/runtime/v2/mcpregistry"
)

func TestBridgeLaunchKeepsUpstreamHeadersOutOfActualProviderRegistry(t *testing.T) {
	bridge := mcpbridge.New(nil, nil)
	if err := bridge.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := bridge.Close(t.Context()); err != nil {
			t.Error(err)
		}
	}()
	key := mcpruntime.InstanceKey{Source: runtimecatalogcmd.SourceID{Kind: runtimecatalogcmd.SourceKindConfiguredMCP, Name: "worker"}, Revision: "exact-static-revision", Name: "worker"}
	original := mcpruntime.LaunchConfig{Transport: transportStreamableHTTP, URL: "https://upstream.example.org/mcp", Headers: map[string]string{"X-Worker-Secret": "resolved-private-header"}, EnforceHTTPOrigin: true}
	projected, err := BridgeLaunch(bridge, RegistryID(key), original, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	registry := mcpregistry.New(nil)
	projector, err := NewRegistryProjector(registry)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := projector.Project(t.Context(), key, projected); err != nil {
		t.Fatal(err)
	}
	stored, ok := registry.Get(RegistryID(key))
	if !ok || !strings.HasPrefix(stored.URL, "http://127.0.0.1:") || len(stored.Headers) != 1 || stored.Headers[mcpbridge.CapabilityHeader] == "" || stored.Headers["X-Worker-Secret"] != "" {
		t.Fatal("provider registry received upstream credentials or an unusable direct transport")
	}
	if original.URL != "https://upstream.example.org/mcp" || original.Headers["X-Worker-Secret"] != "resolved-private-header" {
		t.Fatal("private projection mutated the original public launch definition")
	}
	changed := original
	changed.Headers = map[string]string{"X-Worker-Secret": "different-static-revision"}
	if _, err := BridgeLaunch(bridge, RegistryID(key), changed, nil, nil); !errors.Is(err, mcpcmd.ErrConflict) {
		t.Fatal("changed static values silently replaced an exact retained revision")
	}
}
