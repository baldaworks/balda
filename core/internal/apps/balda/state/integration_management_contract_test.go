//go:build integration && (sqlite || postgres)

package state

import (
	"encoding/base64"
	"path/filepath"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/integrationcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/providers"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func checkIntegrationManagement(t *testing.T, open contractOpener) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "connections.db")
	p, err := open(ctx, path)
	require.NoError(t, err)
	defer func() { closeContractProvider(t, p) }()
	actor := contractMCPMutation(t, p).Authority
	a := integrationcmd.Authority{UserID: actor.UserID, UserVersion: actor.UserVersion, SessionID: actor.SessionID, SessionVersion: actor.SessionVersion,
		CredentialVersion: actor.CredentialVersion, MFAVersion: actor.MFAVersion, At: actor.At}
	store := p.Integrations()
	require.NoError(t, store.CheckAuthority(ctx, a))
	r := integrationcmd.Record{Revision: integrationcmd.Revision{ID: integrationcmd.ID(uuid.NewString()), Version: 1}, ChannelType: "telegram", AccountKey: "42", DisplayName: "one", SettingsJSON: "{}", Enabled: true}
	keys := transportCredentials(t, base64.StdEncoding.EncodeToString(make([]byte, 32)))
	frame, err := keys.Protect(r.ID, "token", []byte("old"))
	require.NoError(t, err)
	change := integrationcmd.Mutation{Action: integrationcmd.Create, Authority: a, Record: r, Credentials: []integrationcmd.ProtectedCredential{frame}}
	require.NoError(t, store.Commit(ctx, change))
	require.NoError(t, providers.New(nil, p.ProviderManagement(), nil).ImportDefault(ctx, "legacy"))
	require.NoError(t, store.PinLegacyProviders(ctx))
	pinned, err := store.Get(ctx, r.ID)
	require.NoError(t, err)
	require.Equal(t, "legacy", pinned.ProviderID)
	selected, err := store.ConversationProvider(ctx, string(r.ID))
	require.NoError(t, err)
	require.Equal(t, "legacy", selected)
	change.Expected = r.Revision
	change.Action = integrationcmd.Update
	change.Record.Version++
	change.Record.DisplayName = "two"
	rotated, err := keys.Protect(r.ID, "token", []byte("new"))
	require.NoError(t, err)
	change.Credentials = []integrationcmd.ProtectedCredential{rotated, rotated}
	require.ErrorIs(t, store.Commit(ctx, change), integrationcmd.ErrUnavailable)
	frames, err := store.CredentialsFor(ctx, r.Revision)
	require.NoError(t, err)
	require.Equal(t, []integrationcmd.ProtectedCredential{frame}, frames)
	change.Credentials = change.Credentials[:1]
	stale := change
	stale.Authority.SessionVersion++
	require.ErrorIs(t, store.Commit(ctx, stale), integrationcmd.ErrConflict)
	require.NoError(t, store.Commit(ctx, change))
	require.ErrorIs(t, store.Commit(ctx, change), integrationcmd.ErrConflict)
	require.NoError(t, store.PinLegacyProviders(ctx))
	inherited, err := store.Get(ctx, r.ID)
	require.NoError(t, err)
	require.Empty(t, inherited.ProviderID)
	frames, err = store.CredentialsFor(ctx, change.Record.Revision)
	require.NoError(t, err)
	require.Equal(t, change.Credentials, frames)
	change.Expected = change.Record.Revision
	change.Record.Version++
	change.Action = integrationcmd.Delete
	require.NoError(t, store.Commit(ctx, change))
	retained, err := store.Get(ctx, r.ID)
	require.NoError(t, err)
	require.True(t, retained.Deleted)
	require.False(t, retained.Enabled)
	frames, err = store.Credentials(ctx)
	require.NoError(t, err)
	require.Empty(t, frames)
}
