//go:build integration

package main

import (
	"bytes"
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/integrationcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/integrations"
	"github.com/baldaworks/balda/core/internal/apps/balda/secrets"
	"github.com/baldaworks/balda/core/internal/apps/balda/state"
	"github.com/baldaworks/balda/core/internal/apps/balda/statetest"
	"github.com/baldaworks/runtime/v2/appconfig"
	"github.com/stretchr/testify/require"
)

func TestPreviousTransportSettings(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, ".config", "balda", "config.yaml")
	config := acpTestRuntime + `balda:
  telegram:
    token: yaml-token
    webhook:
      enabled: true
      url: https://example.test/base/gateway/telegram/webhook
      auth_token: hook-credential
  http:
    base_url: https://example.test
    base_path: /base
  slack:
    agent:
      enabled: false
      suggested_prompts: true
    bot_token: offline-slack
    signing_secret: offline-signing
  mattermost:
    enabled: true
    bot_user_id: bot
    bot_username: helper
    server_url: https://MM.example.test/
    token: offline-mattermost
  zulip:
    bot_email: helper@example.test
    server_url: https://zulip.example.test/
    api_key: offline-zulip
    webhook_token: offline-webhook
    webhook:
      enabled: false
`
	require.NoError(t, writeFile(path, config))
	require.NoError(t, os.Chmod(path, 0400))
	t.Setenv("BALDA_TELEGRAM_TOKEN", "environment-token")
	t.Setenv("BALDA_SECURITY_KEY", base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{13}, 32)))
	opts := appconfig.AppLoadOptions{AppName: "balda", DefaultsYAML: defaultBaldaConfig, UseDotConfigAppDir: true}
	ctx := t.Context()
	p, err := state.NewSQLiteProvider(ctx, statetest.SeedSQLite(t, filepath.Join(root, "state.db")))
	require.NoError(t, err)
	t.Cleanup(func() { _ = p.Close() })
	store := p.Integrations()
	var doc baldaConfigDocument
	_, previous, err := loadBaldaInfrastructure(appconfig.RuntimeLoadOptions{WorkingDir: root}, opts, &doc)
	require.NoError(t, err)
	require.True(t, previous.configured())
	require.Empty(t, doc.Balda.Telegram.Token)
	require.Equal(t, "/base", *doc.Balda.HTTP.BasePath)
	imported, err := store.Imported(ctx)
	require.NoError(t, err)
	require.False(t, imported)
	require.NoError(t, previous.importOnce(ctx, doc.Balda, store))
	list, err := store.List(ctx)
	require.NoError(t, err)
	require.Len(t, list, 4)
	enabled := map[string]bool{"telegram": true, "slackagent": false, "mattermost": true, "zulip": false}
	for _, r := range list {
		require.Contains(t, enabled, r.ChannelType)
		require.Equal(t, enabled[r.ChannelType], r.Enabled)
		require.Empty(t, r.AccountKey)
		require.NotContains(t, r.SettingsJSON, "offline-")
		require.NotContains(t, r.SettingsJSON, "environment-token")
		if r.ChannelType == "telegram" {
			require.Contains(t, r.SettingsJSON, `"mode":"webhook"`)
			require.Contains(t, r.SettingsJSON, "https://example.test/base/gateway/telegram/webhook")
		}
	}
	frames, err := store.Credentials(ctx)
	require.NoError(t, err)
	key, err := secrets.NewRoot(doc.Balda.Security.Key)
	require.NoError(t, err)
	protector, err := key.Protector(secrets.ScopeIntegrationCredential)
	require.NoError(t, err)
	creds := integrations.NewCredentials(protector)
	dest, err := store.Destinations(ctx, "telegram")
	require.NoError(t, err)
	override := false
	for _, frame := range frames {
		if string(frame.ID) == dest.OriginID && frame.Purpose == "token" {
			token, err := creds.Open(frame)
			require.NoError(t, err)
			override = string(token) == "environment-token"
			clear(token)
		}
	}
	require.True(t, override)
	t.Setenv("BALDA_SLACK_AGENT_ENABLED", "broken-sensitive-value")
	_, previous, err = loadBaldaInfrastructure(appconfig.RuntimeLoadOptions{WorkingDir: root}, opts, &doc)
	require.NoError(t, err)
	err = previous.decode(&baldaConfigDocument{})
	require.Error(t, err)
	require.NotContains(t, err.Error(), "broken-sensitive-value")
	require.NoError(t, previous.importOnce(ctx, doc.Balda, store))
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, config, string(raw))
	require.NoError(t, p.Close())
	require.ErrorIs(t, previous.importOnce(ctx, doc.Balda, store), integrationcmd.ErrUnavailable)
}

func TestPreviousEmptyInstallation(t *testing.T) {
	// Other CLI commands load .env into the process. Keep a conflicting
	// ambient token to prove this fixture reads only its own environment.
	t.Setenv("BALDA_TELEGRAM_TOKEN", "unrelated-test-token")
	dir := t.TempDir()
	require.NoError(t, writeFile(filepath.Join(dir, ".config", "balda", "config.yaml"), acpTestRuntime))
	opts := appconfig.AppLoadOptions{AppName: "balda", EnvPrefix: "EMPTY_INSTALL_TEST", DefaultsYAML: defaultBaldaConfig, UseDotConfigAppDir: true}
	var doc baldaConfigDocument
	_, previous, err := loadBaldaInfrastructure(appconfig.RuntimeLoadOptions{WorkingDir: dir}, opts, &doc)
	require.NoError(t, err)
	require.False(t, previous.configured())
	p, err := state.NewSQLiteProvider(t.Context(), statetest.SeedSQLite(t, filepath.Join(dir, "state.db")))
	require.NoError(t, err)
	defer func() { _ = p.Close() }()
	require.NoError(t, previous.importOnce(t.Context(), doc.Balda, p.Integrations()))
	ok, err := p.Integrations().Imported(t.Context())
	require.NoError(t, err)
	require.True(t, ok)
	list, err := p.Integrations().List(t.Context())
	require.NoError(t, err)
	require.Empty(t, list)
}
