//go:build unit || (!integration && !e2e)

package integrations

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/integrationcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/secrets"
	"github.com/stretchr/testify/require"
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

type pendingOriginStore struct {
	origin integrationcmd.Record
	frame  integrationcmd.ProtectedCredential
}

func (*pendingOriginStore) CheckAuthority(context.Context, integrationcmd.Authority) error {
	return nil
}

func (*pendingOriginStore) Commit(context.Context, integrationcmd.Mutation) error {
	panic("management check must not write")
}

func (s *pendingOriginStore) Get(context.Context, integrationcmd.ID) (integrationcmd.Record, error) {
	return s.origin, nil
}

func (s *pendingOriginStore) List(context.Context) ([]integrationcmd.Record, error) {
	return []integrationcmd.Record{s.origin}, nil
}

func (s *pendingOriginStore) CredentialsFor(context.Context, integrationcmd.Revision) ([]integrationcmd.ProtectedCredential, error) {
	return []integrationcmd.ProtectedCredential{s.frame}, nil
}

func TestUnconfirmedImportRetainsItsAccount(t *testing.T) {
	ctx := t.Context()
	root, err := secrets.NewRoot(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32)))
	require.NoError(t, err)
	protector, err := root.Protector(secrets.ScopeIntegrationCredential)
	require.NoError(t, err)
	credentials := NewCredentials(protector)
	frame, err := credentials.Protect("original", "token", []byte("before"))
	require.NoError(t, err)
	store := &pendingOriginStore{origin: integrationcmd.Record{
		Revision:    integrationcmd.Revision{ID: "original", Version: 1},
		ChannelType: "telegram", SettingsJSON: "{}", Enabled: false,
	}, frame: frame}
	accounts := map[string]string{"before": "A", "rotated": "A", "replacement": "B"}
	service := NewService(store, nil, credentials, "", map[string]Verify{
		"telegram": func(_ context.Context, _ integrationcmd.Options, keys map[string]string) (string, error) {
			return accounts[keys["token"]], nil
		},
	}, func(context.Context, string) (bool, bool, error) { return true, true, nil })
	var actor integrationcmd.Authority
	in := integrationcmd.Input{ChannelType: "telegram", DisplayName: "Support", Expected: store.origin.Revision,
		Secrets: map[string]string{"token": "replacement"}}
	require.ErrorIs(t, service.Check(ctx, actor, in), field("credentials", "different_account"))
	in.Secrets["token"] = "rotated"
	require.NoError(t, service.Check(ctx, actor, in))
	in.Expected = integrationcmd.Revision{}
	require.ErrorIs(t, service.Check(ctx, actor, in), integrationcmd.ErrDuplicate)
	in.Secrets["token"] = "replacement"
	require.NoError(t, service.Check(ctx, actor, in))
	delete(accounts, "before")
	in.Expected = store.origin.Revision
	require.ErrorIs(t, service.Check(ctx, actor, in), integrationcmd.ErrUnavailable)
}
