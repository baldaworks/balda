package zulipfx

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/auth"
	"github.com/baldaworks/balda/core/internal/apps/balda/channel/zulip"
	"github.com/baldaworks/balda/core/internal/apps/balda/commandcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/httpfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/integrationcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/integrationruntime"
	"github.com/rs/zerolog"
)

type Settings struct {
	ServerURL string `json:"server_url"`
	BotEmail  string `json:"bot_email"`
}

type Connection struct {
	OnStartup    func(context.Context)
	APIKey       string `json:"-"`
	WebhookToken string `json:"-"`
	Processor    zulip.InboundProcessor
	Commands     *commandcmd.Registry
	Channels     *auth.BindingChannels
	Logger       zerolog.Logger
	Confirm      func(context.Context, zulip.BindingIdentity) error
}

// ManagedFactory creates the checked webhook and reply client together.
func ManagedFactory(resolve func(context.Context, integrationcmd.Record) (Connection, error)) integrationruntime.Factory {
	return integrationruntime.Factory{ChannelType: zulip.ChannelType, Gateway: "zulip",
		PreviousEndpoints: map[string]string{"webhook": ""},
		Open: func(ctx context.Context, r integrationcmd.Record, _ <-chan struct{}) (integrationruntime.Client, error) {
			c, err := resolve(ctx, r)
			if err != nil {
				return integrationruntime.Client{}, err
			}
			return c.open(ctx, r)
		}}
}

func (c Connection) open(ctx context.Context, r integrationcmd.Record) (integrationruntime.Client, error) {
	var live integrationruntime.Client
	var cfg Settings
	if r.ID == "" || r.ChannelType != zulip.ChannelType || c.Processor == nil || strings.TrimSpace(c.WebhookToken) == "" ||
		json.Unmarshal([]byte(r.SettingsJSON), &cfg) != nil || zulip.ValidateConfig(cfg.ServerURL, cfg.BotEmail, c.APIKey) != nil {
		return live, integrationcmd.ErrRegistration
	}
	client := zulip.NewClient(cfg.ServerURL, cfg.BotEmail, c.APIKey)
	identity, err := client.BindingIdentity(ctx)
	if err != nil {
		return live, integrationcmd.ErrIdentity
	}
	id := string(r.ID)
	info := bindingChannel(id, identity)
	if r.AccountKey == "" {
		if c.Confirm == nil {
			return live, integrationcmd.ErrIdentity
		}
		if err := c.Confirm(ctx, identity); err != nil {
			return live, err
		}
	} else if r.AccountKey != info.Integration.Key {
		return live, integrationcmd.ErrIdentity
	}
	server := zulip.NewManagedServer(zulip.ServerParams{
		Processor: c.Processor, ZulipWebhookToken: c.WebhookToken, ZulipEnabled: true, Logger: c.Logger, Commands: c.Commands,
	}, id, identity.Email)
	handler, _, err := server.HTTPCallback()
	if err != nil {
		return live, integrationcmd.ErrRegistration
	}
	if c.Channels != nil {
		if err := c.Channels.Register(info); err != nil {
			return live, err
		}
		live.Close = func() { c.Channels.Unregister(info.Integration) }
	}
	adapter := zulip.NewManagedAdapter(id, client, c.Logger)
	adapter.SetTypingThrottleInterval(4 * time.Second)
	live.Adapter = adapter
	live.OnStartup = c.OnStartup
	live.Callbacks = map[string]http.Handler{"": httpfx.WithCallbackDeadlines(handler, zulip.HTTPCallbackReadTimeout, zulip.HTTPCallbackWriteTimeout)}
	return live, nil
}

// VerifyAccount probes the account without creating a receiver or changing provider settings.
func VerifyAccount(ctx context.Context, o integrationcmd.Options, keys map[string]string) (string, error) {
	if zulip.ValidateConfig(o.ServerURL, o.BotEmail, keys["api_key"]) != nil {
		return "", integrationcmd.FieldError{Field: "server_url", Code: "invalid"}
	}
	bot, err := zulip.NewClient(o.ServerURL, o.BotEmail, keys["api_key"]).BindingIdentity(ctx)
	if err != nil {
		return "", integrationcmd.ErrIdentity
	}
	return bindingChannel("", bot).Integration.Key, nil
}
