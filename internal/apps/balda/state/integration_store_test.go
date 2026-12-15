package state

import (
	"bytes"
	"encoding/base64"
	"errors"
	"testing"

	"github.com/baldaworks/balda/internal/apps/balda/integrationcmd"
	"github.com/baldaworks/balda/internal/apps/balda/integrations"
	"github.com/baldaworks/balda/internal/apps/balda/secrets"
)

func transportCredentials(t *testing.T, key string) *integrations.Credentials {
	t.Helper()
	root, err := secrets.NewRoot(key)
	if err != nil {
		t.Fatal(err)
	}
	protector, err := root.Protector(secrets.ScopeIntegrationCredential)
	if err != nil {
		t.Fatal(err)
	}
	return integrations.NewCredentials(protector)
}

func checkIntegrationStorage(t *testing.T, provider Provider, reopen func() (Provider, error)) {
	t.Helper()
	ctx := t.Context()
	store := provider.Integrations()
	empty := transportCredentials(t, "")
	if err := empty.ValidateCredentials(ctx, store); err != nil {
		t.Fatalf("no credentials and no key: %v", err)
	}
	const first = "02c6074d-6a2e-4ade-afd1-52ce2d229ed0"
	const second = "999263c9-9b22-410b-b02c-b66159780d50"
	record := integrationcmd.Record{
		Revision:    integrationcmd.Revision{ID: first, Version: 1},
		ChannelType: "telegram", AccountKey: "fixture-bot", DisplayName: "Bot", SettingsJSON: "{}",
	}
	unverified := record
	unverified.AccountKey = ""
	if err := store.Create(ctx, unverified, nil); !errors.Is(err, integrationcmd.ErrUnavailable) {
		t.Fatalf("normal creation without confirmed account: %v", err)
	}
	invalid := record
	invalid.ID = "00000000-0000-0000-0000-000000000000"
	if err := store.Create(ctx, invalid, nil); !errors.Is(err, integrationcmd.ErrUnavailable) {
		t.Fatalf("nil UUID: %v", err)
	}
	raw := []byte("synthetic credential")
	if _, err := empty.Protect(first, "token", raw); !errors.Is(err, secrets.ErrUnavailable) {
		t.Fatalf("write without key: %v", err)
	}
	key := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{3}, 32))
	credential, err := transportCredentials(t, key).Protect(first, "token", raw)
	if err != nil {
		t.Fatal(err)
	}
	// A failed credential insert must also roll back the account claim.
	if err := store.Create(ctx, record, []integrationcmd.ProtectedCredential{credential, credential}); !errors.Is(err, integrationcmd.ErrUnavailable) {
		t.Fatalf("duplicate credential: %v", err)
	}
	if err := store.Create(ctx, record, []integrationcmd.ProtectedCredential{credential}); err != nil {
		t.Fatal(err)
	}
	duplicate := record
	duplicate.ID = second
	if err := store.Create(ctx, duplicate, nil); !errors.Is(err, integrationcmd.ErrConflict) {
		t.Fatalf("duplicate disabled account: %v", err)
	}
	change := integrationcmd.SetEnabled{Expected: record.Revision, Enabled: true}
	updated, err := store.SetEnabled(ctx, change)
	if err != nil || updated.ID != first || updated.Version != 2 {
		t.Fatalf("enable: revision=%v err=%v", updated, err)
	}
	change.Enabled = false
	if _, err := store.SetEnabled(ctx, change); !errors.Is(err, integrationcmd.ErrConflict) {
		t.Fatalf("stale change: %v", err)
	}
	checkOfflineTransportIdentity(t, store)
	if err := provider.Close(); err != nil {
		t.Fatal(err)
	}
	next, err := reopen()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = next.Close() })
	store = next.Integrations()
	if err := empty.ValidateCredentials(ctx, store); !errors.Is(err, secrets.ErrUnavailable) {
		t.Fatalf("missing key on restart: %v", err)
	}
	frames, err := store.Credentials(ctx)
	if err != nil || len(frames) != 1 || !bytes.Equal(frames[0].Ciphertext, credential.Ciphertext) {
		t.Fatalf("retained frames after restart: count=%d err=%v", len(frames), err)
	}
	value, err := transportCredentials(t, key).Open(frames[0])
	if err != nil || !bytes.Equal(value, raw) {
		t.Fatal("credential changed across restart")
	}
	clear(value)
}

// An imported connection must be addressable by its own UUID before an
// adapter has ever contacted the service, including when disabled.
func checkOfflineTransportIdentity(t *testing.T, store IntegrationStore) {
	t.Helper()
	s, ok := store.(*sqlIntegrationStore)
	if !ok {
		t.Fatal("expected SQL integration store")
	}
	ctx := t.Context()
	tx, err := s.users.begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	record := integrationcmd.Record{
		Revision:    integrationcmd.Revision{ID: "bce71eb7-05c0-4c8f-a563-1a9253022b03", Version: 1},
		ChannelType: "slackagent", DisplayName: "Slack", SettingsJSON: "{}",
	}
	if err := s.insert(ctx, tx, record, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, s.users.bind(`INSERT INTO balda_integration_origins
		(channel_type, integration_id) VALUES (?, ?)`), record.ChannelType, record.ID); err != nil {
		t.Fatal(err)
	}
	var id string
	if err := tx.QueryRowContext(ctx, `SELECT i.integration_id FROM balda_integrations i
		JOIN balda_integration_origins o ON o.integration_id = i.integration_id
		WHERE o.channel_type = 'slackagent' AND i.account_key IS NULL AND i.enabled = 0`).Scan(&id); err != nil || id != string(record.ID) {
		t.Fatalf("offline connection ID = %q, err=%v", id, err)
	}
	record.ID = "dedcd34d-9bb3-48d7-b4ed-cdebf1ebd7cf"
	if err := s.insert(ctx, tx, record, nil); !errors.Is(err, integrationcmd.ErrConflict) {
		t.Fatalf("second unconfirmed connection for one transport: %v", err)
	}
}
