//go:build integration

package security

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
	"github.com/fxamacker/cbor/v2"
	"github.com/go-webauthn/webauthn/protocol"
)

const passkeyTestOrigin = "https://example.org"

func TestPasskeyLoginRegistrationAndReplacement(t *testing.T) {
	p, s, _ := newSecurityTestService(t)
	ctx := t.Context()
	now := time.Now().UTC()
	s.now = func() time.Time { return now }
	u := createSecurityTestUser(t, p.Users(), "admin", "admin", usercmd.CredentialStateActive, usercmd.RoleAdministrator, true, now)
	auth, err := s.Login(ctx, u.Username, []byte(validPassword))
	if err != nil {
		t.Fatal(err)
	}
	s.webauthn, err = newWebAuthnEngine(passkeyTestOrigin)
	if err != nil {
		t.Fatal(err)
	}
	var previous CeremonyStart
	var previousResponse []byte
	for i, id := range []string{"first-device", "replacement"} {
		var registration CeremonyStart
		if i == 0 {
			registration, err = s.BeginEnable(ctx, auth.AccessToken, []byte(validPassword), "browser", auth.CSRFToken)
		} else {
			registration, err = s.BeginReplace(ctx, auth.AccessToken, []byte(validPassword), true, "browser", auth.CSRFToken)
		}
		if err != nil {
			t.Fatal(err)
		}
		body, private := passkeyRegistration(t, registration, []byte(id))
		if i == 0 {
			_, err = s.FinishEnable(ctx, auth.AccessToken, registration.Transaction, "browser", auth.CSRFToken, body)
		} else {
			_, err = s.FinishReplace(ctx, auth.AccessToken, registration.Transaction, "browser", auth.CSRFToken, body)
		}
		if err != nil {
			t.Fatal(err)
		}
		if i > 0 {
			rejectPasskeyLogin(t, s, previous, previousResponse)
		}
		login := startPasskeyLogin(t, s)
		key := usercmd.MFACredential{CredentialID: []byte(id)}
		response := signedAssertion(t, login, key, private, 0x05, 1, u.ID, passkeyTestOrigin, "example.org")
		auth, err = s.FinishPasskeyLogin(ctx, login.Transaction, "browser", "csrf", response)
		if err != nil {
			t.Fatal(err)
		}
		principal, err := s.ValidateAccess(ctx, auth.AccessToken)
		if err != nil || principal.User.ID != u.ID || principal.MFAFactorID == "" || !principal.WebAuthnVerifiedAt.Equal(now) {
			t.Fatalf("invalid %s session: %v", id, err)
		}
		rejectPasskeyLogin(t, s, login, response)
		previous = startPasskeyLogin(t, s)
		previousResponse = signedAssertion(t, previous, key, private, 0x05, 2, u.ID, passkeyTestOrigin, "example.org")
	}
	if _, err := s.Disable(ctx, auth.AccessToken, []byte(validPassword), true); err != nil {
		t.Fatal(err)
	}
	rejectPasskeyLogin(t, s, previous, previousResponse)
	page, err := p.Users().ListAuditEvents(ctx, usercmd.PageRequest{Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, event := range page.Events {
		if event.Action == usercmd.AuditActionPasskeyLoginSucceeded {
			count++
			if event.ActorUserID != u.ID || event.ActorSessionID != event.TargetID || event.Reason != "passkey login" {
				t.Fatal("unexpected direct-login audit")
			}
		}
	}
	if count != 2 {
		t.Fatalf("got %d passkey login events, want 2", count)
	}
}

func TestPasskeyLoginRejectsInvalidAssertions(t *testing.T) {
	p, s, u, private, key, now := enrolledTestService(t)
	for _, test := range []struct {
		name, handle, origin, rpID string
		flags                      byte
	}{
		{"missing handle", "", passkeyTestOrigin, "example.org", 0x05},
		{"unknown handle", "unknown", passkeyTestOrigin, "example.org", 0x05},
		{"invalid handle", "admin\x00", passkeyTestOrigin, "example.org", 0x05},
		{"wrong origin", u.ID, "https://sub.example.org", "example.org", 0x05},
		{"wrong RP", u.ID, passkeyTestOrigin, "sub.example.org", 0x05},
		{"no user verification", u.ID, passkeyTestOrigin, "example.org", 0x01},
	} {
		t.Run(test.name, func(t *testing.T) {
			login := startPasskeyLogin(t, s)
			response := signedAssertion(t, login, key, private, test.flags, 1, test.handle, test.origin, test.rpID)
			rejectPasskeyLogin(t, s, login, response)
			rejectPasskeyLogin(t, s, login, signedAssertion(t, login, key, private, 0x05, 1, u.ID, passkeyTestOrigin, "example.org"))
		})
	}
	expired := startPasskeyLogin(t, s)
	s.now = func() time.Time { return now.Add(s.config.CeremonyTTL) }
	rejectPasskeyLogin(t, s, expired, signedAssertion(t, expired, key, private, 0x05, 1, u.ID, passkeyTestOrigin, "example.org"))
	s.now = func() time.Time { return now }
	createSecurityTestUser(t, p.Users(), "other", "other", usercmd.CredentialStateActive, usercmd.RoleAdministrator, false, now)
	login := startPasskeyLogin(t, s)
	u.Status, u.Primary, u.Version = usercmd.StatusDisabled, false, u.Version+1
	err := p.Users().UpdateUser(t.Context(), u, u.Version-1, s.audit(usercmd.AuditActionUserStatusChanged, usercmd.AuditTargetUser, u.ID, "disable", now))
	if err != nil {
		t.Fatal(err)
	}
	rejectPasskeyLogin(t, s, login, signedAssertion(t, login, key, private, 0x05, 1, u.ID, passkeyTestOrigin, "example.org"))
}

func TestPasskeyLoginTemporaryPassword(t *testing.T) {
	p, s, u, private, key, now := enrolledTestService(t)
	ctx := t.Context()
	secret, _, err := p.Users().GetCredentialSecret(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	reset := usercmd.Credential{State: usercmd.CredentialStateTemporary, MustChange: true, Version: u.Credential.Version + 1}
	err = p.Users().ChangeCredential(ctx, u.ID, u.Version, u.Credential.Version, reset, secret, now,
		s.audit(usercmd.AuditActionCredentialChanged, usercmd.AuditTargetUser, u.ID, "temporary", now))
	if err != nil {
		t.Fatal(err)
	}
	login := startPasskeyLogin(t, s)
	response := signedAssertion(t, login, key, private, 0x05, 1, u.ID, passkeyTestOrigin, "example.org")
	auth, err := s.FinishPasskeyLogin(ctx, login.Transaction, "browser", "csrf", response)
	if err != nil || auth.Assurance != usercmd.SessionAssuranceRestricted {
		t.Fatalf("temporary password assurance=%v error=%v", auth.Assurance, err)
	}
	if _, err := s.MFAStatus(ctx, auth.AccessToken); !errors.Is(err, ErrForbidden) {
		t.Fatalf("restricted account access: %v", err)
	}
}

func startPasskeyLogin(t *testing.T, s *Service) CeremonyStart {
	t.Helper()
	start, err := s.BeginPasskeyLogin(t.Context(), "browser", "csrf")
	if err != nil {
		t.Fatal(err)
	}
	opts := start.Options.(*protocol.CredentialAssertion).Response
	if len(opts.AllowedCredentials) != 0 || opts.UserVerification != protocol.VerificationRequired || opts.RelyingPartyID != "example.org" {
		t.Fatal("discoverable request must require UV at the configured RP without a credential list")
	}
	return start
}

func rejectPasskeyLogin(t *testing.T, s *Service, login CeremonyStart, response []byte) {
	t.Helper()
	auth, err := s.FinishPasskeyLogin(t.Context(), login.Transaction, "browser", "csrf", response)
	if !errors.Is(err, ErrUnauthenticated) || auth != (Credentials{}) {
		t.Fatalf("expected uniform rejection without credentials, got %v", err)
	}
}

func passkeyRegistration(t *testing.T, registration CeremonyStart, id []byte) ([]byte, *ecdsa.PrivateKey) {
	t.Helper()
	opts := registration.Options.(*protocol.CredentialCreation).Response
	selection := opts.AuthenticatorSelection
	if selection.ResidentKey != protocol.ResidentKeyRequirementRequired || selection.RequireResidentKey == nil ||
		!*selection.RequireResidentKey || selection.UserVerification != protocol.VerificationRequired {
		t.Fatal("expected a discoverable credential with user verification")
	}
	private, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	public, err := cbor.Marshal(map[int]any{1: 2, 3: -7, -1: 1, -2: private.X.FillBytes(make([]byte, 32)), -3: private.Y.FillBytes(make([]byte, 32))})
	if err != nil {
		t.Fatal(err)
	}
	rp := sha256.Sum256([]byte("example.org"))
	auth := append(rp[:], 0x45)                // UP, UV and attested credential data.
	auth = append(auth, make([]byte, 4+16)...) // Zero counter and AAGUID.
	auth = binary.BigEndian.AppendUint16(auth, uint16(len(id)))
	auth = append(auth, id...)
	auth = append(auth, public...)
	attestation, err := cbor.Marshal(map[string]any{"fmt": "none", "attStmt": map[string]any{}, "authData": auth})
	if err != nil {
		t.Fatal(err)
	}
	client, err := json.Marshal(map[string]any{"type": "webauthn.create", "challenge": opts.Challenge.String(), "origin": passkeyTestOrigin})
	if err != nil {
		t.Fatal(err)
	}
	encoded := base64.RawURLEncoding.EncodeToString
	body, err := json.Marshal(map[string]any{"id": encoded(id), "rawId": encoded(id), "type": "public-key",
		"response": map[string]any{"attestationObject": encoded(attestation), "clientDataJSON": encoded(client)}})
	if err != nil {
		t.Fatal(err)
	}
	return body, private
}
