package integrations

import (
	"context"
	"errors"
	"fmt"

	"github.com/baldaworks/balda/core/internal/apps/balda/integrationcmd"
	"github.com/google/uuid"
)

var ErrImportConfiguration = errors.New("invalid previous transport configuration")

// ImportStore serializes the one-time import with its completion marker.
type ImportStore interface {
	CredentialReader
	Imported(ctx context.Context) (bool, error)
	ImportOrigins(ctx context.Context, origins []integrationcmd.Origin) (bool, error)
}

// PreviousConnection contains validated settings supplied by the host.
// It is short lived and never passed to persistence or transport clients.
type PreviousConnection struct {
	ChannelType  string
	DisplayName  string
	SettingsJSON string
	Enabled      bool
	SubjectScope string
	Secrets      map[string]string `json:"-"`
}

// ImportPrevious loads old settings lazily. An existing marker is authoritative
// even when all of the original connections have since been deleted.
func ImportPrevious(ctx context.Context, store ImportStore, credentials *Credentials, load func() ([]PreviousConnection, error)) (bool, error) {
	imported, err := store.Imported(ctx)
	if err != nil {
		return false, err
	}
	if imported {
		return false, credentials.ValidateCredentials(ctx, store)
	}
	previous, err := load()
	if err != nil {
		return false, err
	}
	origins := make([]integrationcmd.Origin, 0, len(previous))
	seen := make(map[string]bool)
	for _, old := range previous {
		if old.ChannelType == "" || seen[old.ChannelType] {
			return false, integrationcmd.ErrConflict
		}
		seen[old.ChannelType] = true
		id := integrationcmd.ID(uuid.NewString())
		origin := integrationcmd.Origin{Record: integrationcmd.Record{
			Revision: integrationcmd.Revision{ID: id, Version: 1}, ChannelType: old.ChannelType, DisplayName: old.DisplayName,
			SettingsJSON: old.SettingsJSON, Enabled: old.Enabled,
		}, SubjectScope: old.SubjectScope}
		if len(old.Secrets) == 0 {
			return false, ErrImportConfiguration
		}
		for purpose, value := range old.Secrets {
			plaintext := []byte(value)
			frame, err := credentials.Protect(id, purpose, plaintext)
			clear(plaintext)
			if err != nil {
				return false, fmt.Errorf("protect imported credentials with balda.security.key: %w", err)
			}
			origin.Credentials = append(origin.Credentials, frame)
		}
		origins = append(origins, origin)
	}
	wrote, err := store.ImportOrigins(ctx, origins)
	if err != nil || wrote {
		return wrote, err
	}
	// A concurrent startup won the import. Check the winner's credentials.
	return false, credentials.ValidateCredentials(ctx, store)
}
