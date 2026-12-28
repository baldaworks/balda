package balda

import (
	"context"
	"encoding/json"
	"github.com/baldaworks/balda/core/internal/apps/balda/attachment"
	"github.com/baldaworks/balda/core/internal/apps/balda/attachmentstore"
	"github.com/baldaworks/balda/core/internal/apps/balda/auth"
	"github.com/baldaworks/balda/core/internal/apps/balda/channel/mattermost"
	"github.com/baldaworks/balda/core/internal/apps/balda/channel/mattermost/mattermostfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/channel/slackagent"
	"github.com/baldaworks/balda/core/internal/apps/balda/channel/slackagent/slackagentfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/channel/telegram"
	"github.com/baldaworks/balda/core/internal/apps/balda/channel/telegram/telegramfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/channel/zulip"
	"github.com/baldaworks/balda/core/internal/apps/balda/channel/zulip/zulipfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/chatapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/commandcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/controlapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/handlersfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/integrationcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/integrationruntime"
	"github.com/baldaworks/balda/core/internal/apps/balda/integrations"
	"github.com/baldaworks/balda/core/internal/apps/balda/session"
	"github.com/baldaworks/balda/core/internal/apps/balda/startupnotifyapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/startupnotifyfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/state"
	"github.com/baldaworks/balda/core/internal/apps/balda/tgbotkit"
	"github.com/rs/zerolog"
	"go.uber.org/fx"
	"strconv"
	"time"
)

type transportFactories []integrationruntime.Factory

type transportParams struct {
	fx.In
	Config      BaldaConfig
	Notifier    *startupnotifyapp.Service
	HTTP        ResolvedHTTPConfig
	Logger      zerolog.Logger
	Provider    state.Provider
	Credentials *integrations.Credentials
	Channels    *auth.BindingChannels
	Owners      *auth.OwnerStore
	Invitations *auth.BindingInvitations
	Sessions    *session.Manager
	Chat        chatapp.Handler
	Control     *controlapp.Service
	Commands    commandcmd.Ingress
	Registry    *commandcmd.Registry
	Blobs       attachmentstore.Store
	Limits      attachment.Limits
	Register    handlersfx.TelegramRegistration
	Mattermost  mattermost.InboundProcessor
	Zulip       zulip.InboundProcessor
}

func newTransportFactories(p transportParams) transportFactories {
	return transportFactories{
		telegramfx.ManagedFactory(p.telegram),
		slackagentfx.ManagedFactory(p.slack),
		mattermostfx.ManagedFactory(p.mattermost),
		zulipfx.ManagedFactory(p.zulip),
	}
}

func (p transportParams) secrets(ctx context.Context, r integrationcmd.Record) (map[string]string, error) {
	if p.Config.Quickstart == "simple" {
		if err := integrations.CheckOutboundRecord(r); err != nil {
			return nil, err
		}
	}
	frames, err := p.Provider.Integrations().CredentialsFor(ctx, r.Revision)
	if err != nil {
		return nil, err
	}
	if len(frames) == 0 || !r.Enabled || r.Deleted {
		return nil, integrationcmd.ErrUnavailable
	}
	values := make(map[string]string, len(frames))
	for _, frame := range frames {
		raw, err := p.Credentials.Open(frame)
		if err != nil {
			return nil, err
		}
		values[frame.Purpose] = string(raw)
		clear(raw)
	}
	return values, nil
}

func (p transportParams) telegram(ctx context.Context, r integrationcmd.Record) (telegramfx.Connection, error) {
	var c telegramfx.Connection
	keys, err := p.secrets(ctx, r)
	if err != nil {
		return c, err
	}
	var settings struct {
		PreviousURL string `json:"previous_url"`
	}
	if json.Unmarshal([]byte(r.SettingsJSON), &settings) != nil {
		return c, telegram.ErrConfiguration
	}
	token := keys["token"]
	api, err := tgbotkit.NewClient(tgbotkit.Config{Token: token})
	if err != nil {
		return c, telegram.ErrConfiguration
	}
	callback := p.HTTP.PublicURL(p.HTTP.GatewayPath("telegram", string(r.ID)))
	if p.Config.Quickstart == "simple" {
		callback, settings.PreviousURL = "", ""
	}
	return telegramfx.Connection{
		OnStartup: p.notify(r.ID, startupnotifyfx.Telegram()),
		API:       api, Token: token, Secret: keys["auth_token"], Logger: p.Logger, Channels: p.Channels, Commands: p.Registry,
		Offsets:     p.Provider.IntegrationPollingOffsetStore(string(r.ID)),
		CallbackURL: callback, PreviousURL: settings.PreviousURL,
		Confirm: func(ctx context.Context, bot telegram.BotIdentity) error {
			return p.Provider.Integrations().ConfirmOrigin(ctx, r.Revision, strconv.FormatInt(bot.ID, 10), "global")
		},
		Register: func(reg tgbotkit.Registry, a *telegram.Adapter, bot telegram.BotIdentity) error {
			return p.Register(reg, a, bot, telegram.ServerParams{
				TGClient: api, AttachmentStore: telegram.NewAttachmentStore(p.Blobs, api, token, p.Limits),
			})
		},
	}, nil
}

func (p transportParams) slack(ctx context.Context, r integrationcmd.Record) (slackagentfx.Connection, error) {
	keys, err := p.secrets(ctx, r)
	if err != nil {
		return slackagentfx.Connection{}, err
	}
	client := slackagent.NewClient(keys["bot_token"])
	return slackagentfx.Connection{
		OnStartup: p.notify(r.ID, startupnotifyfx.Slack(client)),
		Client:    client, SigningSecret: keys["signing_secret"], Logger: p.Logger,
		Chat: p.Chat, Control: p.Control, Commands: p.Commands, Registry: p.Registry, Blobs: p.Blobs, Limits: p.Limits,
		Invitations: p.Invitations, Channels: p.Channels, Resolve: p.Sessions.ResolveLocator, Access: p.Owners.AccessForIntegration,
		Confirm: func(ctx context.Context, bot slackagent.BindingIdentity) error {
			return p.Provider.Integrations().ConfirmOrigin(ctx, r.Revision, bot.TeamID+":"+bot.UserID, bot.TeamID)
		},
	}, nil
}

func (p transportParams) mattermost(ctx context.Context, r integrationcmd.Record) (mattermostfx.Connection, error) {
	keys, err := p.secrets(ctx, r)
	if err != nil {
		return mattermostfx.Connection{}, err
	}
	var settings mattermostfx.Settings
	if json.Unmarshal([]byte(r.SettingsJSON), &settings) != nil {
		return mattermostfx.Connection{}, integrationcmd.ErrRegistration
	}
	return mattermostfx.Connection{
		OnStartup: func(ctx context.Context, c *mattermost.Client) { p.notify(r.ID, startupnotifyfx.Mattermost(c))(ctx) },
		Token:     keys["token"], CommandsToken: keys["commands_token"], Processor: p.Mattermost, Commands: p.Registry, Channels: p.Channels, Logger: p.Logger,
		Confirm: func(ctx context.Context, user mattermost.User) error {
			server := previousServer(settings.ServerURL)
			return p.Provider.Integrations().ConfirmOrigin(ctx, r.Revision, server+"#"+user.ID, server)
		},
	}, nil
}

func (p transportParams) zulip(ctx context.Context, r integrationcmd.Record) (zulipfx.Connection, error) {
	keys, err := p.secrets(ctx, r)
	if err != nil {
		return zulipfx.Connection{}, err
	}
	return zulipfx.Connection{
		OnStartup: p.notify(r.ID, startupnotifyfx.Zulip()),
		APIKey:    keys["api_key"], WebhookToken: keys["webhook_token"], Processor: p.Zulip, Commands: p.Registry, Channels: p.Channels, Logger: p.Logger,
		Confirm: func(ctx context.Context, bot zulip.BindingIdentity) error {
			server := previousServer(bot.RealmURL)
			return p.Provider.Integrations().ConfirmOrigin(ctx, r.Revision, server+"#"+strconv.Itoa(bot.UserID), server)
		},
	}, nil
}

func (p transportParams) notify(id integrationcmd.ID, route startupnotifyapp.ResolverBinding) func(context.Context) {
	return func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		if err := p.Notifier.NotifyIntegration(ctx, string(id), route); err != nil {
			p.Logger.Warn().Str("integration_id", string(id)).Msg("could not resolve startup notification recipient")
		}
	}
}
