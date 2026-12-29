package balda

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/baldaworks/balda/core/internal/apps/balda/channel/mattermost"
	"github.com/baldaworks/balda/core/internal/apps/balda/channel/mattermost/mattermostfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/channel/slackagent"
	"github.com/baldaworks/balda/core/internal/apps/balda/channel/slackagent/slackagentfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/channel/telegram"
	"github.com/baldaworks/balda/core/internal/apps/balda/channel/zulip"
	"github.com/baldaworks/balda/core/internal/apps/balda/channel/zulip/zulipfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/integrations"
	"github.com/baldaworks/balda/core/internal/apps/balda/secrets"
)

// PreviousConnections converts the old typed configuration without creating
// clients. Telegram's old registration URL is retained for the mode switch.
func (c BaldaConfig) PreviousConnections() ([]integrations.PreviousConnection, error) {
	var list []integrations.PreviousConnection
	add := func(channel, name string, enabled bool, scope string, settings any, secret map[string]string) error {
		raw, err := json.Marshal(settings)
		if err != nil {
			return integrations.ErrImportConfiguration
		}
		for purpose, value := range secret {
			if strings.TrimSpace(value) == "" {
				return fmt.Errorf("%w: missing %s %s", integrations.ErrImportConfiguration, channel, purpose)
			}
			secret[purpose] = strings.TrimSpace(value)
		}
		list = append(list, integrations.PreviousConnection{ChannelType: channel, DisplayName: name, Enabled: enabled, SubjectScope: scope, SettingsJSON: string(raw), Secrets: secret})
		return nil
	}
	tg := c.Telegram
	if tg.Token != "" || tg.Webhook.Enabled || tg.Webhook.AuthToken != "" || tg.Webhook.URL != "" {
		settings := struct {
			telegram.Settings
			PreviousURL string `json:"previous_url,omitempty"`
		}{Settings: telegram.Settings{Mode: telegram.ModePolling, ChatFilters: telegram.ChatFilters{Direct: true, Groups: true}, Formatting: tg.FormattingMode, PlanUpdates: tg.PlanUpdates}}
		secret := map[string]string{"token": tg.Token}
		if tg.Webhook.AuthToken != "" || tg.Webhook.Enabled {
			secret["auth_token"] = tg.Webhook.AuthToken
		}
		if _, err := telegram.ValidateFormattingMode(tg.FormattingMode); err != nil {
			return nil, fmt.Errorf("%w: Telegram formatting", integrations.ErrImportConfiguration)
		}
		if tg.Webhook.Enabled || tg.Webhook.URL != "" {
			shared, err := c.ResolveHTTP()
			if err != nil {
				return nil, err
			}
			path := shared.GatewayPath("telegram", "webhook")
			previous := strings.TrimSpace(tg.Webhook.URL)
			if previous == "" {
				previous = shared.PublicURL(path)
			}
			u, err := url.Parse(previous)
			if err != nil || u.Scheme != httpsScheme || u.Hostname() == "" || u.Path != path || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
				return nil, fmt.Errorf("%w: Telegram webhook URL", integrations.ErrImportConfiguration)
			}
			settings.PreviousURL = previous
		}
		if tg.Webhook.Enabled {
			settings.Mode = telegram.ModeWebhook
		}
		if err := add(telegram.ChannelType, "Telegram", true, "global", settings, secret); err != nil {
			return nil, err
		}
	}

	sl := c.Slack
	if sl.Enabled || sl.Agent.Enabled || sl.BotToken != "" || sl.SigningSecret != "" {
		settings := slackagentfx.Settings{IncludePrivateChannels: sl.IncludePrivateChannels, EnableStreaming: sl.Agent.EnableStreaming, SuggestedPrompts: sl.Agent.SuggestedPrompts}
		if err := add(slackagent.ChannelType, "Slack Agent", sl.Agent.Enabled, "", settings, map[string]string{"bot_token": sl.BotToken, "signing_secret": sl.SigningSecret}); err != nil {
			return nil, err
		}
	}

	mm := c.Mattermost
	if mm.Enabled || mm.CommandsEnabled || mm.ServerURL != "" || mm.Token != "" || mm.BotUserID != "" || mm.BotUsername != "" || mm.CommandsToken != "" {
		if mattermost.ValidateConfig(mm.ServerURL, mm.Token) != nil || strings.TrimSpace(mm.BotUserID) == "" || strings.TrimSpace(mm.BotUsername) == "" {
			return nil, fmt.Errorf("%w: Mattermost URL, token or bot identity", integrations.ErrImportConfiguration)
		}
		server := previousServer(mm.ServerURL)
		settings := mattermostfx.Settings{ServerURL: server, BotUserID: mm.BotUserID, BotUsername: mm.BotUsername, CommandsEnabled: mm.CommandsEnabled}
		secret := map[string]string{"token": mm.Token}
		if mm.CommandsEnabled || mm.CommandsToken != "" {
			secret["commands_token"] = mm.CommandsToken
		}
		if err := add(mattermost.ChannelType, "Mattermost", mm.Enabled, server, settings, secret); err != nil {
			return nil, err
		}
	}

	z := c.Zulip
	if z.Webhook.Enabled || z.ServerURL != "" || z.BotEmail != "" || z.APIKey != "" || z.WebhookToken != "" {
		if zulip.ValidateConfig(z.ServerURL, z.BotEmail, z.APIKey) != nil {
			return nil, fmt.Errorf("%w: Zulip URL, email or API key", integrations.ErrImportConfiguration)
		}
		server := previousServer(z.ServerURL)
		settings := zulipfx.Settings{ServerURL: server, BotEmail: z.BotEmail}
		if err := add(zulip.ChannelType, "Zulip", z.Webhook.Enabled, server, settings, map[string]string{"api_key": z.APIKey, "webhook_token": z.WebhookToken}); err != nil {
			return nil, err
		}
	}
	return list, nil
}

// Called only for a validated server URL. Same normalization as verified bot grants.
func previousServer(raw string) string {
	u, _ := url.Parse(strings.TrimSpace(raw))
	u.Host = strings.ToLower(u.Host)
	return strings.TrimRight(u.String(), "/")
}

// ImportPreviousConnections supplies the existing credential protector and
// HTTP prefix. The loader is never called after the SQL marker is visible.
func (c BaldaConfig) ImportPreviousConnections(ctx context.Context, store integrations.ImportStore, load func() (BaldaConfig, error)) (bool, error) {
	root, err := secrets.NewRoot(c.Security.Key)
	if err != nil {
		return false, err
	}
	credentials, err := newIntegrationCredentials(root)
	if err != nil {
		return false, err
	}
	return integrations.ImportPrevious(ctx, store, credentials, func() ([]integrations.PreviousConnection, error) {
		old, err := load()
		if err != nil {
			return nil, err
		}
		old.HTTP, old.Backoffice = c.HTTP, c.Backoffice
		return old.PreviousConnections()
	})
}
