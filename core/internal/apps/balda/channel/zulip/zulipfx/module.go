package zulipfx

import (
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/channel/zulip"
	"github.com/baldaworks/balda/core/internal/apps/balda/commandcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliveryfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/sessionmemoryapp"
	"github.com/rs/zerolog"
	"go.uber.org/fx"
)

var Module = fx.Module(
	"balda_channel_zulip_fx",
	fx.Invoke(registerBindingIdentity),
	fx.Provide(
		fx.Annotate(
			func() sessionmemoryapp.ScopeClassifierContribution {
				return sessionmemoryapp.ScopeClassifierContribution{ChannelType: zulip.ChannelType, Classifier: zulip.ClassifyLocatorScope}
			},
			fx.ResultTags(`group:"balda_session_memory_scope_classifier"`),
		),
		fx.Annotate(
			func() commandcmd.Advertisement {
				return commandcmd.Advertisement{Transport: zulip.ChannelType, Enabled: true, Names: zulip.SupportedCommands()}
			},
			fx.ResultTags(`group:"balda_command_advertisements"`),
		),
		zulip.NewServer,
		fx.Annotate(NewGatewayCallbackProvider, fx.ResultTags(`group:"balda_http_gateway_callback_providers"`)),
		func(client *zulip.Client, logger zerolog.Logger) *zulip.Adapter {
			adapter := zulip.NewAdapter(client, logger)
			adapter.SetTypingThrottleInterval(4 * time.Second)
			return adapter
		},
		fx.Annotate(
			func(adapter *zulip.Adapter) deliveryfx.ChannelAdapterBinding {
				return deliveryfx.ChannelAdapterBinding{
					ChannelType: zulip.ChannelType,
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
	),
)
