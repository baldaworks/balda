package telegramfx

import (
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/appports"
	"github.com/baldaworks/balda/core/internal/apps/balda/attachment"
	"github.com/baldaworks/balda/core/internal/apps/balda/attachmentstore"
	"github.com/baldaworks/balda/core/internal/apps/balda/channel/telegram"
	"github.com/baldaworks/balda/core/internal/apps/balda/commandcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliveryfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/sessionmemoryapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/tgbotkit"
	"github.com/rs/zerolog"
	"github.com/tgbotkit/client"
	"go.uber.org/fx"
)

var Module = fx.Module(
	"balda_channel_telegram_fx",
	fx.Provide(
		fx.Annotate(
			func() sessionmemoryapp.ScopeClassifierContribution {
				return sessionmemoryapp.ScopeClassifierContribution{ChannelType: telegram.ChannelType, Classifier: telegram.ClassifyLocatorScope}
			},
			fx.ResultTags(`group:"balda_session_memory_scope_classifier"`),
		),
		fx.Annotate(
			func() commandcmd.Advertisement {
				return commandcmd.Advertisement{Transport: telegram.ChannelType, Enabled: true, Names: telegram.SupportedCommands()}
			},
			fx.ResultTags(`group:"balda_command_advertisements"`),
		),
		telegram.NewServer,
		fx.Annotate(NewGatewayCallbackProvider, fx.ResultTags(`group:"balda_http_gateway_callback_providers"`)),
		fx.Annotate(
			func(
				tgClient client.ClientWithResponsesInterface,
				logger zerolog.Logger,
				formattingMode string,
			) *telegram.Messenger {
				m := telegram.NewMessenger(tgClient, logger)
				m.SetAgentReplyFormattingMode(formattingMode)
				return m
			},
			fx.ParamTags(``, ``, `name:"balda_telegram_formatting_mode"`),
		),
		fx.Annotate(
			func(m *telegram.Messenger) telegram.TelegramMessenger { return m },
		),
		func(params telegram.AdapterParams) *telegram.Adapter {
			adapter := telegram.NewAdapter(params)
			adapter.SetTypingThrottleInterval(4 * time.Second)
			return adapter
		},
		fx.Annotate(
			func(adapter *telegram.Adapter) telegram.Channel { return adapter },
		),
		func(store attachmentstore.Store, cfg tgbotkit.Config, tgClient client.ClientWithResponsesInterface, limits attachment.Limits) telegram.AttachmentStore {
			return telegram.NewAttachmentStore(store, tgClient, cfg.Token, limits)
		},
		fx.Annotate(
			func(adapter *telegram.Adapter) deliveryfx.ChannelAdapterBinding {
				return deliveryfx.ChannelAdapterBinding{
					ChannelType: telegram.ChannelType,
					Adapter:     adapter,
				}
			},
			fx.ResultTags(`group:"balda_delivery_channel_adapter"`),
		),
		fx.Annotate(
			NewPromptRegistryContribution,
			fx.ResultTags(`group:"balda_delivery_prompt_contribution"`),
		),
		fx.Annotate(
			NewQuestionStructuredRegistrar,
			fx.ResultTags(`group:"balda_delivery_structured_registrar"`),
		),
		fx.Annotate(
			NewPermissionStructuredRegistrar,
			fx.ResultTags(`group:"balda_delivery_structured_registrar"`),
		),
		fx.Annotate(
			NewProgressStructuredRegistrar,
			fx.ResultTags(`group:"balda_delivery_structured_registrar"`),
		),
		fx.Annotate(
			NewLocatorStructuredRegistrar,
			fx.ResultTags(`group:"balda_delivery_structured_registrar"`),
		),
		fx.Annotate(
			NewModelStructuredRegistrar,
			fx.ResultTags(`group:"balda_delivery_structured_registrar"`),
		),
		fx.Annotate(
			NewStatusStructuredRegistrar,
			fx.ResultTags(`group:"balda_delivery_structured_registrar"`),
		),
		fx.Annotate(
			NewSessionStructuredRegistrar,
			fx.ResultTags(`group:"balda_delivery_structured_registrar"`),
		),
		fx.Annotate(
			NewSessionStructuredRequirements,
			fx.ResultTags(`group:"balda_delivery_structured_requirement,flatten"`),
		),
		fx.Annotate(
			NewGoalProgressStructuredRegistrar,
			fx.ResultTags(`group:"balda_delivery_structured_registrar"`),
		),
		fx.Annotate(
			NewTurnFailureStructuredRegistrar,
			fx.ResultTags(`group:"balda_delivery_structured_registrar"`),
		),
		fx.Annotate(
			NewGoalOutcomeStructuredRegistrar,
			fx.ResultTags(`group:"balda_delivery_structured_registrar"`),
		),
		fx.Annotate(
			func(server *telegram.Server, adapter *telegram.Adapter) appports.TransportLifecycleStage {
				return appports.TransportLifecycleStage{
					Name:  "telegram ingress",
					Start: server.Start,
					Stop:  adapter.StopMediaGroups,
				}
			},
			fx.ResultTags(`group:"balda_transport_lifecycle_stage"`),
		),
	),
)
