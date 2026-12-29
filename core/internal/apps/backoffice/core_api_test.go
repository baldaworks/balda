//go:build unit || (!integration && !e2e)

package backoffice

import (
	"crypto/sha256"
	"net/url"
	"testing"
	"time"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"github.com/baldaworks/balda/core/internal/apps/backoffice/security"
	"github.com/baldaworks/balda/core/internal/apps/balda/mcpcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/runtimecatalogcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/skillcmd"
	"github.com/stretchr/testify/require"
)

func TestCoreMCPAuthorizationHandoff(t *testing.T) {
	now := time.Now()
	query := url.Values{
		"state":        {"fixture-state"},
		"redirect_uri": {"https://backoffice.example/backoffice/mcp/oauth/callback"},
	}
	started := mcpcmd.BrowserAuthorization{
		ID: "attempt", ConnectionID: "connection", ExpiresAt: now.Add(10 * time.Minute),
		AuthorizationURL: "https://issuer.example/authorize?" + query.Encode(),
	}
	principal := mcpPrincipal{Principal: security.Principal{AccessExpiresAt: now.Add(2 * time.Minute)}, AccessToken: "fixture-access"}
	var handoffs mcpBrowserHandoffs
	result, err := handoffs.begin(started, principal)
	require.NoError(t, err)
	require.Equal(t, principal.Principal.AccessExpiresAt, result.ExpiresAt)
	browser, ok := result.Browser.Get()
	require.True(t, ok)
	require.Equal(t, "/backoffice/mcp/oauth/callback", browser.CallbackPath)
	require.True(t, browser.CallbackSecure)
	require.NotContains(t, browser.CallbackTicket, principal.AccessToken)

	entry, matched := handoffs.take("legacy-state", browser.CallbackTicket, true)
	require.False(t, matched)
	require.Empty(t, entry.access)
	entry, matched = handoffs.take("fixture-state", "ordinary-browser-cookie", true)
	require.True(t, matched)
	require.Empty(t, entry.access)
	entry, matched = handoffs.take("fixture-state", browser.CallbackTicket, false)
	require.True(t, matched)
	require.Empty(t, entry.access)
	entry, matched = handoffs.take("fixture-state", browser.CallbackTicket, true)
	require.True(t, matched)
	require.Equal(t, principal.AccessToken, entry.access)
	entry, matched = handoffs.take("fixture-state", browser.CallbackTicket, true)
	require.True(t, matched)
	require.Empty(t, entry.access)

	result, err = handoffs.begin(started, principal)
	require.NoError(t, err)
	browser, _ = result.Browser.Get()
	key := sha256.Sum256([]byte("fixture-state"))
	entry = handoffs.entries[key]
	entry.expiresAt = now.Add(-time.Second)
	handoffs.entries[key] = entry
	entry, matched = handoffs.take("fixture-state", browser.CallbackTicket, true)
	require.True(t, matched)
	require.Empty(t, entry.access)

	var restarted mcpBrowserHandoffs
	entry, matched = restarted.take("fixture-state", browser.CallbackTicket, true)
	require.True(t, matched)
	require.Empty(t, entry.access)
}

func TestCoreSkillOutcomePreservesAcceptedPending(t *testing.T) {
	outcome := skillcmd.Outcome{Accepted: true, Pending: true, Entry: &skillcmd.Entry{
		Ownership: skillcmd.OwnershipManaged,
		ID: runtimecatalogcmd.ContributionID{
			Source: runtimecatalogcmd.SourceID{Kind: runtimecatalogcmd.SourceKindUserSkill, Name: "fixture"},
		},
	}}
	result, err := coreSkillOutcome(outcome, skillcmd.ErrUnavailable)
	require.NoError(t, err)
	require.Equal(t, &coreapi.SkillOutcome{Path: "/skills/managed/fixture", Pending: true}, result)

	result, err = coreSkillOutcome(skillcmd.Outcome{}, skillcmd.ErrUnavailable)
	require.ErrorIs(t, err, skillcmd.ErrUnavailable)
	require.Nil(t, result)
}
