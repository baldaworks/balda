//go:build unit || (!integration && !e2e)

package mcpfx

import (
	"context"
	"errors"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/mcpbridge"
	"github.com/baldaworks/balda/core/internal/apps/balda/mcpcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/mcpruntime"
)

func TestBridgeLaunchFailsClosedWithoutReadinessAndPreservesDirectContracts(t *testing.T) {
	secured := mcpruntime.LaunchConfig{Transport: transportStreamableHTTP, URL: "https://upstream.example.org/mcp", Headers: map[string]string{"X-Worker-Secret": "resolved-private-header"}, EnforceHTTPOrigin: true}
	for _, bridge := range []*mcpbridge.Bridge{nil, mcpbridge.New(nil, nil)} {
		if _, err := BridgeLaunch(bridge, "secured", secured, nil, nil); !errors.Is(err, mcpcmd.ErrUnavailable) {
			t.Fatalf("credentials fell back to direct transport without bridge readiness: %v", err)
		}
		if bridge != nil {
			_ = bridge.Close(context.Background())
		}
	}
	for _, direct := range []mcpruntime.LaunchConfig{
		{Transport: "stdio", Command: "worker", Env: map[string]string{"WORKER_ENV": "stdio-private"}},
		{Transport: transportStreamableHTTP, URL: "https://upstream.example.org/mcp", EnforceHTTPOrigin: true},
		{Transport: "sse", URL: "https://upstream.example.org/sse"},
	} {
		projected, err := BridgeLaunch(nil, "direct", direct, nil, nil)
		if err != nil || projected.URL != direct.URL || projected.Command != direct.Command {
			t.Fatalf("supported direct transport was forced onto unavailable bridge: %v", err)
		}
		if _, err := providerConfig(projected); err != nil {
			t.Fatalf("supported direct provider config unavailable: %v", err)
		}
	}
}
