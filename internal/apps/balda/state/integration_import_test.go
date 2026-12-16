package state

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"sync"
	"testing"

	"github.com/baldaworks/balda/internal/apps/balda/chatarchivecmd"
	"github.com/baldaworks/balda/internal/apps/balda/integrationcmd"
	"github.com/baldaworks/balda/internal/apps/balda/integrations"
	"github.com/baldaworks/balda/internal/apps/balda/secrets"
	"github.com/stretchr/testify/require"
)

func checkTransportImport(t *testing.T, p Provider, reopen func() (Provider, error)) {
	t.Helper()
	ctx := t.Context()
	store := p.Integrations()
	db := store.(*sqlIntegrationStore).users.db
	oldLive := SessionRecord{SessionID: "tg-70-9", ChannelType: "telegram", AddressKey: "70:9"}
	previous := chatarchivecmd.Intent{
		Token: "completed", Outcome: chatarchivecmd.OutcomeCompleted, BindingFingerprint: liveFingerprint(&oldLive, "archive-topic"),
		Session: chatarchivecmd.Session{ID: "archive-topic", Location: chatarchivecmd.Location{Channel: "telegram", AddressKey: "70:9"}},
	}
	data, err := json.Marshal(previous)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, store.(*sqlIntegrationStore).users.bind(`INSERT INTO balda_archive_lifecycle_intents(token,channel_type,address_key,outcome,record_json) VALUES ('completed','telegram','70:9','completed',?)`), string(data))
	require.NoError(t, err)
	cred := transportCredentials(t, base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{23}, 32)))
	load := func() ([]integrations.PreviousConnection, error) {
		return []integrations.PreviousConnection{
			{ChannelType: "telegram", DisplayName: "Telegram", Enabled: true, SubjectScope: "global", SettingsJSON: "{}", Secrets: map[string]string{"token": "fixture-secret"}},
			{ChannelType: "slackagent", DisplayName: "Slack Agent", SettingsJSON: "{}", Secrets: map[string]string{"bot_token": "fixture-disabled", "signing_secret": "fixture-signing"}},
		}, nil
	}
	_, err = integrations.ImportPrevious(ctx, store, transportCredentials(t, ""), load)
	require.ErrorIs(t, err, secrets.ErrUnavailable)
	_, err = db.ExecContext(ctx, `INSERT INTO balda_user_bindings(binding_id,user_id,channel_type,principal,created_at,updated_at)
        VALUES ('ambiguous','fixture-user','slackagent','T2:U1','2026-10-01T00:00:00Z','2026-10-01T00:00:00Z')`)
	require.NoError(t, err)
	_, err = integrations.ImportPrevious(ctx, store, cred, load)
	require.ErrorIs(t, err, integrationcmd.ErrConflict)
	_, err = db.ExecContext(ctx, `DELETE FROM balda_user_bindings WHERE binding_id='ambiguous'`)
	require.NoError(t, err)
	_, err = integrations.ImportPrevious(ctx, store, cred, func() ([]integrations.PreviousConnection, error) { list, _ := load(); return list[1:], nil })
	require.ErrorIs(t, err, integrationcmd.ErrConflict)
	_, err = integrations.ImportPrevious(ctx, store, cred, func() ([]integrations.PreviousConnection, error) {
		list, _ := load()
		list[1].SettingsJSON = "{"
		return list, nil
	})
	require.ErrorIs(t, err, integrationcmd.ErrUnavailable)
	imported, err := store.Imported(ctx)
	require.NoError(t, err)
	require.False(t, imported)
	records, err := store.List(ctx)
	require.NoError(t, err)
	require.Empty(t, records)
	frames, err := store.Credentials(ctx)
	require.NoError(t, err)
	require.Empty(t, frames)
	old, found, err := p.Sessions().GetBySessionID(ctx, "tg-70-9")
	require.NoError(t, err)
	require.True(t, found)
	require.Empty(t, old.IntegrationID)

	other, err := reopen()
	require.NoError(t, err)
	t.Cleanup(func() { _ = other.Close() })
	var wg sync.WaitGroup
	start := make(chan struct{})
	type outcome struct {
		wrote bool
		err   error
	}
	results := make(chan outcome, 2)
	for _, candidate := range []IntegrationStore{store, other.Integrations()} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			wrote, err := integrations.ImportPrevious(ctx, candidate, cred, load)
			results <- outcome{wrote, err}
		}()
	}
	close(start)
	wg.Wait()
	a, b := <-results, <-results
	require.NoError(t, a.err)
	require.NoError(t, b.err)
	require.NotEqual(t, a.wrote, b.wrote)
	destinations, err := store.Destinations(ctx, "telegram")
	require.NoError(t, err)
	require.True(t, destinations.Imported)
	id := destinations.OriginID
	require.NotEmpty(t, id)
	records, err = store.List(ctx)
	require.NoError(t, err)
	require.Len(t, records, 2)
	frames, err = store.Credentials(ctx)
	require.NoError(t, err)
	require.Len(t, frames, 3)
	for _, frame := range frames {
		require.False(t, bytes.Contains(frame.Ciphertext, []byte("fixture-")))
	}
	require.NoError(t, cred.ValidateCredentials(ctx, store))
	session, found, err := p.Sessions().GetByAddress(ctx, id, "telegram", "70:9")
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, "tg-70-9", session.SessionID)
	require.Equal(t, "archive-topic", session.ArchiveID)
	job, found, err := p.ScheduledJobs().GetByID(ctx, "follow-up")
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, id, job.IntegrationID)
	alias, found, err := p.Aliases().Get(ctx, "team")
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, id, alias.IntegrationID)
	offset, err := p.IntegrationPollingOffsetStore(id).Load(ctx)
	require.NoError(t, err)
	require.Equal(t, 123, offset)
	oldLive.IntegrationID = id
	_, err = p.ChatArchive().Activate(ctx, "completed", &oldLive)
	require.NoError(t, err)
	oldLive.UserID = "changed"
	_, err = p.ChatArchive().Activate(ctx, "completed", &oldLive)
	require.ErrorIs(t, err, chatarchivecmd.ErrConflict)
	var raw string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT record_json FROM balda_archive_sessions WHERE archive_id='archive-topic'`).Scan(&raw))
	var archive chatarchivecmd.Session
	require.NoError(t, json.Unmarshal([]byte(raw), &archive))
	require.Equal(t, id, archive.Location.IntegrationID)
	require.NoError(t, db.QueryRowContext(ctx, `SELECT record_json FROM balda_archive_lifecycle_intents WHERE token='fixture-intent'`).Scan(&raw))
	var intent chatarchivecmd.Intent
	require.NoError(t, json.Unmarshal([]byte(raw), &intent))
	require.Equal(t, id, intent.Session.Location.IntegrationID)
	_, found, err = p.Users().GetUserByIntegration(ctx, id, "telegram", "70")
	require.NoError(t, err)
	require.False(t, found)
	rev := integrationcmd.Revision{ID: integrationcmd.ID(id), Version: 1}
	require.NoError(t, store.ConfirmOrigin(ctx, rev, "42", "global"))
	_, found, err = p.Users().GetUserByIntegration(ctx, id, "telegram", "70")
	require.NoError(t, err)
	require.True(t, found)
	require.Error(t, store.ConfirmOrigin(ctx, rev, "43", "global"))
	legacy, err := store.Destinations(ctx, channelSlackAgent)
	require.NoError(t, err)
	require.Len(t, legacy.Connections, 1)
	require.False(t, legacy.Connections[0].Enabled)
	slackRev, err := store.SetEnabled(ctx, integrationcmd.SetEnabled{Expected: integrationcmd.Revision{ID: integrationcmd.ID(legacy.OriginID), Version: 1}, Enabled: true})
	require.NoError(t, err)
	require.ErrorIs(t, store.ConfirmOrigin(ctx, slackRev, "T2:BOT", "T2"), integrationcmd.ErrIdentity)
	require.NoError(t, store.ConfirmOrigin(ctx, slackRev, "T1:BOT", "T1"))
	_, found, err = p.Users().GetUserByIntegration(ctx, legacy.OriginID, channelSlackAgent, "T1:U1")
	require.NoError(t, err)
	require.True(t, found)
	_, err = store.SetEnabled(ctx, integrationcmd.SetEnabled{Expected: slackRev, Enabled: false})
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `UPDATE balda_integrations SET deleted=1 WHERE channel_type='slackagent' AND enabled=0`)
	require.NoError(t, err)
	next, err := reopen()
	require.NoError(t, err)
	t.Cleanup(func() { _ = next.Close() })
	wrote, err := integrations.ImportPrevious(ctx, next.Integrations(), cred, func() ([]integrations.PreviousConnection, error) {
		t.Fatal("read old settings after completion")
		return nil, nil
	})
	require.NoError(t, err)
	require.False(t, wrote)
	disabled, err := next.Integrations().Destinations(ctx, "slackagent")
	require.NoError(t, err)
	require.NotEmpty(t, disabled.OriginID)
	require.Empty(t, disabled.Connections)
}
