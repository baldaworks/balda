//go:build integration

package security

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"testing"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
	"github.com/go-webauthn/webauthn/protocol"
	"github.com/stretchr/testify/require"
)

func TestMFACeremonyBrowserBindingAndReplay(t *testing.T) {
	p, s, _ := newSecurityTestService(t)
	now := time.Now().UTC()
	s.now = func() time.Time { return now }
	u := createSecurityTestUser(t, p.Users(), "ceremony-admin", "ceremony-admin", usercmd.CredentialStateActive, usercmd.RoleAdministrator, true, now)
	credentials, err := s.Login(t.Context(), u.Username, []byte(validPassword))
	require.NoError(t, err)
	principal, err := s.ValidateAccess(t.Context(), credentials.AccessToken)
	require.NoError(t, err)
	s.webauthn, err = newWebAuthnEngine("https://example.org")
	require.NoError(t, err)
	profile, err := s.store.GetMFAProfile(t.Context(), u.ID)
	require.NoError(t, err)
	start, err := s.startMFA(t.Context(), u, profile, usercmd.MFAEnable, principal.FamilyID, principal.Version, "browser", "csrf", true)
	require.NoError(t, err)
	// A mismatched browser cannot consume the legitimate registration.
	_, err = s.finishMFA(t.Context(), start.Transaction, "different", "csrf", usercmd.MFAEnable, []byte(`{}`))
	require.ErrorIs(t, err, ErrUnauthenticated)
	c, err := s.store.ConsumeMFACeremony(t.Context(), digest(start.Transaction), digest("browser"), digest("csrf"), usercmd.MFAEnable, now)
	require.NoError(t, err)
	require.False(t, bytes.Contains(c.Data, []byte(start.Transaction)))
	_, err = s.store.ConsumeMFACeremony(t.Context(), digest(start.Transaction), digest("browser"), digest("csrf"), usercmd.MFAEnable, now)
	require.Error(t, err)

	start, err = s.startMFA(t.Context(), u, profile, usercmd.MFAEnable, principal.FamilyID, principal.Version, "browser", "csrf", true)
	require.NoError(t, err)
	body := registrationResponseForStart(t, start)
	for _, binding := range []struct {
		csrf    string
		purpose usercmd.MFAPurpose
	}{{"other", usercmd.MFAEnable}, {"csrf", usercmd.MFAReplace}} {
		_, err := s.finishMFA(t.Context(), start.Transaction, "browser", binding.csrf, binding.purpose, body)
		require.ErrorIs(t, err, ErrUnauthenticated)
	}
	verified, err := s.finishMFA(t.Context(), start.Transaction, "browser", "csrf", usercmd.MFAEnable, body)
	require.NoError(t, err)
	require.Equal(t, u.ID, verified.key.UserID)
	require.True(t, verified.state.Registration)
	_, err = s.finishMFA(t.Context(), start.Transaction, "browser", "csrf", usercmd.MFAEnable, body)
	require.ErrorIs(t, err, ErrUnauthenticated)

	start, err = s.startMFA(t.Context(), u, profile, usercmd.MFAEnable, principal.FamilyID, principal.Version, "browser", "csrf", true)
	require.NoError(t, err)
	now = now.Add(6 * time.Minute)
	_, err = s.finishMFA(t.Context(), start.Transaction, "browser", "csrf", usercmd.MFAEnable, registrationResponseForStart(t, start))
	require.ErrorIs(t, err, ErrUnauthenticated)
	now = now.Add(-6 * time.Minute)
	start, err = s.startMFA(t.Context(), u, profile, usercmd.MFAEnable, principal.FamilyID, principal.Version, "browser", "csrf", true)
	require.NoError(t, err)
	u.Version++
	u.DisplayName = "Changed"
	err = s.store.(usercmd.Store).UpdateUser(t.Context(), u, u.Version-1, s.audit(usercmd.AuditActionUserUpdated, usercmd.AuditTargetUser, u.ID, "authority test", now))
	require.NoError(t, err)
	_, err = s.finishMFA(t.Context(), start.Transaction, "browser", "csrf", usercmd.MFAEnable, registrationResponseForStart(t, start))
	require.ErrorIs(t, err, ErrUnauthenticated)
}

func registrationResponseForStart(t *testing.T, start CeremonyStart) []byte {
	t.Helper()
	body, _ := registrationVector(t, "https://example.org", "5d")
	var response map[string]any
	require.NoError(t, json.Unmarshal(body, &response))
	fields := response["response"].(map[string]any)
	clientBytes, err := base64.RawURLEncoding.DecodeString(fields["clientDataJSON"].(string))
	require.NoError(t, err)
	var client map[string]any
	require.NoError(t, json.Unmarshal(clientBytes, &client))
	client["challenge"] = base64.RawURLEncoding.EncodeToString(start.Options.(*protocol.CredentialCreation).Response.Challenge)
	clientBytes, err = json.Marshal(client)
	require.NoError(t, err)
	fields["clientDataJSON"] = base64.RawURLEncoding.EncodeToString(clientBytes)
	body, err = json.Marshal(response)
	require.NoError(t, err)
	return body
}
