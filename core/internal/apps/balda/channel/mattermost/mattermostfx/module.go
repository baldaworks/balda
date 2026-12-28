// Package mattermostfx is the dependency-injection boundary for the Mattermost
// transport. It is the only package outside channel/mattermost that knows the
// transport exists; shared packages stay transport-neutral (see
// docs/architecture/transport-presentation-boundary.md).
package mattermostfx

import (
	"github.com/baldaworks/balda/core/internal/apps/balda/appports"
	"github.com/baldaworks/balda/core/internal/apps/balda/channel/mattermost"
	"github.com/baldaworks/balda/core/internal/apps/balda/commandcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliveryfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/sessionmemoryapp"
	"go.uber.org/fx"
)

// Module registers every Mattermost transport capability.
var Module = fx.Module(
	"balda_channel_mattermost_fx",
	fx.Invoke(registerBindingIdentity),
	fx.Provide(
		fx.Annotate(
			func() sessionmemoryapp.ScopeClassifierContribution {
				return sessionmemoryapp.ScopeClassifierContribution{ChannelType: mattermost.ChannelType, Classifier: mattermost.ClassifyLocatorScope}
			},
			fx.ResultTags(`group:"balda_session_memory_scope_classifier"`),
		),
		// Transport command advertisement. The list mirrors the shared command
		// contract so every documented Balda command is reachable from MM.
		fx.Annotate(
			func() commandcmd.Advertisement {
				return commandcmd.Advertisement{
					Transport: mattermost.ChannelType,
					Enabled:   true,
					Names:     mattermost.SupportedCommands(),
				}
			},
			fx.ResultTags(`group:"balda_command_advertisements"`),
		),

		// REST client, configured from balda.mattermost.* .
		fx.Annotate(
			NewClient,
			fx.ParamTags(
				`name:"balda_mattermost_server_url"`,
				`name:"balda_mattermost_token"`,
				`name:"balda_mattermost_bot_user_id"`,
				`name:"balda_mattermost_enabled"`,
				``,
			),
		),

		// Delivery adapter.
		// Mattermost bots cannot emit typing events, so the adapter keeps the
		// shared progress surface as a no-op for interface parity.
		mattermost.NewAdapter,
		fx.Annotate(
			func(adapter *mattermost.Adapter) deliveryfx.ChannelAdapterBinding {
				return deliveryfx.ChannelAdapterBinding{
					ChannelType: mattermost.ChannelType,
					Adapter:     adapter,
				}
			},
			fx.ResultTags(`group:"balda_delivery_channel_adapter"`),
		),

		// Prompt formatting contribution: teach the model Mattermost Markdown.
		fx.Annotate(
			NewPromptRegistryContribution,
			fx.ResultTags(`group:"balda_delivery_prompt_contribution"`),
		),

		// Structured renderers for system-authored service messages.
		fx.Annotate(
			NewQuestionStructuredRegistrar,
			fx.ResultTags(`group:"balda_delivery_structured_registrar"`),
		),
		fx.Annotate(
			NewPermissionStructuredRegistrar,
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

		// Slash-command receiver. Mattermost delivers slash commands as HTTP
		// requests rather than posts, so the websocket ingress cannot see them;
		// this receiver maps them onto the same InboundCommand contract.
		NewCommandServer,
		fx.Annotate(NewGatewayCallbackProvider, fx.ResultTags(`group:"balda_http_gateway_callback_providers"`)),

		// Inbound websocket ingress requires the canonical processor whenever
		// Mattermost is enabled; startup fails closed when it is absent.
		NewIngress,
		fx.Annotate(
			func(ingress *mattermost.Ingress) appports.TransportLifecycleStage {
				return appports.TransportLifecycleStage{
					Name:  "mattermost ingress",
					Start: ingress.Start,
					Stop:  ingress.Stop,
				}
			},
			fx.ResultTags(`group:"balda_transport_lifecycle_stage"`),
		),
	),
)
