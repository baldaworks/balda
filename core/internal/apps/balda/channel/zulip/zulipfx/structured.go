package zulipfx

import (
	"context"

	"github.com/baldaworks/balda/core/internal/apps/balda/channel/zulip/presentation"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliveryfmt"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliveryfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/goalkeepercmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/locatorfmt"
	"github.com/baldaworks/balda/core/internal/apps/balda/modelfmt"
	"github.com/baldaworks/balda/core/internal/apps/balda/sessionfmt"
	"github.com/baldaworks/balda/core/internal/apps/balda/statusfmt"
)

type zulipLocatorRenderer struct{}
type zulipModelRenderer struct{}

type zulipStatusRenderer struct{}
type zulipLegacyStatusRenderer struct{}

func (zulipLocatorRenderer) RenderStructured(_ context.Context, env deliveryfmt.StructuredEnvelope[locatorfmt.Response]) (deliveryfmt.StructuredPresentation, error) {
	return deliveryfmt.StructuredPresentation{
		Text:           presentation.RenderLocator(env.Body),
		DeliveryFormat: deliveryfmt.DeliveryFormatMarkdown,
	}, nil
}

func (zulipModelRenderer) RenderStructured(_ context.Context, env deliveryfmt.StructuredEnvelope[modelfmt.Response]) (deliveryfmt.StructuredPresentation, error) {
	if env.Descriptor.Type != modelfmt.ResponseDescriptor.Type {
		return deliveryfmt.StructuredPresentation{}, deliveryfmt.ErrStructuredEnvelopeMismatch
	}
	text, err := presentation.RenderModel(env.Body)
	if err != nil {
		return deliveryfmt.StructuredPresentation{}, err
	}
	return deliveryfmt.StructuredPresentation{Text: text, DeliveryFormat: deliveryfmt.DeliveryFormatMarkdown}, nil
}

// NewModelStructuredRegistrar registers Zulip model response presentation.
func NewModelStructuredRegistrar() deliveryfx.StructuredRegistryRegistrar {
	return deliveryfx.NewStructuredRegistrar(deliveryfmt.TransportZulip, modelfmt.ResponseDescriptor, zulipModelRenderer{})
}

func (zulipStatusRenderer) RenderStructured(_ context.Context, env deliveryfmt.StructuredEnvelope[statusfmt.Response]) (deliveryfmt.StructuredPresentation, error) {
	return deliveryfmt.StructuredPresentation{Text: presentation.RenderStatus(env.Body), DeliveryFormat: deliveryfmt.DeliveryFormatMarkdown}, nil
}

func (zulipLegacyStatusRenderer) RenderStructured(_ context.Context, env deliveryfmt.StructuredEnvelope[statusfmt.Response]) (deliveryfmt.StructuredPresentation, error) {
	return deliveryfmt.StructuredPresentation{Text: presentation.RenderLegacyStatus(env.Body), DeliveryFormat: deliveryfmt.DeliveryFormatMarkdown}, nil
}

// NewLocatorStructuredRegistrar registers Zulip locator response presentation.
func NewLocatorStructuredRegistrar() deliveryfx.StructuredRegistryRegistrar {
	return deliveryfx.NewStructuredRegistrar(deliveryfmt.TransportZulip, locatorfmt.ResponseDescriptor, zulipLocatorRenderer{})
}

// NewStatusStructuredRegistrar registers Zulip status response presentation.
func NewStatusStructuredRegistrar() deliveryfx.StructuredRegistryRegistrar {
	return func(registry *deliveryfmt.StructuredRegistry) error {
		if err := deliveryfmt.RegisterStructuredRenderer(registry, deliveryfmt.TransportZulip, statusfmt.ResponseDescriptor, zulipStatusRenderer{}); err != nil {
			return err
		}
		if err := deliveryfmt.RegisterStructuredRenderer(registry, deliveryfmt.TransportZulip, statusfmt.LegacyV2ResponseDescriptor, zulipLegacyStatusRenderer{}); err != nil {
			return err
		}
		return deliveryfmt.RegisterStructuredRenderer(registry, deliveryfmt.TransportZulip, statusfmt.LegacyResponseDescriptor, zulipLegacyStatusRenderer{})
	}
}

type zulipSessionNoticeRenderer struct{}
type zulipSessionWarningRenderer struct{}

func (zulipSessionNoticeRenderer) RenderStructured(_ context.Context, env deliveryfmt.StructuredEnvelope[sessionfmt.Notice]) (deliveryfmt.StructuredPresentation, error) {
	text, err := presentation.RenderSessionNotice(env.Body)
	return deliveryfmt.StructuredPresentation{Text: text, DeliveryFormat: deliveryfmt.DeliveryFormatMarkdown}, err
}

func (zulipSessionWarningRenderer) RenderStructured(_ context.Context, env deliveryfmt.StructuredEnvelope[sessionfmt.Warning]) (deliveryfmt.StructuredPresentation, error) {
	text, err := presentation.RenderSessionWarning(env.Body)
	return deliveryfmt.StructuredPresentation{Text: text, DeliveryFormat: deliveryfmt.DeliveryFormatMarkdown}, err
}

// NewSessionStructuredRegistrar registers Zulip session lifecycle presentation.
func NewSessionStructuredRegistrar() deliveryfx.StructuredRegistryRegistrar {
	return func(registry *deliveryfmt.StructuredRegistry) error {
		if err := deliveryfmt.RegisterStructuredRenderer(registry, deliveryfmt.TransportZulip, sessionfmt.NoticeDescriptor, zulipSessionNoticeRenderer{}); err != nil {
			return err
		}
		return deliveryfmt.RegisterStructuredRenderer(registry, deliveryfmt.TransportZulip, sessionfmt.WarningDescriptor, zulipSessionWarningRenderer{})
	}
}

// NewSessionStructuredRequirements requires both lifecycle renderers at composition.
func NewSessionStructuredRequirements() []deliveryfx.StructuredRegistryRequirement {
	return []deliveryfx.StructuredRegistryRequirement{
		{Transport: deliveryfmt.TransportZulip, MessageType: sessionfmt.NoticeDescriptor.Type},
		{Transport: deliveryfmt.TransportZulip, MessageType: sessionfmt.WarningDescriptor.Type},
	}
}

type zulipGoalProgressRenderer struct{}

func (zulipGoalProgressRenderer) RenderStructured(_ context.Context, env deliveryfmt.StructuredEnvelope[goalkeepercmd.GoalProgress]) (deliveryfmt.StructuredPresentation, error) {
	return deliveryfmt.StructuredPresentation{
		Text:           presentation.RenderGoalProgress(env.Body),
		DeliveryFormat: deliveryfmt.DeliveryFormatMarkdown,
	}, nil
}

type zulipGoalOutcomeRenderer struct{}

func (zulipGoalOutcomeRenderer) RenderStructured(_ context.Context, env deliveryfmt.StructuredEnvelope[goalkeepercmd.GoalOutcome]) (deliveryfmt.StructuredPresentation, error) {
	return deliveryfmt.StructuredPresentation{
		Text:           presentation.RenderGoalOutcome(env.Body),
		DeliveryFormat: deliveryfmt.DeliveryFormatMarkdown,
	}, nil
}

// NewGoalProgressStructuredRegistrar registers Zulip goal progress presentation.
func NewGoalProgressStructuredRegistrar() deliveryfx.StructuredRegistryRegistrar {
	return deliveryfx.NewStructuredRegistrar(deliveryfmt.TransportZulip, goalkeepercmd.ProgressDescriptor, zulipGoalProgressRenderer{})
}

// NewGoalOutcomeStructuredRegistrar registers Zulip goal outcome presentation.
func NewGoalOutcomeStructuredRegistrar() deliveryfx.StructuredRegistryRegistrar {
	return deliveryfx.NewStructuredRegistrar(deliveryfmt.TransportZulip, goalkeepercmd.OutcomeDescriptor, zulipGoalOutcomeRenderer{})
}

type zulipTurnFailureRenderer struct{}

func (zulipTurnFailureRenderer) RenderStructured(_ context.Context, env deliveryfmt.StructuredEnvelope[deliveryfmt.TurnFailure]) (deliveryfmt.StructuredPresentation, error) {
	return deliveryfmt.StructuredPresentation{
		Text:           presentation.RenderTurnFailure(env.Body),
		DeliveryFormat: deliveryfmt.DeliveryFormatNone,
	}, nil
}

// NewTurnFailureStructuredRegistrar registers literal failed-final presentation.
func NewTurnFailureStructuredRegistrar() deliveryfx.StructuredRegistryRegistrar {
	return deliveryfx.NewStructuredRegistrar(deliveryfmt.TransportZulip, deliveryfmt.TurnFailureDescriptor, zulipTurnFailureRenderer{})
}
