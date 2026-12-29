package telegramfx

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/auth"
	"github.com/baldaworks/balda/core/internal/apps/balda/channel/telegram"
	"github.com/baldaworks/balda/core/internal/apps/balda/commandcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/httpfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/integrationcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/integrationruntime"
	"github.com/baldaworks/balda/core/internal/apps/balda/tgbotkit"
	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
	"github.com/rs/zerolog"
	"github.com/tgbotkit/client"
)

// Connection is private to a single activation. Callback URLs are supplied
// by the host, never by a Telegram update or an administrative request.
type Connection struct {
	OnStartup   func(context.Context)
	Channels    *auth.BindingChannels
	API         client.ClientWithResponsesInterface
	Token       string `json:"-"`
	Secret      string `json:"-"`
	CallbackURL string
	PreviousURL string
	Offsets     tgbotkit.OffsetStore
	Commands    *commandcmd.Registry
	Logger      zerolog.Logger
	// Confirm binds an offline import to its verified identity before it
	// can register a receiver. It must reject a duplicate account.
	Confirm  func(ctx context.Context, identity telegram.BotIdentity) error
	Register func(registry tgbotkit.Registry, adapter *telegram.Adapter, identity telegram.BotIdentity) error
}

// ManagedFactory constructs an independent Telegram stack per saved UUID.
// The caller provides secrets and per-instance handlers at activation time.
func ManagedFactory(resolve func(context.Context, integrationcmd.Record) (Connection, error)) integrationruntime.Factory {
	return integrationruntime.Factory{ChannelType: telegram.ChannelType, Gateway: "telegram",
		PreviousEndpoints: map[string]string{"webhook": ""},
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
	settings, err := telegram.ParseSettings(r.SettingsJSON, c.CallbackURL)
	if err != nil || c.API == nil || c.Token == "" || c.Register == nil || r.ChannelType != telegram.ChannelType || r.ID == "" {
		return live, telegram.ErrConfiguration
	}
	cfg := tgbotkit.Config{Token: c.Token}
	if settings.Mode == telegram.ModeWebhook {
		if strings.TrimSpace(c.Secret) == "" {
			return live, telegram.ErrConfiguration
		}
		cfg.Webhook = tgbotkit.WebhookConfig{Enabled: true, URL: c.CallbackURL, AuthToken: c.Secret}
	} else if c.Offsets == nil {
		return live, telegram.ErrConfiguration
	}
	identity, err := telegram.VerifyBot(ctx, c.API)
	if err != nil || r.AccountKey != "" && r.AccountKey != strconv.FormatInt(identity.ID, 10) {
		return live, integrationcmd.ErrIdentity
	}
	if r.AccountKey == "" {
		if c.Confirm == nil {
			return live, integrationcmd.ErrIdentity
		}
		if err := c.Confirm(ctx, identity); err != nil {
			return live, err
		}
	}
	source, err := tgbotkit.NewUpdateSource(cfg, c.API, c.Offsets, c.Logger)
	if err != nil {
		return live, telegram.ErrConfiguration
	}
	bot, err := tgbotkit.NewVerifiedBot(cfg, c.API, source, c.Logger, identity.Username)
	if err != nil {
		return live, telegram.ErrConfiguration
	}
	messenger := telegram.NewMessenger(c.API, c.Logger)
	messenger.SetTelegramFormattingMode(settings.Formatting)
	adapter, err := telegram.NewManagedAdapter(string(r.ID), settings, telegram.AdapterParams{TGClient: c.API, Messenger: messenger, Logger: c.Logger, Commands: c.Commands})
	if err != nil {
		return live, err
	}
	adapter.SetTypingThrottleInterval(4 * time.Second)
	if err := c.Register(bot.Handlers(), adapter, identity); err != nil {
		return live, err
	}
	if err := telegram.PrepareReceiver(ctx, c.API, settings.Mode, c.CallbackURL, c.PreviousURL); err != nil {
		return live, integrationcmd.ErrRegistration
	}
	if cfg.Webhook.Enabled {
		webhook, ok := source.(tgbotkit.SharedWebhookSource)
		if !ok || webhook.UseSharedListener() != nil || webhook.Start(ctx) != nil {
			return live, integrationcmd.ErrRegistration
		}
		callback, _ := webhook.HTTPCallback()
		live.Callbacks = map[string]http.Handler{"": httpfx.WithCallbackDeadlines(callback, tgbotkit.HTTPCallbackReadTimeout, tgbotkit.HTTPCallbackWriteTimeout)}
	}
	binding := usercmd.BindingIntegration{IntegrationID: string(r.ID), ChannelType: telegram.ChannelType, Key: strconv.FormatInt(identity.ID, 10)}
	if c.Channels != nil {
		if err := c.Channels.Register(usercmd.BindingChannel{Integration: binding, Name: r.DisplayName, BotUsername: identity.Username}); err != nil {
			return integrationruntime.Client{}, err
		}
	}
	live.Adapter = adapter
	live.OnStartup = c.OnStartup
	live.CreateTopic, live.CloseTopic = adapter.CreateTopicLocator, adapter.Close
	run, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	live.Done = done
	go func() {
		defer close(done)
		select {
		case <-ready:
			if run.Err() == nil {
				if err := bot.Run(run); err != nil && run.Err() == nil {
					c.Logger.Error().Msg("Telegram update receiver stopped")
				}
			}
		case <-run.Done():
		}
	}()
	live.Close = func() {
		if c.Channels != nil {
			c.Channels.Unregister(binding)
		}
		cancel()
		<-done
		stop, finish := context.WithTimeout(context.Background(), 5*time.Second)
		defer finish()
		_ = adapter.StopMediaGroups(stop)
	}
	return live, nil
}

// VerifyAccount probes the account without creating a receiver or changing provider settings.
func VerifyAccount(ctx context.Context, o integrationcmd.Options, keys map[string]string) (string, error) {
	if _, err := telegram.ValidateFormattingMode(o.Formatting); err != nil {
		return "", integrationcmd.FieldError{Field: "formatting", Code: "invalid"}
	}
	api, err := tgbotkit.NewClient(tgbotkit.Config{Token: keys["token"]})
	if err != nil {
		return "", integrationcmd.ErrIdentity
	}
	bot, err := telegram.VerifyBot(ctx, api)
	if err != nil {
		return "", integrationcmd.ErrIdentity
	}
	return strconv.FormatInt(bot.ID, 10), nil
}
