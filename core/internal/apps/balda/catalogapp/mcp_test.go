//go:build unit || (!integration && !e2e)

package catalogapp

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/runtimecatalogcmd"
	"github.com/baldaworks/runtime/v2/agentconfig"
)

func TestConfiguredPinsNeverRebindChangedStaticValues(t *testing.T) {
	first := map[string]agentconfig.MCPServerConfig{"configured": {Type: agentconfig.MCPServerTypeHTTP, URL: "https://worker.example/mcp", Headers: map[string]string{"X-Worker-Secret": "original-configured-secret"}}}
	descriptor := configuredMCPSources(first)[0].MCPServers[0]
	oldResolver := configuredMCPResolver(first)
	first["configured"].Headers["X-Worker-Secret"] = "new-configured-secret"
	old, err := oldResolver.ResolveLaunch(t.Context(), descriptor)
	if err != nil || old.Headers["X-Worker-Secret"] != "original-configured-secret" {
		t.Fatal("existing configured pin lost original static value")
	}
	restartedResolver := configuredMCPResolver(first)
	if _, err := restartedResolver.ResolveLaunch(t.Context(), descriptor); !errors.Is(err, runtimecatalogcmd.ErrRevisionUnavailable) {
		t.Fatal("restored pin silently rebound to changed configured credentials")
	}
	public, err := json.Marshal(configuredMCPSources(first))
	if err != nil || strings.Contains(string(public), "new-configured-secret") {
		t.Fatal("configured snapshot contains resolved static credential")
	}
}
