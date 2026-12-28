//go:build unit || (!integration && !e2e)

package mcpfx

import (
	"testing"
)

func TestWorkerCallbackUsesExactBackofficeOriginAndBasePath(t *testing.T) {
	for _, tc := range []struct{ origin, base, want string }{
		{"https://backoffice.example.org", "", "https://backoffice.example.org/mcp/oauth/callback"},
		{"https://backoffice.example.org/", "/balda", "https://backoffice.example.org/balda/mcp/oauth/callback"},
		{"http://127.0.0.1:8095", "/balda", "http://127.0.0.1:8095/balda/mcp/oauth/callback"},
	} {
		got, err := MCPCallbackURL(tc.origin, tc.base)
		if err != nil || got != tc.want {
			t.Fatalf("callback=%s, want %s, err=%v", got, tc.want, err)
		}
	}
	for _, tc := range []struct{ origin, base string }{
		{"https://backoffice.example.org", "//foreign.example.org"},
		{"https://backoffice.example.org", "/balda/../other"},
		{"https://backoffice.example.org/wrong-origin-path", ""},
		{"https://backoffice.example.org?redirect=foreign", ""},
		{"http://non-loopback.example.org", ""},
	} {
		if _, err := MCPCallbackURL(tc.origin, tc.base); err == nil {
			t.Fatal("invalid callback origin/base accepted")
		}
	}
}
