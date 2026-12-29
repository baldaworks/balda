//go:build unit || (!integration && !e2e)

package projection

import (
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/mcpcmd"
)

func TestMCPOAuthProjectionRequiresEligibleManagedDefinition(t *testing.T) {
	for _, tc := range []struct {
		name       string
		source     mcpcmd.Source
		transport  mcpcmd.Transport
		oauth      bool
		deleted    bool
		applicable bool
	}{
		{"managed HTTP OAuth", mcpcmd.SourceManaged, mcpcmd.TransportHTTP, true, false, true},
		{"managed SSE OAuth", mcpcmd.SourceManaged, mcpcmd.TransportSSE, true, false, true},
		{"managed OAuth disabled", mcpcmd.SourceManaged, mcpcmd.TransportHTTP, false, false, false},
		{"configuration OAuth", mcpcmd.SourceConfig, mcpcmd.TransportHTTP, true, false, false},
		{"managed stdio", mcpcmd.SourceManaged, mcpcmd.TransportStdio, true, false, false},
		{"deleted managed OAuth", mcpcmd.SourceManaged, mcpcmd.TransportHTTP, true, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			item := mcpcmd.Item{
				Connection:    mcpcmd.Connection{ID: "remote", PublicID: "public-tools", Source: tc.source, Deleted: tc.deleted, Enabled: true, CurrentRevisionID: "revision"},
				Definition:    mcpcmd.Definition{Transport: tc.transport, URL: "https://tools.example/mcp", OAuth: tc.oauth},
				Status:        mcpcmd.StatusUnavailable,
				Authorization: mcpcmd.GrantAuthorized,
				Recovery:      mcpcmd.RecoveryAuthorizationRequired,
			}
			e := ProjectMCPEditor(item, nil, false)
			if e.AuthorizationAvailable != tc.applicable || e.CanDisconnect != tc.applicable || e.CanRetry != tc.applicable {
				t.Fatalf("OAuth controls = available %t, disconnect %t, retry %t; want %t", e.AuthorizationAvailable, e.CanDisconnect, e.CanRetry, tc.applicable)
			}
			if tc.applicable {
				if e.Row.Authorization != "Authorized" || e.Row.Recovery == "" {
					t.Fatalf("eligible OAuth metadata missing: %+v", e.Row)
				}
			} else if e.Row.Authorization != "" || e.Row.Recovery != "" {
				t.Fatalf("inapplicable OAuth metadata was projected: %+v", e.Row)
			}
		})
	}
}

func TestMCPPendingPresentationDependsOnTransport(t *testing.T) {
	for _, tc := range []struct {
		transport mcpcmd.Transport
		want      string
	}{
		{mcpcmd.TransportHTTP, "Not checked"},
		{mcpcmd.TransportSSE, "Not checked"},
		{mcpcmd.TransportStdio, "Starting"},
	} {
		item := mcpcmd.Item{Definition: mcpcmd.Definition{Transport: tc.transport}, Status: mcpcmd.StatusPending}
		if got := ProjectMCPRow(item).Status; got != tc.want {
			t.Errorf("%s Pending = %q, want %q", tc.transport, got, tc.want)
		}
	}
	for _, tc := range []struct {
		status mcpcmd.Status
		want   string
	}{
		{mcpcmd.StatusReady, "Available"},
		{mcpcmd.StatusDisabled, "Disabled"},
		{mcpcmd.StatusDeleted, "Deleted"},
		{mcpcmd.StatusConflict, "Conflict"},
		{mcpcmd.StatusUnavailable, "Tools unavailable"},
	} {
		item := mcpcmd.Item{Definition: mcpcmd.Definition{Transport: mcpcmd.TransportHTTP}, Status: tc.status}
		if got := ProjectMCPRow(item).Status; got != tc.want {
			t.Errorf("%s = %q, want %q", tc.status, got, tc.want)
		}
	}
}
