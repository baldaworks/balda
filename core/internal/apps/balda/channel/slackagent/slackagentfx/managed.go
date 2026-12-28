package slackagentfx

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/baldaworks/balda/core/internal/apps/balda/attachment"
	"github.com/baldaworks/balda/core/internal/apps/balda/auth"
	"github.com/baldaworks/balda/core/internal/apps/balda/channel/slackagent"
	"github.com/baldaworks/balda/core/internal/apps/balda/chatapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/commandcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/controlapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliverycmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/httpfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/integrationcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/integrationruntime"
	"github.com/rs/zerolog"
)

// Settings contains only non-secret options for one Slack app.
type Settings struct {
	IncludePrivateChannels bool `json:"include_private_channels"`
	EnableStreaming        bool `json:"enable_streaming"`
	SuggestedPrompts       bool `json:"suggested_prompts"`
}

type Connection struct {
	OnStartup     func(context.Context)
	Access        func(context.Context, deliverycmd.Locator, string) (auth.IntegrationAccess, error)
	Client        *slackagent.Client
	SigningSecret string `json:"-"`
	Logger        zerolog.Logger
	Chat          chatapp.Handler
	Control       *controlapp.Service
	Commands      commandcmd.Ingress
	Registry      *commandcmd.Registry
	Blobs         slackagent.BlobStore
	Limits        attachment.Limits
	Invitations   *auth.BindingInvitations
	Channels      *auth.BindingChannels
	Resolve       func(context.Context, deliverycmd.Locator) (deliverycmd.Locator, error)
	Confirm       func(context.Context, slackagent.BindingIdentity) error
}

// ManagedFactory builds both signed endpoints from the same verified account.
func ManagedFactory(resolve func(context.Context, integrationcmd.Record) (Connection, error)) integrationruntime.Factory {
	return integrationruntime.Factory{ChannelType: slackagent.ChannelType, Gateway: "slack",
		PreviousEndpoints: map[string]string{"events": "events", "commands": "commands"},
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
	var settings Settings
	if r.ID == "" || r.ChannelType != slackagent.ChannelType || c.Client == nil || strings.TrimSpace(c.SigningSecret) == "" || c.Access == nil || c.Resolve == nil || c.Chat == nil || c.Commands == nil || json.Unmarshal([]byte(r.SettingsJSON), &settings) != nil {
		return live, integrationcmd.ErrRegistration
	}
	identity, err := c.Client.BindingIdentity(ctx)
	if err != nil {
		return live, integrationcmd.ErrIdentity
	}
	info := bindingChannel(string(r.ID), identity)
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

	adapter := slackagent.NewAdapter(c.Client, c.Client, c.Limits, c.Logger, slackagent.AdapterConfig{
		IntegrationID: string(r.ID), TeamID: identity.TeamID,
		EnableStreaming: settings.EnableStreaming, SuggestedPrompts: settings.SuggestedPrompts,
	})
	processor := slackagent.NewInboundProcessor(c.Chat, adapter, c.Client,
		slackagent.NewCurrentFileIngestor(c.Client, c.Blobs, c.Limits, c.Logger),
		slackagent.NewHistoricalContextHydrator(c.Client, c.Blobs, c.Limits, c.Logger))
	cfg := slackagent.Config{Enabled: true, SigningSecret: c.SigningSecret, Scope: &slackagent.ConnectionScope{
		Authorize: func(ctx context.Context, loc deliverycmd.Locator, principal string) (commandcmd.Access, error) {
			grant, err := c.Access(ctx, loc, principal)
			return commandcmd.Access{SessionCommands: grant.Owner || grant.Collaborator, Owner: grant.Owner, Collaborator: grant.Collaborator}, err
		},
		IntegrationID: string(r.ID), TeamID: identity.TeamID, IncludePrivateChannels: settings.IncludePrivateChannels,
		Client: c.Client, Resolve: c.Resolve,
	}}
	server := slackagent.NewServer(processor, newTurnCanceller(c.Control, adapter), c.Commands, c.Registry, cfg, c.Logger)
	callbacks, err := server.HTTPCallbacks()
	if err != nil {
		return live, integrationcmd.ErrRegistration
	}
	if c.Channels != nil {
		if err := c.Channels.Register(info); err != nil {
			return live, err
		}
		live.Close = func() { c.Channels.Unregister(info.Integration) }
		if c.Invitations != nil {
			server.SetBindingAdmitter(&bindingAdmitter{invitations: c.Invitations, channels: c.Channels}, c.Client)
		}
	}
	live.Adapter = adapter
	live.OnStartup = c.OnStartup
	live.CloseSession = adapter.CloseSession
	live.Callbacks = map[string]http.Handler{
		"events":   httpfx.WithCallbackDeadlines(callbacks.Events, slackagent.HTTPCallbackReadTimeout, slackagent.HTTPCallbackWriteTimeout),
		"commands": httpfx.WithCallbackDeadlines(callbacks.Commands, slackagent.HTTPCallbackReadTimeout, slackagent.HTTPCallbackWriteTimeout),
	}
	return live, nil
}

// VerifyAccount probes the account without creating a receiver or changing provider settings.
func VerifyAccount(ctx context.Context, o integrationcmd.Options, keys map[string]string) (string, error) {
	bot, err := slackagent.NewClient(keys["bot_token"]).BindingIdentity(ctx)
	if err != nil {
		return "", integrationcmd.ErrIdentity
	}
	return bot.TeamID + ":" + bot.UserID, nil
}
