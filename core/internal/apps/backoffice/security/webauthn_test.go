//go:build unit || (!integration && !e2e)

package security

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"testing"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
	"github.com/fxamacker/cbor/v2"
	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/protocol/webauthncose"
	libwebauthn "github.com/go-webauthn/webauthn/webauthn"
	"github.com/stretchr/testify/require"
)

func TestWebAuthnCapabilityUsesExactSecureOrigin(t *testing.T) {
	for _, test := range []struct {
		origin string
		usable bool
	}{
		{"https://admin.example.org", true}, {"http://localhost:8095", true},
		{"http://127.0.0.1:8095", false}, {"https://127.0.0.1", false},
		{"http://admin.example.org", false}, {"https://user@admin.example.org", false},
	} {
		t.Run(test.origin, func(t *testing.T) {
			engine, err := newWebAuthnEngine(test.origin)
			if (err == nil && engine != nil) != test.usable {
				t.Fatalf("capability=%t error=%v", engine != nil, err)
			}
		})
	}
}

func TestWebAuthnRegistrationStandardsVector(t *testing.T) {
	u := usercmd.User{ID: "admin-vector", Username: "admin", DisplayName: "Admin"}
	engine, err := newWebAuthnEngine("https://example.org")
	require.NoError(t, err)
	for _, test := range []struct{ name, origin, flags, rpID, challenge string }{
		{"valid", "https://example.org", "5d", "example.org", ""},
		{"wrong origin", "https://evil.example.org", "5d", "example.org", ""},
		{"missing UV", "https://example.org", "59", "example.org", ""},
		{"wrong RP", "https://example.org", "5d", "evil.example.org", ""},
		{"wrong challenge", "https://example.org", "5d", "example.org", "other-challenge"},
	} {
		t.Run(test.name, func(t *testing.T) {
			body, challenge := registrationVector(t, test.origin, test.flags)
			if test.challenge != "" {
				challenge = test.challenge
			}
			state := libwebauthn.SessionData{Challenge: challenge, RelyingPartyID: test.rpID, Origin: engine.origin,
				UserID: []byte(u.ID), UserVerification: protocol.VerificationRequired,
				CredParams: []protocol.CredentialParameter{{Type: protocol.PublicKeyCredentialType, Algorithm: webauthncose.AlgES256}}}
			key, err := engine.verify(u, usercmd.MFACredential{}, state, body, true)
			if test.name == "valid" {
				require.NoError(t, err)
				require.True(t, key.Flags.UserVerified)
			} else {
				require.ErrorIs(t, err, ErrUnauthenticated)
			}
		})
	}
}

func TestWebAuthnAssertionRealSignatures(t *testing.T) {
	u := usercmd.User{ID: "assertion-admin", Username: "admin", DisplayName: "Admin"}
	e, err := newWebAuthnEngine("https://example.org")
	require.NoError(t, err)
	private, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	publicKey, err := cbor.Marshal(map[int]any{1: 2, 3: -7, -1: 1, -2: private.X.FillBytes(make([]byte, 32)), -3: private.Y.FillBytes(make([]byte, 32))})
	require.NoError(t, err)
	for _, test := range []struct {
		name, origin, challenge string
		flags                   byte
		stored, presented       uint32
		tamper                  bool
	}{
		{"valid", e.origin, "challenge", 0x05, 0, 1, false},
		{"synced zero", e.origin, "challenge", 0x05, 0, 0, false},
		{"wrong origin", "https://evil.example.org", "challenge", 0x05, 0, 1, false},
		{"wrong challenge", e.origin, "other", 0x05, 0, 1, false},
		{"missing UV", e.origin, "challenge", 0x01, 0, 1, false},
		{"bad signature", e.origin, "challenge", 0x05, 0, 1, true},
		{"clone counter", e.origin, "challenge", 0x05, 5, 4, false},
		{"counter reset", e.origin, "challenge", 0x05, 5, 0, false},
		{"backup eligibility changed", e.origin, "challenge", 0x0d, 0, 1, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			libraryKey := &libwebauthn.Credential{ID: []byte("credential"), PublicKey: publicKey}
			libraryKey.Authenticator.SignCount = test.stored
			key, err := e.credential(u.ID, "factor", libraryKey, time.Now().UTC(), time.Time{})
			require.NoError(t, err)
			state := libwebauthn.SessionData{Challenge: "challenge", RelyingPartyID: e.rpID, Origin: e.origin,
				UserID: []byte(u.ID), AllowedCredentialIDs: [][]byte{key.CredentialID}, UserVerification: protocol.VerificationRequired}
			client, err := json.Marshal(map[string]any{"type": "webauthn.get", "challenge": test.challenge, "origin": test.origin, "crossOrigin": false})
			require.NoError(t, err)
			rpHash := sha256.Sum256([]byte(e.rpID))
			auth := append(append([]byte(nil), rpHash[:]...), test.flags)
			auth = binary.BigEndian.AppendUint32(auth, test.presented)
			clientHash := sha256.Sum256(client)
			message := sha256.Sum256(append(append([]byte(nil), auth...), clientHash[:]...))
			signature, err := ecdsa.SignASN1(rand.Reader, private, message[:])
			require.NoError(t, err)
			if test.tamper {
				signature[len(signature)-1] ^= 1
			}
			body, err := json.Marshal(map[string]any{"id": base64.RawURLEncoding.EncodeToString(key.CredentialID),
				"rawId": base64.RawURLEncoding.EncodeToString(key.CredentialID), "type": "public-key",
				"response": map[string]any{"clientDataJSON": base64.RawURLEncoding.EncodeToString(client),
					"authenticatorData": base64.RawURLEncoding.EncodeToString(auth), "signature": base64.RawURLEncoding.EncodeToString(signature)}})
			require.NoError(t, err)
			verified, err := e.verify(u, key, state, body, false)
			if test.name == "valid" || test.name == "synced zero" {
				require.NoError(t, err)
				require.Equal(t, test.presented, verified.Authenticator.SignCount)
			} else {
				require.ErrorIs(t, err, ErrUnauthenticated)
			}
		})
	}
}
