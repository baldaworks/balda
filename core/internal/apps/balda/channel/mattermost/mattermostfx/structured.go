package mattermostfx

import (
	"context"

	"github.com/baldaworks/balda/core/internal/apps/balda/channel/mattermost"
	"github.com/baldaworks/balda/core/internal/apps/balda/channel/mattermost/presentation"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliveryfmt"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliveryfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/goalkeepercmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/locatorfmt"
	"github.com/baldaworks/balda/core/internal/apps/balda/modelfmt"
	"github.com/baldaworks/balda/core/internal/apps/balda/permissioncmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/permissionfmt"
	"github.com/baldaworks/balda/core/internal/apps/balda/questionfmt"
	"github.com/baldaworks/balda/core/internal/apps/balda/sessionfmt"
	"github.com/baldaworks/balda/core/internal/apps/balda/statusfmt"
)

// NewPromptRegistryContribution registers Mattermost Markdown as this
// transport's model-authored presentation format.
func NewPromptRegistryContribution() deliveryfx.PromptRegistryContribution {
	rule, example := mattermost.FormattingPromptRuleAndExample()
	return deliveryfx.PromptRegistryContribution{
		Formats: []deliveryfmt.Format{
			{Name: deliveryfmt.NameMattermostMarkdown, Instructions: rule, Example: example},
		},
		Formatters: []deliveryfmt.FormatterRegistration{
			{Name: deliveryfmt.NameMattermostMarkdown, Formatter: markdownFormatter{}},
		},
		Routes: []deliveryfmt.Route{
			{
				Transport:      deliveryfmt.TransportMattermost,
				DeliveryFormat: deliveryfmt.DeliveryFormatMarkdown,
				RegisteredName: deliveryfmt.NameMattermostMarkdown,
			},
		},
	}
}

type markdownFormatter struct{}

func (markdownFormatter) Name() deliveryfmt.Name {
	return deliveryfmt.NameMattermostMarkdown
}

func (markdownFormatter) Format(text string) (deliveryfmt.Message, error) {
	return deliveryfmt.Message{
		Name:          deliveryfmt.NameMattermostMarkdown,
		Text:          text,
		PlainFallback: mattermost.MarkdownPlainText(text),
	}, nil
}

type mattermostLocatorRenderer struct{}
type mattermostModelRenderer struct{}

type mattermostStatusRenderer struct{}
type mattermostLegacyStatusRenderer struct{}

type mattermostQuestionRenderer struct{}

type mattermostPermissionRenderer struct{}

func (mattermostQuestionRenderer) RenderStructured(_ context.Context, env deliveryfmt.StructuredEnvelope[questionfmt.Request]) (deliveryfmt.StructuredPresentation, error) {
	return deliveryfmt.StructuredPresentation{
		Text:           presentation.RenderQuestion(env.Body),
		DeliveryFormat: deliveryfmt.DeliveryFormatMarkdown,
	}, nil
}

func (mattermostModelRenderer) RenderStructured(_ context.Context, env deliveryfmt.StructuredEnvelope[modelfmt.Response]) (deliveryfmt.StructuredPresentation, error) {
	if env.Descriptor.Type != modelfmt.ResponseDescriptor.Type {
		return deliveryfmt.StructuredPresentation{}, deliveryfmt.ErrStructuredEnvelopeMismatch
	}
	text, err := presentation.RenderModel(env.Body)
	if err != nil {
		return deliveryfmt.StructuredPresentation{}, err
	}
	return deliveryfmt.StructuredPresentation{Text: text, DeliveryFormat: deliveryfmt.DeliveryFormatMarkdown}, nil
}

// NewModelStructuredRegistrar registers Mattermost model response presentation.
func NewModelStructuredRegistrar() deliveryfx.StructuredRegistryRegistrar {
	return deliveryfx.NewStructuredRegistrar(deliveryfmt.TransportMattermost, modelfmt.ResponseDescriptor, mattermostModelRenderer{})
}

func (mattermostStatusRenderer) RenderStructured(_ context.Context, env deliveryfmt.StructuredEnvelope[statusfmt.Response]) (deliveryfmt.StructuredPresentation, error) {
	return deliveryfmt.StructuredPresentation{Text: presentation.RenderStatus(env.Body), DeliveryFormat: deliveryfmt.DeliveryFormatMarkdown}, nil
}

func (mattermostLegacyStatusRenderer) RenderStructured(_ context.Context, env deliveryfmt.StructuredEnvelope[statusfmt.Response]) (deliveryfmt.StructuredPresentation, error) {
	return deliveryfmt.StructuredPresentation{Text: presentation.RenderLegacyStatus(env.Body), DeliveryFormat: deliveryfmt.DeliveryFormatMarkdown}, nil
}

// NewQuestionStructuredRegistrar registers Mattermost question presentation.
func NewQuestionStructuredRegistrar() deliveryfx.StructuredRegistryRegistrar {
	return deliveryfx.NewStructuredRegistrar(
		deliveryfmt.TransportMattermost,
		questionfmt.RequestDescriptor,
		mattermostQuestionRenderer{},
	)
}

func (mattermostPermissionRenderer) RenderStructured(_ context.Context, env deliveryfmt.StructuredEnvelope[permissioncmd.Request]) (deliveryfmt.StructuredPresentation, error) {
	return deliveryfmt.StructuredPresentation{
		Text:           presentation.RenderPermission(env.Body),
		DeliveryFormat: deliveryfmt.DeliveryFormatMarkdown,
	}, nil
}

// NewPermissionStructuredRegistrar registers Mattermost permission prompts.
func NewPermissionStructuredRegistrar() deliveryfx.StructuredRegistryRegistrar {
	return deliveryfx.NewStructuredRegistrar(
		deliveryfmt.TransportMattermost,
		permissionfmt.RequestDescriptor,
		mattermostPermissionRenderer{},
	)
}

func (mattermostLocatorRenderer) RenderStructured(_ context.Context, env deliveryfmt.StructuredEnvelope[locatorfmt.Response]) (deliveryfmt.StructuredPresentation, error) {
	return deliveryfmt.StructuredPresentation{
		Text:           presentation.RenderLocator(env.Body),
		DeliveryFormat: deliveryfmt.DeliveryFormatMarkdown,
	}, nil
}

// NewLocatorStructuredRegistrar registers Mattermost locator presentation.
func NewLocatorStructuredRegistrar() deliveryfx.StructuredRegistryRegistrar {
	return deliveryfx.NewStructuredRegistrar(
		deliveryfmt.TransportMattermost,
		locatorfmt.ResponseDescriptor,
		mattermostLocatorRenderer{},
	)
}

// NewStatusStructuredRegistrar registers Mattermost status presentation.
func NewStatusStructuredRegistrar() deliveryfx.StructuredRegistryRegistrar {
	return func(registry *deliveryfmt.StructuredRegistry) error {
		if err := deliveryfmt.RegisterStructuredRenderer(registry, deliveryfmt.TransportMattermost, statusfmt.ResponseDescriptor, mattermostStatusRenderer{}); err != nil {
			return err
		}
		if err := deliveryfmt.RegisterStructuredRenderer(registry, deliveryfmt.TransportMattermost, statusfmt.LegacyV2ResponseDescriptor, mattermostLegacyStatusRenderer{}); err != nil {
			return err
		}
		return deliveryfmt.RegisterStructuredRenderer(registry, deliveryfmt.TransportMattermost, statusfmt.LegacyResponseDescriptor, mattermostLegacyStatusRenderer{})
	}
}

type mattermostSessionNoticeRenderer struct{}
type mattermostSessionWarningRenderer struct{}

func (mattermostSessionNoticeRenderer) RenderStructured(_ context.Context, env deliveryfmt.StructuredEnvelope[sessionfmt.Notice]) (deliveryfmt.StructuredPresentation, error) {
	text, err := presentation.RenderSessionNotice(env.Body)
	return deliveryfmt.StructuredPresentation{Text: text, DeliveryFormat: deliveryfmt.DeliveryFormatMarkdown}, err
}

func (mattermostSessionWarningRenderer) RenderStructured(_ context.Context, env deliveryfmt.StructuredEnvelope[sessionfmt.Warning]) (deliveryfmt.StructuredPresentation, error) {
	text, err := presentation.RenderSessionWarning(env.Body)
	return deliveryfmt.StructuredPresentation{Text: text, DeliveryFormat: deliveryfmt.DeliveryFormatMarkdown}, err
}

// NewSessionStructuredRegistrar registers Mattermost session lifecycle presentation.
func NewSessionStructuredRegistrar() deliveryfx.StructuredRegistryRegistrar {
	return func(registry *deliveryfmt.StructuredRegistry) error {
		if err := deliveryfmt.RegisterStructuredRenderer(registry, deliveryfmt.TransportMattermost, sessionfmt.NoticeDescriptor, mattermostSessionNoticeRenderer{}); err != nil {
			return err
		}
		return deliveryfmt.RegisterStructuredRenderer(registry, deliveryfmt.TransportMattermost, sessionfmt.WarningDescriptor, mattermostSessionWarningRenderer{})
	}
}

// NewSessionStructuredRequirements requires both lifecycle renderers at composition.
func NewSessionStructuredRequirements() []deliveryfx.StructuredRegistryRequirement {
	return []deliveryfx.StructuredRegistryRequirement{
		{Transport: deliveryfmt.TransportMattermost, MessageType: sessionfmt.NoticeDescriptor.Type},
		{Transport: deliveryfmt.TransportMattermost, MessageType: sessionfmt.WarningDescriptor.Type},
	}
}

type mattermostGoalProgressRenderer struct{}

func (mattermostGoalProgressRenderer) RenderStructured(_ context.Context, env deliveryfmt.StructuredEnvelope[goalkeepercmd.GoalProgress]) (deliveryfmt.StructuredPresentation, error) {
	return deliveryfmt.StructuredPresentation{
		Text:           presentation.RenderGoalProgress(env.Body),
		DeliveryFormat: deliveryfmt.DeliveryFormatMarkdown,
	}, nil
}

type mattermostGoalOutcomeRenderer struct{}

func (mattermostGoalOutcomeRenderer) RenderStructured(_ context.Context, env deliveryfmt.StructuredEnvelope[goalkeepercmd.GoalOutcome]) (deliveryfmt.StructuredPresentation, error) {
	return deliveryfmt.StructuredPresentation{
		Text:           presentation.RenderGoalOutcome(env.Body),
		DeliveryFormat: deliveryfmt.DeliveryFormatMarkdown,
	}, nil
}

// NewGoalProgressStructuredRegistrar registers Mattermost goal progress presentation.
func NewGoalProgressStructuredRegistrar() deliveryfx.StructuredRegistryRegistrar {
	return deliveryfx.NewStructuredRegistrar(
		deliveryfmt.TransportMattermost,
		goalkeepercmd.ProgressDescriptor,
		mattermostGoalProgressRenderer{},
	)
}

// NewGoalOutcomeStructuredRegistrar registers Mattermost goal outcome presentation.
func NewGoalOutcomeStructuredRegistrar() deliveryfx.StructuredRegistryRegistrar {
	return deliveryfx.NewStructuredRegistrar(
		deliveryfmt.TransportMattermost,
		goalkeepercmd.OutcomeDescriptor,
		mattermostGoalOutcomeRenderer{},
	)
}

type mattermostTurnFailureRenderer struct{}

func (mattermostTurnFailureRenderer) RenderStructured(_ context.Context, env deliveryfmt.StructuredEnvelope[deliveryfmt.TurnFailure]) (deliveryfmt.StructuredPresentation, error) {
	return deliveryfmt.StructuredPresentation{
		Text:           presentation.RenderTurnFailure(env.Body),
		DeliveryFormat: deliveryfmt.DeliveryFormatNone,
	}, nil
}

// NewTurnFailureStructuredRegistrar registers literal failed-final presentation.
func NewTurnFailureStructuredRegistrar() deliveryfx.StructuredRegistryRegistrar {
	return deliveryfx.NewStructuredRegistrar(deliveryfmt.TransportMattermost, deliveryfmt.TurnFailureDescriptor, mattermostTurnFailureRenderer{})
}
