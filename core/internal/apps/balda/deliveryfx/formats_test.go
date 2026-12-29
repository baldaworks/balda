//go:build unit || (!integration && !e2e)

package deliveryfx

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/channel/slackagent/presentation"
	baldatelegram "github.com/baldaworks/balda/core/internal/apps/balda/channel/telegram"
	telegrampresentation "github.com/baldaworks/balda/core/internal/apps/balda/channel/telegram/presentation"
	baldazulip "github.com/baldaworks/balda/core/internal/apps/balda/channel/zulip"
	zulippresentation "github.com/baldaworks/balda/core/internal/apps/balda/channel/zulip/presentation"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliverycmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliveryfmt"
	"github.com/baldaworks/balda/core/internal/apps/balda/goalkeepercmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/locatorfmt"
	"github.com/baldaworks/balda/core/internal/apps/balda/modelfmt"
	"github.com/baldaworks/balda/core/internal/apps/balda/permissioncmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/permissionfmt"
	"github.com/baldaworks/balda/core/internal/apps/balda/progressfmt"
	"github.com/baldaworks/balda/core/internal/apps/balda/questioncmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/questionfmt"
)

func TestMessageFormatRegistryProvidesCurrentPromptRoutes(t *testing.T) {
	t.Parallel()

	registry, err := newMessageFormatRegistry(promptRegistryParams{
		Contributions: []PromptRegistryContribution{
			telegramfxPromptContributionForTest(),
			zulipfxPromptContributionForTest(),
		},
	})
	if err != nil {
		t.Fatalf("newMessageFormatRegistry() error = %v", err)
	}

	for _, test := range []struct {
		transport      string
		deliveryFormat deliveryfmt.DeliveryFormat
		wantName       deliveryfmt.Name
		wantRule       string
	}{
		{deliveryfmt.TransportTelegram, deliveryfmt.DeliveryFormatRichMarkdown, deliveryfmt.NameTelegramRichMarkdown, "Telegram Rich Markdown"},
		{deliveryfmt.TransportTelegram, deliveryfmt.DeliveryFormatRichHTML, deliveryfmt.NameTelegramRichHTML, "Telegram Rich HTML"},
		{deliveryfmt.TransportTelegram, deliveryfmt.DeliveryFormatNone, deliveryfmt.NamePlainText, "plain text only"},
		{deliveryfmt.TransportSlackAgent, deliveryfmt.DeliveryFormatMrkdwn, deliveryfmt.NameSlackMrkdwn, "Slack mrkdwn"},
		{deliveryfmt.TransportZulip, deliveryfmt.DeliveryFormatMarkdown, deliveryfmt.NameZulipMarkdown, "Zulip-compatible Markdown"},
	} {
		t.Run(test.transport+"/"+string(test.deliveryFormat), func(t *testing.T) {
			name, format, _, err := registry.Resolve(test.transport, test.deliveryFormat)
			if err != nil {
				t.Fatalf("Resolve() error = %v", err)
			}
			if name != test.wantName || !strings.Contains(format.Instructions, test.wantRule) {
				t.Fatalf("Resolve() = %q, %+v; want %q containing %q", name, format, test.wantName, test.wantRule)
			}
		})
	}
}

func TestMessageFormatRegistryFormatsCurrentRoutes(t *testing.T) {
	t.Parallel()

	registry, err := newMessageFormatRegistry(promptRegistryParams{
		Contributions: []PromptRegistryContribution{
			telegramfxPromptContributionForTest(),
			zulipfxPromptContributionForTest(),
		},
	})
	if err != nil {
		t.Fatalf("newMessageFormatRegistry() error = %v", err)
	}
	tests := []struct {
		name            string
		transport       string
		deliveryFormat  deliveryfmt.DeliveryFormat
		input           string
		wantText        string
		wantPlain       string
		wantMessageName deliveryfmt.Name
	}{
		{
			name:            "telegram rich markdown",
			transport:       deliveryfmt.TransportTelegram,
			deliveryFormat:  deliveryfmt.DeliveryFormatRichMarkdown,
			input:           "**Build:** passed",
			wantText:        "**Build:** passed",
			wantPlain:       "**Build:** passed",
			wantMessageName: deliveryfmt.NameTelegramRichMarkdown,
		},
		{
			name:            "telegram rich html",
			transport:       deliveryfmt.TransportTelegram,
			deliveryFormat:  deliveryfmt.DeliveryFormatRichHTML,
			input:           `<b>Build</b> <script>alert(1)</script> &amp; done`,
			wantText:        `<b>Build</b> &lt;script&gt;alert(1)&lt;/script&gt; &amp; done`,
			wantPlain:       "Build alert(1) & done",
			wantMessageName: deliveryfmt.NameTelegramRichHTML,
		},
		{
			name:            "telegram plain",
			transport:       deliveryfmt.TransportTelegram,
			deliveryFormat:  deliveryfmt.DeliveryFormatNone,
			input:           "<b>literal</b>",
			wantText:        "<b>literal</b>",
			wantPlain:       "<b>literal</b>",
			wantMessageName: deliveryfmt.NamePlainText,
		},
		{
			name:            "slack agent native",
			transport:       deliveryfmt.TransportSlackAgent,
			deliveryFormat:  deliveryfmt.DeliveryFormatMrkdwn,
			input:           "*Build:* passed",
			wantText:        "*Build:* passed",
			wantPlain:       "*Build:* passed",
			wantMessageName: deliveryfmt.NameSlackMrkdwn,
		},
		{
			name:            "zulip native",
			transport:       deliveryfmt.TransportZulip,
			deliveryFormat:  deliveryfmt.DeliveryFormatMarkdown,
			input:           "**Build:** passed",
			wantText:        "**Build:** passed",
			wantPlain:       "Build: passed",
			wantMessageName: deliveryfmt.NameZulipMarkdown,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			_, _, formatter, err := registry.Resolve(test.transport, test.deliveryFormat)
			if err != nil {
				t.Fatalf("Resolve() error = %v", err)
			}
			message, err := formatter.Format(test.input)
			if err != nil {
				t.Fatalf("Format() error = %v", err)
			}
			if message.Name != test.wantMessageName || message.Text != test.wantText || message.PlainFallback != test.wantPlain {
				t.Fatalf("Format() = %+v, want name=%q text=%q plain=%q", message, test.wantMessageName, test.wantText, test.wantPlain)
			}
		})
	}
}

func TestStructuredMessageRegistryProvidesCurrentStructuredRoutes(t *testing.T) {
	t.Parallel()

	registry, err := newStructuredMessageRegistry(structuredRegistryParams{
		Registrars: []StructuredRegistryRegistrar{
			permissionfmt.RegisterStructuredRenderers,
			progressfmt.RegisterStructuredRenderers,
			questionfmt.RegisterStructuredRenderers,
			telegramfxRegisterStructuredRenderersForTest,
			slackagentRegisterStructuredRenderersForTest,
			zulipfxRegisterStructuredRenderersForTest,
		},
	})
	if err != nil {
		t.Fatalf("newStructuredMessageRegistry() error = %v", err)
	}

	for _, test := range []struct {
		name      string
		transport string
		render    func(context.Context, *deliveryfmt.StructuredRegistry) (deliveryfmt.StructuredPresentation, error)
	}{
		{
			name:      "permission telegram",
			transport: deliveryfmt.TransportTelegram,
			render: func(ctx context.Context, reg *deliveryfmt.StructuredRegistry) (deliveryfmt.StructuredPresentation, error) {
				return deliveryfmt.RenderStructured(ctx, reg, deliveryfmt.TransportTelegram, deliveryfmt.StructuredEnvelope[permissioncmd.Request]{
					Descriptor: permissionfmt.RequestDescriptor,
					Body: permissioncmd.Request{
						ToolCall: permissioncmd.ToolCall{Title: "Command approval"},
					},
				})
			},
		},
		{
			name:      "question slack agent",
			transport: deliveryfmt.TransportSlackAgent,
			render: func(ctx context.Context, reg *deliveryfmt.StructuredRegistry) (deliveryfmt.StructuredPresentation, error) {
				return deliveryfmt.RenderStructured(ctx, reg, deliveryfmt.TransportSlackAgent, deliveryfmt.StructuredEnvelope[questionfmt.Request]{
					Descriptor: questionfmt.RequestDescriptor,
					Body: questionfmt.Request{
						Prompt:  "Continue?",
						Options: []questioncmd.Option{{ID: "yes", Label: "Yes"}},
					},
				})
			},
		},
		{
			name:      "progress zulip",
			transport: deliveryfmt.TransportZulip,
			render: func(ctx context.Context, reg *deliveryfmt.StructuredRegistry) (deliveryfmt.StructuredPresentation, error) {
				return deliveryfmt.RenderStructured(ctx, reg, deliveryfmt.TransportZulip, deliveryfmt.StructuredEnvelope[progressfmt.Request]{
					Descriptor: progressfmt.RequestDescriptor,
					Body: progressfmt.Request{
						Progress: deliverycmd.Progress{Kind: deliverycmd.ProgressPlanUpdate, Text: "plan", Visible: true},
					},
				})
			},
		},
		{
			name:      "locator telegram",
			transport: deliveryfmt.TransportTelegram,
			render: func(ctx context.Context, reg *deliveryfmt.StructuredRegistry) (deliveryfmt.StructuredPresentation, error) {
				return deliveryfmt.RenderStructured(ctx, reg, deliveryfmt.TransportTelegram, deliveryfmt.StructuredEnvelope[locatorfmt.Response]{
					Descriptor: locatorfmt.ResponseDescriptor,
					Body:       locatorfmt.Response{Transport: "telegram", Locator: "telegram:-1001:77"},
				})
			},
		},
		{
			name:      "locator slack agent",
			transport: deliveryfmt.TransportSlackAgent,
			render: func(ctx context.Context, reg *deliveryfmt.StructuredRegistry) (deliveryfmt.StructuredPresentation, error) {
				return deliveryfmt.RenderStructured(ctx, reg, deliveryfmt.TransportSlackAgent, deliveryfmt.StructuredEnvelope[locatorfmt.Response]{
					Descriptor: locatorfmt.ResponseDescriptor,
					Body:       locatorfmt.Response{Transport: "slackagent", Locator: "slackagent:c:T123:C456"},
				})
			},
		},
		{
			name:      "locator zulip",
			transport: deliveryfmt.TransportZulip,
			render: func(ctx context.Context, reg *deliveryfmt.StructuredRegistry) (deliveryfmt.StructuredPresentation, error) {
				return deliveryfmt.RenderStructured(ctx, reg, deliveryfmt.TransportZulip, deliveryfmt.StructuredEnvelope[locatorfmt.Response]{
					Descriptor: locatorfmt.ResponseDescriptor,
					Body:       locatorfmt.Response{Transport: "zulip", Locator: "zulip:s:42:deploys"},
				})
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			presentation, err := test.render(context.Background(), registry)
			if err != nil {
				t.Fatalf("RenderStructured() error = %v", err)
			}
			if strings.TrimSpace(presentation.Text) == "" {
				t.Fatalf("presentation = %+v, want non-empty text", presentation)
			}
		})
	}
}

func telegramfxPromptContributionForTest() PromptRegistryContribution {
	richMarkdownRule, richMarkdownExample := baldatelegram.FormattingPromptRuleAndExample(baldatelegram.FormattingModeRichMarkdown)
	richHTMLRule, richHTMLExample := baldatelegram.FormattingPromptRuleAndExample(baldatelegram.FormattingModeRichHTML)
	return PromptRegistryContribution{
		Formats: []deliveryfmt.Format{
			{Name: deliveryfmt.NameTelegramRichMarkdown, Instructions: richMarkdownRule, Example: richMarkdownExample},
			{Name: deliveryfmt.NameTelegramRichHTML, Instructions: richHTMLRule, Example: richHTMLExample},
		},
		Formatters: []deliveryfmt.FormatterRegistration{
			{Name: deliveryfmt.NameTelegramRichMarkdown, Formatter: identityFormatter{name: deliveryfmt.NameTelegramRichMarkdown}},
			{Name: deliveryfmt.NameTelegramRichHTML, Formatter: testTelegramHTMLFormatter{}},
		},
		Routes: []deliveryfmt.Route{
			{Transport: deliveryfmt.TransportTelegram, DeliveryFormat: deliveryfmt.DeliveryFormatRichMarkdown, RegisteredName: deliveryfmt.NameTelegramRichMarkdown},
			{Transport: deliveryfmt.TransportTelegram, DeliveryFormat: deliveryfmt.DeliveryFormatRichHTML, RegisteredName: deliveryfmt.NameTelegramRichHTML},
		},
	}
}

func zulipfxPromptContributionForTest() PromptRegistryContribution {
	rule, example := baldazulip.FormattingPromptRuleAndExample()
	return PromptRegistryContribution{
		Formats: []deliveryfmt.Format{
			{Name: deliveryfmt.NameZulipMarkdown, Instructions: rule, Example: example},
		},
		Formatters: []deliveryfmt.FormatterRegistration{
			{Name: deliveryfmt.NameZulipMarkdown, Formatter: testZulipMarkdownFormatter{}},
		},
		Routes: []deliveryfmt.Route{
			{Transport: deliveryfmt.TransportZulip, DeliveryFormat: deliveryfmt.DeliveryFormatMarkdown, RegisteredName: deliveryfmt.NameZulipMarkdown},
		},
	}
}

func telegramfxRegisterStructuredRenderersForTest(reg *deliveryfmt.StructuredRegistry) error {
	if err := deliveryfmt.RegisterStructuredRenderer(reg, deliveryfmt.TransportTelegram, questionfmt.RequestDescriptor, testTelegramQuestionRenderer{}); err != nil {
		return err
	}
	if err := deliveryfmt.RegisterStructuredRenderer(reg, deliveryfmt.TransportTelegram, permissionfmt.RequestDescriptor, testTelegramPermissionRenderer{}); err != nil {
		return err
	}
	if err := deliveryfmt.RegisterStructuredRenderer(reg, deliveryfmt.TransportTelegram, progressfmt.RequestDescriptor, testTelegramProgressRenderer{}); err != nil {
		return err
	}
	return deliveryfmt.RegisterStructuredRenderer(reg, deliveryfmt.TransportTelegram, locatorfmt.ResponseDescriptor, testTelegramLocatorRenderer{})
}

func slackagentRegisterStructuredRenderersForTest(reg *deliveryfmt.StructuredRegistry) error {
	if err := deliveryfmt.RegisterStructuredRenderer(reg, deliveryfmt.TransportSlackAgent, questionfmt.RequestDescriptor, testSlackAgentQuestionRenderer{}); err != nil {
		return err
	}
	if err := deliveryfmt.RegisterStructuredRenderer(reg, deliveryfmt.TransportSlackAgent, permissionfmt.RequestDescriptor, testSlackAgentPermissionRenderer{}); err != nil {
		return err
	}
	if err := deliveryfmt.RegisterStructuredRenderer(reg, deliveryfmt.TransportSlackAgent, progressfmt.RequestDescriptor, testSlackAgentProgressRenderer{}); err != nil {
		return err
	}
	return deliveryfmt.RegisterStructuredRenderer(reg, deliveryfmt.TransportSlackAgent, locatorfmt.ResponseDescriptor, testSlackAgentLocatorRenderer{})
}

func zulipfxRegisterStructuredRenderersForTest(reg *deliveryfmt.StructuredRegistry) error {
	return deliveryfmt.RegisterStructuredRenderer(reg, deliveryfmt.TransportZulip, locatorfmt.ResponseDescriptor, testZulipLocatorRenderer{})
}

type testTelegramHTMLFormatter struct{}

type testZulipMarkdownFormatter struct{}

func (testZulipMarkdownFormatter) Name() deliveryfmt.Name {
	return deliveryfmt.NameZulipMarkdown
}

func (testZulipMarkdownFormatter) Format(text string) (deliveryfmt.Message, error) {
	return deliveryfmt.Message{
		Name:          deliveryfmt.NameZulipMarkdown,
		Text:          text,
		PlainFallback: baldazulip.MarkdownPlainText(text),
	}, nil
}

func (testTelegramHTMLFormatter) Name() deliveryfmt.Name {
	return deliveryfmt.NameTelegramRichHTML
}

func (testTelegramHTMLFormatter) Format(text string) (deliveryfmt.Message, error) {
	return deliveryfmt.Message{
		Name:          deliveryfmt.NameTelegramRichHTML,
		Text:          baldatelegram.EscapeHTML(text),
		PlainFallback: baldatelegram.HTMLPlainText(text),
	}, nil
}

type testTelegramQuestionRenderer struct{}

func (testTelegramQuestionRenderer) RenderStructured(_ context.Context, env deliveryfmt.StructuredEnvelope[questionfmt.Request]) (deliveryfmt.StructuredPresentation, error) {
	return deliveryfmt.StructuredPresentation{
		Text:           telegrampresentation.RenderQuestion(env.Body),
		DeliveryFormat: deliveryfmt.DeliveryFormatRichMarkdown,
	}, nil
}

type testTelegramPermissionRenderer struct{}

func (testTelegramPermissionRenderer) RenderStructured(_ context.Context, env deliveryfmt.StructuredEnvelope[permissioncmd.Request]) (deliveryfmt.StructuredPresentation, error) {
	return deliveryfmt.StructuredPresentation{
		Text:           telegrampresentation.RenderPermission(env.Body),
		DeliveryFormat: deliveryfmt.DeliveryFormatRichMarkdown,
	}, nil
}

type testTelegramProgressRenderer struct{}

func (testTelegramProgressRenderer) RenderStructured(_ context.Context, env deliveryfmt.StructuredEnvelope[progressfmt.Request]) (deliveryfmt.StructuredPresentation, error) {
	return deliveryfmt.StructuredPresentation{
		Text:           telegrampresentation.RenderProgress(env.Body),
		DeliveryFormat: deliveryfmt.DeliveryFormatRichMarkdown,
	}, nil
}

type testSlackAgentQuestionRenderer struct{}

func (testSlackAgentQuestionRenderer) RenderStructured(_ context.Context, env deliveryfmt.StructuredEnvelope[questionfmt.Request]) (deliveryfmt.StructuredPresentation, error) {
	return deliveryfmt.StructuredPresentation{
		Text:           presentation.RenderQuestion(env.Body),
		DeliveryFormat: deliveryfmt.DeliveryFormatMrkdwn,
	}, nil
}

type testSlackAgentPermissionRenderer struct{}

func (testSlackAgentPermissionRenderer) RenderStructured(_ context.Context, env deliveryfmt.StructuredEnvelope[permissioncmd.Request]) (deliveryfmt.StructuredPresentation, error) {
	return deliveryfmt.StructuredPresentation{
		Text:           presentation.RenderPermission(env.Body),
		DeliveryFormat: deliveryfmt.DeliveryFormatMrkdwn,
	}, nil
}

type testSlackAgentProgressRenderer struct{}

func (testSlackAgentProgressRenderer) RenderStructured(_ context.Context, env deliveryfmt.StructuredEnvelope[progressfmt.Request]) (deliveryfmt.StructuredPresentation, error) {
	return deliveryfmt.StructuredPresentation{
		Text:           presentation.RenderProgress(env.Body),
		DeliveryFormat: deliveryfmt.DeliveryFormatNone,
	}, nil
}

type testTelegramLocatorRenderer struct{}

func (testTelegramLocatorRenderer) RenderStructured(_ context.Context, env deliveryfmt.StructuredEnvelope[locatorfmt.Response]) (deliveryfmt.StructuredPresentation, error) {
	return deliveryfmt.StructuredPresentation{
		Text:           telegrampresentation.RenderLocator(env.Body),
		DeliveryFormat: deliveryfmt.DeliveryFormatRichMarkdown,
	}, nil
}

type testSlackAgentLocatorRenderer struct{}

func (testSlackAgentLocatorRenderer) RenderStructured(_ context.Context, env deliveryfmt.StructuredEnvelope[locatorfmt.Response]) (deliveryfmt.StructuredPresentation, error) {
	return deliveryfmt.StructuredPresentation{
		Text:           presentation.RenderLocator(env.Body),
		DeliveryFormat: deliveryfmt.DeliveryFormatMrkdwn,
	}, nil
}

type testZulipLocatorRenderer struct{}

func (testZulipLocatorRenderer) RenderStructured(_ context.Context, env deliveryfmt.StructuredEnvelope[locatorfmt.Response]) (deliveryfmt.StructuredPresentation, error) {
	return deliveryfmt.StructuredPresentation{
		Text:           zulippresentation.RenderLocator(env.Body),
		DeliveryFormat: deliveryfmt.DeliveryFormatMarkdown,
	}, nil
}

type testGoalProgressRenderer struct {
	render func(goalkeepercmd.GoalProgress) string
	format deliveryfmt.DeliveryFormat
}

func (r testGoalProgressRenderer) RenderStructured(_ context.Context, env deliveryfmt.StructuredEnvelope[goalkeepercmd.GoalProgress]) (deliveryfmt.StructuredPresentation, error) {
	return deliveryfmt.StructuredPresentation{
		Text:           r.render(env.Body),
		DeliveryFormat: r.format,
	}, nil
}

type testGoalOutcomeRenderer struct {
	render func(goalkeepercmd.GoalOutcome) string
	format deliveryfmt.DeliveryFormat
}

func (r testGoalOutcomeRenderer) RenderStructured(_ context.Context, env deliveryfmt.StructuredEnvelope[goalkeepercmd.GoalOutcome]) (deliveryfmt.StructuredPresentation, error) {
	return deliveryfmt.StructuredPresentation{
		Text:           r.render(env.Body),
		DeliveryFormat: r.format,
	}, nil
}

func TestStructuredRegistryRendersGoalKeeperAcrossTransports(t *testing.T) {
	t.Parallel()

	registry := deliveryfmt.NewStructuredRegistry()
	if err := deliveryfmt.RegisterStructuredRenderer(registry, deliveryfmt.TransportTelegram, goalkeepercmd.ProgressDescriptor, testGoalProgressRenderer{render: telegrampresentation.RenderGoalProgress, format: deliveryfmt.DeliveryFormatRichMarkdown}); err != nil {
		t.Fatalf("register: %v", err)
	}
	if err := deliveryfmt.RegisterStructuredRenderer(registry, deliveryfmt.TransportTelegram, goalkeepercmd.OutcomeDescriptor, testGoalOutcomeRenderer{render: telegrampresentation.RenderGoalOutcome, format: deliveryfmt.DeliveryFormatRichMarkdown}); err != nil {
		t.Fatalf("register: %v", err)
	}
	if err := deliveryfmt.RegisterStructuredRenderer(registry, deliveryfmt.TransportSlackAgent, goalkeepercmd.ProgressDescriptor, testGoalProgressRenderer{render: presentation.RenderGoalProgress, format: deliveryfmt.DeliveryFormatMrkdwn}); err != nil {
		t.Fatalf("register: %v", err)
	}
	if err := deliveryfmt.RegisterStructuredRenderer(registry, deliveryfmt.TransportSlackAgent, goalkeepercmd.OutcomeDescriptor, testGoalOutcomeRenderer{render: presentation.RenderGoalOutcome, format: deliveryfmt.DeliveryFormatMrkdwn}); err != nil {
		t.Fatalf("register: %v", err)
	}
	if err := deliveryfmt.RegisterStructuredRenderer(registry, deliveryfmt.TransportZulip, goalkeepercmd.ProgressDescriptor, testGoalProgressRenderer{render: zulippresentation.RenderGoalProgress, format: deliveryfmt.DeliveryFormatMarkdown}); err != nil {
		t.Fatalf("register: %v", err)
	}
	if err := deliveryfmt.RegisterStructuredRenderer(registry, deliveryfmt.TransportZulip, goalkeepercmd.OutcomeDescriptor, testGoalOutcomeRenderer{render: zulippresentation.RenderGoalOutcome, format: deliveryfmt.DeliveryFormatMarkdown}); err != nil {
		t.Fatalf("register: %v", err)
	}

	for _, transport := range []struct {
		name       string
		wantFormat deliveryfmt.DeliveryFormat
	}{
		{name: deliveryfmt.TransportTelegram, wantFormat: deliveryfmt.DeliveryFormatRichMarkdown},
		{name: deliveryfmt.TransportSlackAgent, wantFormat: deliveryfmt.DeliveryFormatMrkdwn},
		{name: deliveryfmt.TransportZulip, wantFormat: deliveryfmt.DeliveryFormatMarkdown},
	} {
		t.Run(transport.name+"/progress", func(t *testing.T) {
			p, err := deliveryfmt.RenderStructured(context.Background(), registry, transport.name, goalkeepercmd.ProgressEnvelope(goalkeepercmd.NewStartedProgress(10, "cross-transport goal")))
			if err != nil {
				t.Fatalf("RenderStructured(progress) error = %v", err)
			}
			if p.DeliveryFormat != transport.wantFormat {
				t.Fatalf("DeliveryFormat = %q, want %q", p.DeliveryFormat, transport.wantFormat)
			}
			if !strings.Contains(p.Text, "Goal run started") || !strings.Contains(p.Text, "cross-transport goal") {
				t.Fatalf("Text = %q, missing progress content", p.Text)
			}
		})

		t.Run(transport.name+"/outcome_routine", func(t *testing.T) {
			p, err := deliveryfmt.RenderStructured(context.Background(), registry, transport.name, goalkeepercmd.OutcomeEnvelope(goalkeepercmd.GoalOutcome{
				GoalReached:  true,
				ExportStatus: goalkeepercmd.GoalExportStatusExported,
				WhatWasDone:  "Fixed cross-transport bug.",
				Validation:   "verdict: pass",
				Verified:     "validator returned pass",
				NotVerified:  goalkeepercmd.DefaultNotVerifiedText,
				NextAction:   goalkeepercmd.DefaultExportedNextAction,
			}))
			if err != nil {
				t.Fatalf("RenderStructured(outcome) error = %v", err)
			}
			if p.DeliveryFormat != transport.wantFormat {
				t.Fatalf("DeliveryFormat = %q, want %q", p.DeliveryFormat, transport.wantFormat)
			}
			if !strings.Contains(p.Text, "Goal completed.") || !strings.Contains(p.Text, "Fixed cross-transport bug.") {
				t.Fatalf("Text = %q, missing outcome content", p.Text)
			}
		})

		t.Run(transport.name+"/outcome_failure", func(t *testing.T) {
			p, err := deliveryfmt.RenderStructured(context.Background(), registry, transport.name, goalkeepercmd.OutcomeEnvelope(goalkeepercmd.GoalOutcome{
				GoalReached: false,
				WhatWasDone: "failed attempt",
				Validation:  "verdict: fail\nEvidence: test broke",
				Verified:    "validator returned feedback",
				NotVerified: "coverage unverified",
				NextAction:  "fix tests",
			}))
			if err != nil {
				t.Fatalf("RenderStructured(outcome) error = %v", err)
			}
			if p.DeliveryFormat != transport.wantFormat {
				t.Fatalf("DeliveryFormat = %q, want %q", p.DeliveryFormat, transport.wantFormat)
			}
			for _, piece := range []string{"Goal not completed.", "failed attempt", "verdict: fail", "test broke", "validator returned feedback", "coverage unverified", "fix tests"} {
				if !strings.Contains(p.Text, piece) {
					t.Fatalf("Text = %q, missing %q", p.Text, piece)
				}
			}
		})
	}
}

type testModelRenderer struct {
	format deliveryfmt.DeliveryFormat
	err    error
}

func (r testModelRenderer) RenderStructured(_ context.Context, env deliveryfmt.StructuredEnvelope[modelfmt.Response]) (deliveryfmt.StructuredPresentation, error) {
	if r.err != nil {
		return deliveryfmt.StructuredPresentation{}, r.err
	}
	if err := modelfmt.Validate(env.Body); err != nil {
		return deliveryfmt.StructuredPresentation{}, err
	}
	return deliveryfmt.StructuredPresentation{Text: "model-response", DeliveryFormat: r.format}, nil
}

func TestStructuredMessageRegistryCoversModelDescriptorAndFailsClosed(t *testing.T) {
	t.Parallel()

	transports := []struct {
		name   string
		format deliveryfmt.DeliveryFormat
	}{
		{name: deliveryfmt.TransportTelegram, format: deliveryfmt.DeliveryFormatRichMarkdown},
		{name: deliveryfmt.TransportSlackAgent, format: deliveryfmt.DeliveryFormatMrkdwn},
		{name: deliveryfmt.TransportMattermost, format: deliveryfmt.DeliveryFormatMarkdown},
		{name: deliveryfmt.TransportZulip, format: deliveryfmt.DeliveryFormatMarkdown},
	}
	registrars := make([]StructuredRegistryRegistrar, 0, len(transports))
	requirements := make([]StructuredRegistryRequirement, 0, len(transports))
	for _, transport := range transports {
		registrars = append(registrars, NewStructuredRegistrar(
			transport.name, modelfmt.ResponseDescriptor, testModelRenderer{format: transport.format},
		))
		requirements = append(requirements, StructuredRegistryRequirement{
			Transport: transport.name, MessageType: modelfmt.ResponseDescriptor.Type,
		})
	}
	registry, err := newStructuredMessageRegistry(structuredRegistryParams{
		Registrars: registrars, Requirements: requirements,
	})
	if err != nil {
		t.Fatalf("newStructuredMessageRegistry() error = %v", err)
	}
	for _, transport := range transports {
		got, renderErr := deliveryfmt.RenderStructured(context.Background(), registry, transport.name, deliveryfmt.StructuredEnvelope[modelfmt.Response]{
			Descriptor: modelfmt.ResponseDescriptor,
			Body:       modelfmt.Response{AvailableModels: []modelfmt.AvailableModel{{ID: "model-a"}}},
		})
		if renderErr != nil || got.Text != "model-response" || got.DeliveryFormat != transport.format {
			t.Fatalf("%s RenderStructured() = %+v, %v", transport.name, got, renderErr)
		}
		if _, missingErr := deliveryfmt.RenderStructured(context.Background(), deliveryfmt.NewStructuredRegistry(), transport.name, deliveryfmt.StructuredEnvelope[modelfmt.Response]{
			Descriptor: modelfmt.ResponseDescriptor,
		}); !errors.Is(missingErr, deliveryfmt.ErrStructuredRendererNotFound) {
			t.Fatalf("%s missing renderer error = %v", transport.name, missingErr)
		}
	}
	if _, err := newStructuredMessageRegistry(structuredRegistryParams{Requirements: requirements}); !errors.Is(err, deliveryfmt.ErrStructuredRendererNotFound) {
		t.Fatalf("missing model registrar composition error = %v", err)
	}
	failing, err := newStructuredMessageRegistry(structuredRegistryParams{
		Registrars: []StructuredRegistryRegistrar{
			NewStructuredRegistrar(deliveryfmt.TransportTelegram, modelfmt.ResponseDescriptor, testModelRenderer{err: errors.New("render failed")}),
		},
		Requirements: []StructuredRegistryRequirement{{Transport: deliveryfmt.TransportTelegram, MessageType: modelfmt.ResponseDescriptor.Type}},
	})
	if err != nil {
		t.Fatalf("failing registrar composition error = %v", err)
	}
	if _, err := deliveryfmt.RenderStructured(context.Background(), failing, deliveryfmt.TransportTelegram, deliveryfmt.StructuredEnvelope[modelfmt.Response]{
		Descriptor: modelfmt.ResponseDescriptor,
	}); err == nil {
		t.Fatal("failing model renderer did not propagate error")
	}
}
