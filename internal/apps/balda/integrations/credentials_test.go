package integrations

import (
	"bytes"
	"encoding/base64"
	"errors"
	"testing"

	"github.com/baldaworks/balda/internal/apps/balda/secrets"
)

func TestIntegrationCredentialBinding(t *testing.T) {
	root, err := secrets.NewRoot(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	protector, err := root.Protector(secrets.ScopeIntegrationCredential)
	if err != nil {
		t.Fatal(err)
	}
	credentials := NewCredentials(protector)
	record, err := credentials.Protect("first", "bot_token", []byte("sample"))
	if err != nil {
		t.Fatal(err)
	}
	value, err := credentials.Open(record)
	if err != nil || string(value) != "sample" {
		t.Fatal("could not open original value")
	}
	clear(value)
	wrongID, wrongPurpose := record, record
	wrongID.ID = "second"
	wrongPurpose.Purpose = "signing_secret"
	if _, err := credentials.Open(wrongID); !errors.Is(err, secrets.ErrUnavailable) {
		t.Fatalf("different connection: %v", err)
	}
	if _, err := credentials.Open(wrongPurpose); !errors.Is(err, secrets.ErrUnavailable) {
		t.Fatalf("different credential purpose: %v", err)
	}
}
