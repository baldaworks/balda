//go:build integration

package state

import (
	"bytes"
	"encoding/base64"
	"errors"
	"testing"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/chatarchivecmd"
	"github.com/google/uuid"

	"github.com/baldaworks/balda/core/internal/apps/balda/integrationcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/integrations"
	"github.com/baldaworks/balda/core/internal/apps/balda/secrets"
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
	list, err := store.List(ctx)
	if err != nil || len(list) != 1 || list[0] != record {
		t.Fatalf("desired integrations = %+v, %v", list, err)
	}
	inventory, err := store.Destinations(ctx, record.ChannelType)
	if err != nil || inventory.Imported || inventory.OriginID != "" || len(inventory.Connections) != 1 || inventory.Connections[0].ID != first || inventory.Connections[0].Enabled {
		t.Fatalf("disabled destination inventory: %+v, err=%v", inventory, err)
	}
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
	saved, err := store.Get(ctx, first)
	if err != nil || saved.Revision != updated || !saved.Enabled {
		t.Fatalf("saved revision = %+v, %v", saved, err)
	}
	if _, err := store.SetEnabled(ctx, change); !errors.Is(err, integrationcmd.ErrConflict) {
		t.Fatalf("stale change: %v", err)
	}
	original, replacement := checkOfflineTransportIdentity(t, store)
	checkSessionAddresses(t, provider)
	for id, want := range map[string]int{first: 42, second: 1234} {
		if err := provider.IntegrationPollingOffsetStore(id).Save(ctx, want); err != nil {
			t.Fatal(err)
		}
	}
	if err := provider.Close(); err != nil {
		t.Fatal(err)
	}
	next, err := reopen()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = next.Close() })
	store = next.Integrations()
	origins, err := store.Destinations(ctx, "slackagent")
	if err != nil || origins.OriginID != original || len(origins.Connections) != 1 || origins.Connections[0].ID != replacement {
		t.Fatalf("recreated channel inherited original scope: %+v, %v", origins, err)
	}
	checkRestoredAddresses(t, next)
	for id, want := range map[string]int{first: 42, second: 1234} {
		if got, err := next.IntegrationPollingOffsetStore(id).Load(ctx); err != nil || got != want {
			t.Fatalf("cursor %q = %d, %v", id, got, err)
		}
	}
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
func checkOfflineTransportIdentity(t *testing.T, store IntegrationStore) (string, string) {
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
	// A replacement connection cannot take over the historical memory key.
	if _, err := tx.ExecContext(ctx, s.users.bind(`UPDATE balda_integrations SET deleted = 1 WHERE integration_id = ?`), id); err != nil {
		t.Fatal(err)
	}
	record.AccountKey = "replacement"
	if err := s.insert(ctx, tx, record, nil); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return id, string(record.ID)
}

func checkSessionAddresses(t *testing.T, p Provider) {
	t.Helper()
	ctx := t.Context()
	now := time.Now().UTC()
	for _, address := range []string{"70:0", "70:9"} {
		var intents []chatarchivecmd.Intent
		for _, id := range []string{"02c6074d-6a2e-4ade-afd1-52ce2d229ed0", "999263c9-9b22-410b-b02c-b66159780d50"} {
			location := chatarchivecmd.Location{IntegrationID: id, Channel: "telegram", AddressKey: address, Locator: "telegram:" + address}
			sessionID := id + "/" + address
			rec := chatarchivecmd.Session{
				ID: uuid.NewString(), StableID: sessionID, RuntimeID: sessionID,
				Persistence: chatarchivecmd.PersistenceDurable, BootID: "test", Location: location, StartedAt: now, ObservedAt: now,
			}
			created, err := p.ChatArchive().Begin(ctx, chatarchivecmd.Intent{
				Token: uuid.NewString(), Kind: chatarchivecmd.KindFresh, Session: rec, At: now,
			})
			if err != nil {
				t.Fatal(err)
			}
			intents = append(intents, created)
		}
		for _, intent := range intents {
			loc := intent.Session.Location
			pending, err := p.ChatArchive().Pending(ctx, loc.IntegrationID, loc.Channel, address)
			if err != nil || pending.Token != intent.Token {
				t.Fatalf("pending operation for %s: %v, %v", loc.IntegrationID, pending, err)
			}
			live := SessionRecord{
				IntegrationID: loc.IntegrationID, SessionID: intent.Session.StableID, ChannelType: loc.Channel,
				AddressKey: address, AddressJSON: "{}", Status: SessionStatusActive,
			}
			if _, err := p.ChatArchive().Activate(ctx, intent.Token, &live); err != nil {
				t.Fatal(err)
			}
			live.IntegrationID = "unrelated"
			if err := p.Sessions().Upsert(ctx, live); err == nil {
				t.Fatal("reassigned a persisted session to an unrelated connection")
			}
		}
	}
}

func checkRestoredAddresses(t *testing.T, p Provider) {
	t.Helper()
	ctx := t.Context()
	for _, address := range []string{"70:0", "70:9"} {
		for _, id := range []string{"", "02c6074d-6a2e-4ade-afd1-52ce2d229ed0", "999263c9-9b22-410b-b02c-b66159780d50"} {
			saved, found, err := p.Sessions().GetByAddress(ctx, id, "telegram", address)
			if err != nil || !found || saved.IntegrationID != id {
				t.Fatalf("restore %q at %s: %v, found=%v", id, address, err, found)
			}
			if id == "" {
				if saved.SessionID != "tg-70-"+address[3:] {
					t.Fatalf("changed previous session ID: %s", saved.SessionID)
				}
				continue
			}
			rec, err := p.ChatArchive().Get(ctx, saved.ArchiveID)
			if err != nil || rec.StableID != id+"/"+address || rec.Location.IntegrationID != id || rec.Location.Locator != "telegram:"+address {
				t.Fatalf("wrong restored archive: %+v, err=%v", rec, err)
			}
		}
	}
}
