package integrations

import (
	"context"
	"encoding/json"

	"github.com/baldaworks/balda/core/internal/apps/balda/integrationcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/secrets"
)

// CredentialReader supplies retained frames, including disabled connections.
type CredentialReader interface {
	Credentials(ctx context.Context) ([]integrationcmd.ProtectedCredential, error)
}

// Credentials receives only the protector selected by trusted composition.
type Credentials struct {
	protector *secrets.Protector
}

// NewCredentials binds the integration scope to credential operations.
func NewCredentials(protector *secrets.Protector) *Credentials {
	return &Credentials{protector: protector}
}

// Protect seals a value before storage. The caller owns and clears plaintext.
func (c *Credentials) Protect(id integrationcmd.ID, purpose string, plaintext []byte) (integrationcmd.ProtectedCredential, error) {
	if id == "" || purpose == "" || len(plaintext) == 0 {
		return integrationcmd.ProtectedCredential{}, secrets.ErrUnavailable
	}
	frame, err := c.protector.Seal(plaintext, credentialAAD(id, purpose))
	if err != nil {
		return integrationcmd.ProtectedCredential{}, err
	}
	return integrationcmd.ProtectedCredential{ID: id, Purpose: purpose, Ciphertext: frame}, nil
}

// Open returns a temporary value. The caller must clear it after use.
func (c *Credentials) Open(record integrationcmd.ProtectedCredential) ([]byte, error) {
	return c.protector.Open(record.Ciphertext, credentialAAD(record.ID, record.Purpose))
}

func credentialAAD(id integrationcmd.ID, purpose string) []byte {
	// Fixed string tuple keeps the two fields unambiguous across transports.
	aad, _ := json.Marshal([2]string{string(id), purpose})
	return aad
}

// ValidateCredentials checks retained frames without changing any records.
func (c *Credentials) ValidateCredentials(ctx context.Context, store CredentialReader) error {
	records, err := store.Credentials(ctx)
	if err != nil {
		return err
	}
	for _, record := range records {
		value, err := c.Open(record)
		clear(value)
		if err != nil {
			return err
		}
	}
	return nil
}
