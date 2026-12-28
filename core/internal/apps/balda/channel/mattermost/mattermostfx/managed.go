package mattermostfx

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/baldaworks/balda/core/internal/apps/balda/auth"
	"github.com/baldaworks/balda/core/internal/apps/balda/channel/mattermost"
	"github.com/baldaworks/balda/core/internal/apps/balda/httpfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/integrationcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/integrationruntime"
	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
	"github.com/rs/zerolog"
)

type Settings struct {
	ServerURL       string `json:"server_url"`
	BotUserID       string `json:"bot_user_id"`
	BotUsername     string `json:"bot_username"`
	CommandsEnabled bool   `json:"commands_enabled"`
}

type Connection struct {
	OnStartup     func(context.Context, *mattermost.Client)
	Token         string `json:"-"`
	CommandsToken string `json:"-"`
	Processor     mattermost.InboundProcessor
	Commands      mattermost.IngressCommandSupport
	Channels      *auth.BindingChannels
	Logger        zerolog.Logger
	Confirm       func(context.Context, mattermost.User) error
}

// ManagedFactory opens a separate authenticated event stream for every ID.
func ManagedFactory(resolve func(context.Context, integrationcmd.Record) (Connection, error)) integrationruntime.Factory {
	return integrationruntime.Factory{ChannelType: mattermost.ChannelType, Gateway: "mattermost",
		PreviousEndpoints: map[string]string{"commands": "commands"},
		Open: func(ctx context.Context, r integrationcmd.Record, ready <-chan struct{}) (integrationruntime.Client, error) {
			c, err := resolve(ctx, r)
			if err != nil {
				return integrationruntime.Client{}, err
			}
			return c.open(ctx, r, ready)
		}}
}

func (c Connection) open(ctx context.Context, r integrationcmd.Record, ready <-chan struct{}) (integrationruntime.Client, error) {
	var live integrationruntime.Client
	var cfg Settings
	if r.ID == "" || r.ChannelType != mattermost.ChannelType || c.Processor == nil || json.Unmarshal([]byte(r.SettingsJSON), &cfg) != nil ||
		mattermost.ValidateConfig(cfg.ServerURL, c.Token) != nil || strings.TrimSpace(cfg.BotUserID) == "" || strings.TrimSpace(cfg.BotUsername) == "" ||
		cfg.CommandsEnabled && (strings.TrimSpace(c.CommandsToken) == "" || c.Commands == nil) {
		return live, integrationcmd.ErrRegistration
	}
	endpoint := strings.TrimRight(strings.TrimSpace(cfg.ServerURL), "/")
	client := mattermost.NewClient(endpoint, c.Token, cfg.BotUserID)
	user, err := client.GetMe(ctx)
	if err != nil || user.DeleteAt != 0 || user.ID != client.UserID() || !strings.EqualFold(user.Username, strings.TrimSpace(cfg.BotUsername)) {
		return live, integrationcmd.ErrIdentity
	}
	id := string(r.ID)
	binding := usercmd.BindingIntegration{IntegrationID: id, ChannelType: mattermost.ChannelType, Key: endpoint + "#" + user.ID}
	if r.AccountKey == "" {
		if c.Confirm == nil {
			return live, integrationcmd.ErrIdentity
		}
		if err := c.Confirm(ctx, user); err != nil {
			return live, err
		}
	} else if r.AccountKey != binding.Key {
		return live, integrationcmd.ErrIdentity
	}

	if cfg.CommandsEnabled {
		server := mattermost.NewCommandServer(mattermost.CommandServerParams{
			Processor: c.Processor, Commands: c.Commands, Client: client, Logger: c.Logger,
			Config: mattermost.CommandServerConfig{IntegrationID: id, Enabled: true, Token: c.CommandsToken, BotUserID: user.ID, BotUsername: user.Username},
		})
		handler, _, err := server.HTTPCallback(ctx)
		if err != nil {
			return live, integrationcmd.ErrRegistration
		}
		live.Callbacks = map[string]http.Handler{"commands": httpfx.WithCallbackDeadlines(handler, mattermost.HTTPCallbackReadTimeout, mattermost.HTTPCallbackWriteTimeout)}
	}
	ingress := mattermost.NewIngress(mattermost.IngressParams{
		IntegrationID: id, Enabled: true, Processor: c.Processor, Commands: c.Commands,
		Client: client, BotUserID: user.ID, BotUsername: user.Username, Logger: c.Logger,
	})
	lifetime, cancel := context.WithCancel(ctx)
	done, err := ingress.OpenReceiver(lifetime, ready)
	if err != nil {
		cancel()
		return integrationruntime.Client{}, integrationcmd.ErrRegistration
	}
	if c.Channels != nil {
		err := c.Channels.Register(usercmd.BindingChannel{Integration: binding, Name: user.Nickname, BotUsername: user.Username, Endpoint: endpoint, CommandsEnabled: cfg.CommandsEnabled})
		if err != nil {
			cancel()
			<-done
			return integrationruntime.Client{}, err
		}
	}
	live.Done = done
	live.Close = func() {
		cancel()
		<-done
		if c.Channels != nil {
			c.Channels.Unregister(binding)
		}
	}
	live.Adapter = mattermost.NewManagedAdapter(id, client, c.Logger)
	if c.OnStartup != nil {
		live.OnStartup = func(ctx context.Context) { c.OnStartup(ctx, client) }
	}
	return live, nil
}

// VerifyAccount probes the account without creating a receiver or changing provider settings.
func VerifyAccount(ctx context.Context, o integrationcmd.Options, keys map[string]string) (string, error) {
	if mattermost.ValidateConfig(o.ServerURL, keys["token"]) != nil {
		return "", integrationcmd.FieldError{Field: "server_url", Code: "invalid"}
	}
	bot, err := mattermost.NewClient(o.ServerURL, keys["token"], o.BotUserID).GetMe(ctx)
	if err != nil || bot.DeleteAt != 0 || bot.ID != o.BotUserID || !strings.EqualFold(bot.Username, o.BotUsername) {
		return "", integrationcmd.ErrIdentity
	}
	return o.ServerURL + "#" + bot.ID, nil
}
