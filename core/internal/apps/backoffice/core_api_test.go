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
	const path = "/backoffice/mcp/oauth/callback"
	query := url.Values{"state": {"fixture-state"}, "redirect_uri": {"https://backoffice.example" + path}}
	started := mcpcmd.BrowserAuthorization{ID: "attempt", ConnectionID: "connection", ExpiresAt: now.Add(10 * time.Minute), AuthorizationURL: "https://issuer.example/authorize?" + query.Encode()}
	principal := mcpPrincipal{Principal: security.Principal{FamilyID: "admin", AccessExpiresAt: now.Add(2 * time.Minute)}, AccessToken: "fixture-access"}
	var s mcpBrowserHandoffs
	begin := func() string {
		t.Helper()
		result, err := s.begin(started, principal)
		require.NoError(t, err)
		require.Equal(t, principal.Principal.AccessExpiresAt, result.ExpiresAt)
		b, ok := result.Browser.Get()
		require.True(t, ok)
		link, err := url.Parse(b.AuthorizationURL)
		require.NoError(t, err)
		require.Equal(t, "backoffice.example", link.Host)
		require.Equal(t, path, link.Path)
		require.Equal(t, "launch", link.RawQuery)
		require.NotEmpty(t, link.Fragment)
		require.NotContains(t, b.AuthorizationURL, principal.AccessToken)
		require.NotContains(t, b.AuthorizationURL, "fixture-state")
		return link.Fragment
	}
	ticket := begin()
	actor := mcpAuthority(principal.Principal)
	pending, err := s.status(started.ID, actor)
	require.NoError(t, err)
	require.Equal(t, "pending", string(pending.Status))
	_, err = s.status(started.ID, mcpcmd.Authority{SessionID: "other"})
	require.ErrorIs(t, err, mcpcmd.ErrForbidden)
	_, ok := s.take("fixture-state", path)
	require.False(t, ok)
	require.Empty(t, s.launch(ticket, path+"/wrong"))
	require.Empty(t, s.launch("invalid", path))
	require.Equal(t, started.AuthorizationURL, s.launch(ticket, path))
	require.Empty(t, s.launch(ticket, path))
	_, ok = s.take("other", path)
	require.False(t, ok)
	_, ok = s.take("fixture-state", path+"/wrong")
	require.False(t, ok)
	entry, ok := s.take("fixture-state", path)
	require.True(t, ok)
	require.Equal(t, principal.AccessToken, entry.access)
	_, ok = s.take("fixture-state", path)
	require.False(t, ok)
	s.finish("fixture-state", mcpOAuthAuthorizedPending)
	completed, err := s.status(started.ID, actor)
	require.NoError(t, err)
	require.Equal(t, "authorized", string(completed.Status))

	ticket = begin()
	s.forget(started.ID, "")
	require.Empty(t, s.launch(ticket, path))
	ticket = begin()
	require.NotEmpty(t, s.launch(ticket, path))
	s.forget("", started.ConnectionID)
	_, ok = s.take("fixture-state", path)
	require.False(t, ok)
	ticket = begin()
	require.NotEmpty(t, s.launch(ticket, path))
	s.mu.Lock()
	s.entries[sha256.Sum256([]byte("fixture-state"))].progress.ExpiresAt = now.Add(-time.Second)
	s.mu.Unlock()
	_, ok = s.take("fixture-state", path)
	require.False(t, ok)
	var restarted mcpBrowserHandoffs
	require.Empty(t, restarted.launch(ticket, path))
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
