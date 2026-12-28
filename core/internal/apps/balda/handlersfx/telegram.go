// Package handlersfx owns composition adapters between ingress handlers and concrete runtimes.
package handlersfx

import (
	"context"
	"github.com/baldaworks/balda/core/internal/apps/balda/commandcmd"

	baldatelegram "github.com/baldaworks/balda/core/internal/apps/balda/channel/telegram"
	"github.com/baldaworks/balda/core/internal/apps/balda/tgbotkit"
	"github.com/tgbotkit/runtime/events"
	runtimehandlers "github.com/tgbotkit/runtime/handlers"
	"github.com/tgbotkit/runtime/messagetype"
)

type telegramRegistryAdapter struct {
	registry tgbotkit.Registry
}

func (a telegramRegistryAdapter) OnCommand(handler func(context.Context, *events.CommandEvent) error) {
	a.registry.OnCommand(runtimehandlers.CommandHandler(handler))
}

func (a telegramRegistryAdapter) OnMessage(handler func(context.Context, *events.MessageEvent) error) {
	a.registry.OnMessage(runtimehandlers.MessageHandler(handler))
}

func (a telegramRegistryAdapter) OnMessageType(messageType messagetype.MessageType, handler func(context.Context, *events.MessageEvent) error) {
	a.registry.OnMessageType(messageType, runtimehandlers.MessageHandler(handler))
}

func (a telegramRegistryAdapter) OnCallbackDataPrefix(prefix string, handler func(context.Context, *events.CallbackQueryEvent) error) {
	a.registry.OnCallbackDataPrefix(prefix, runtimehandlers.CallbackQueryHandler(handler))
}

type telegramServerHandlerAdapter struct {
	server *baldatelegram.Server
}

func (a telegramServerHandlerAdapter) Register(registry tgbotkit.Registry) {
	a.server.Register(telegramRegistryAdapter{registry: registry})
}

func newTelegramServerHandlerAdapter(server *baldatelegram.Server) tgbotkit.Handler {
	return telegramServerHandlerAdapter{server: server}
}

// TelegramRegistration creates fresh ingress handlers for a single activation.
// Never mutate the shared Fx input while another bot is starting.
type TelegramRegistration func(tgbotkit.Registry, *baldatelegram.Adapter, baldatelegram.BotIdentity, baldatelegram.ServerParams) error

func newTelegramRegistration(base telegramInboundHandlerParams, commands commandcmd.Ingress) TelegramRegistration {
	return func(reg tgbotkit.Registry, ch *baldatelegram.Adapter, bot baldatelegram.BotIdentity, server baldatelegram.ServerParams) error {
		p := base
		p.Channel = ch
		h := newTelegramInboundHandler(p)
		h.botUserID, h.botUsername = bot.ID, bot.Username
		start := newTelegramStartHandler(telegramStartHandlerParams{
			Bindings: p.Bindings, BindingChannels: p.BindingChannels, Inbound: h, Dispatcher: p.Dispatcher, OwnerStore: p.OwnerStore,
			TelegramProfiles: p.TelegramProfiles, CommandIngress: commands, Logger: p.Logger,
		})
		start.channel = ch
		start.Register(reg)
		newTelegramCommandHandler(telegramCommandHandlerParams{
			OwnerStore: p.OwnerStore, TelegramProfiles: p.TelegramProfiles, CollaboratorStore: p.CollaboratorStore,
			Channel: ch, CommandIngress: commands, Logger: p.Logger,
		}).Register(reg)
		server.Channel, server.InboundHandler, server.TelegramEnabled, server.Logger = ch, h, true, p.Logger
		newTelegramServerHandlerAdapter(baldatelegram.NewServer(server)).Register(reg)
		return nil
	}
}
