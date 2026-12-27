package security

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// registrationVector is the W3C WebAuthn L3 none/ES256 test vector with its
// unsigned authenticator flags varied to exercise mandatory UV.
func registrationVector(t *testing.T, origin, flagsHex string) ([]byte, string) {
	t.Helper()
	const (
		attestationHex = "a363666d74646e6f6e656761747453746d74a068617574684461746158a4bfabc37432958b063360d3ad6461c9c4735ae7f8edd46592a5e0f01452b2e4b559000000008446ccb9ab1db374750b2367ff6f3a1f0020f91f391db4c9b2fde0ea70189cba3fb63f579ba6122b33ad94ff3ec330084be4a5010203262001215820afefa16f97ca9b2d23eb86ccb64098d20db90856062eb249c33a9b672f26df61225820930a56b87a2fca66334b03458abf879717c12cc68ed73290af2e2664796b9220"
		clientHex      = "7b2274797065223a22776562617574686e2e637265617465222c226368616c6c656e6765223a22414d4d507434557878475453746e63647134313759447742466938767049612d7077386f4f755657345441222c226f726967696e223a2268747470733a2f2f6578616d706c652e6f7267222c2263726f73734f726967696e223a66616c73652c22657874726144617461223a22636c69656e74446174614a534f4e206d617920626520657874656e6465642077697468206164646974696f6e616c206669656c647320696e20746865206675747572652c207375636820617320746869733a20426b5165446a646354427258426941774a544c453551227d"
		credentialHex  = "f91f391db4c9b2fde0ea70189cba3fb63f579ba6122b33ad94ff3ec330084be4"
		challengeHex   = "00c30fb78531c464d2b6771dab8d7b603c01162f2fa486bea70f283ae556e130"
		rpHashHex      = "bfabc37432958b063360d3ad6461c9c4735ae7f8edd46592a5e0f01452b2e4b5"
	)
	attestation := strings.Replace(attestationHex, rpHashHex+"59", rpHashHex+flagsHex, 1)
	clientData := decodeHex(t, clientHex)
	var client map[string]any
	require.NoError(t, json.Unmarshal(clientData, &client))
	client["origin"] = origin
	clientData, err := json.Marshal(client)
	require.NoError(t, err)
	credentialID := decodeHex(t, credentialHex)
	response := map[string]any{
		"id": base64.RawURLEncoding.EncodeToString(credentialID), "rawId": base64.RawURLEncoding.EncodeToString(credentialID), "type": "public-key",
		"response": map[string]any{
			"attestationObject": base64.RawURLEncoding.EncodeToString(decodeHex(t, attestation)),
			"clientDataJSON":    base64.RawURLEncoding.EncodeToString(clientData),
		},
	}
	body, err := json.Marshal(response)
	require.NoError(t, err)
	return body, base64.RawURLEncoding.EncodeToString(decodeHex(t, challengeHex))
}

func decodeHex(t *testing.T, value string) []byte {
	t.Helper()
	decoded, err := hex.DecodeString(value)
	require.NoError(t, err)
	return decoded
}
