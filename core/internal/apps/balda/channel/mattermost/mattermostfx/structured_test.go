//go:build unit || (!integration && !e2e)

package mattermostfx

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/deliveryfmt"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliveryfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/modelfmt"
	"github.com/baldaworks/balda/core/internal/apps/balda/permissioncmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/permissionfmt"
	"github.com/baldaworks/balda/core/internal/apps/balda/questioncmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/questionfmt"
	"github.com/baldaworks/balda/core/internal/apps/balda/statusfmt"
	"go.uber.org/fx"
)

func TestQuestionStructuredRegistrarRendersMarkdownOptions(t *testing.T) {
	registry := deliveryfmt.NewStructuredRegistry()
	if err := NewQuestionStructuredRegistrar()(registry); err != nil {
		t.Fatalf("NewQuestionStructuredRegistrar() error = %v", err)
	}
	presentation, err := deliveryfmt.RenderStructured(context.Background(), registry, deliveryfmt.TransportMattermost, deliveryfmt.StructuredEnvelope[questionfmt.Request]{
		Descriptor: questionfmt.RequestDescriptor,
		Body: questionfmt.Request{
			Prompt:  "Choose a deployment target.",
			Options: []questioncmd.Option{{ID: "prod", Label: "Production"}},
		},
	})
	if err != nil {
		t.Fatalf("RenderStructured() error = %v", err)
	}
	if got, want := presentation.DeliveryFormat, deliveryfmt.DeliveryFormatMarkdown; got != want {
		t.Fatalf("DeliveryFormat = %q, want %q", got, want)
	}
	if !strings.Contains(presentation.Text, "Production") {
		t.Fatalf("presentation text = %q, want rendered option", presentation.Text)
	}
}

func TestModelStructuredRegistrar(t *testing.T) {
	t.Parallel()

	registry := deliveryfmt.NewStructuredRegistry()
	if err := NewModelStructuredRegistrar()(registry); err != nil {
		t.Fatalf("register model renderer: %v", err)
	}
	got, err := deliveryfmt.RenderStructured(context.Background(), registry, deliveryfmt.TransportMattermost, deliveryfmt.StructuredEnvelope[modelfmt.Response]{
		Descriptor: modelfmt.ResponseDescriptor,
		Body: modelfmt.Response{
			HasRequestedModel: true, RequestedModel: "model-b",
			ActiveModel: "model-a", ActiveModelKind: modelfmt.ActiveModelKindProviderObserved,
			AvailableModels: []modelfmt.AvailableModel{
				{ID: "model-a", Label: "Model A", Active: true},
				{ID: "model-b", Label: "Model B", Requested: true},
			},
		},
	})
	if err != nil {
		t.Fatalf("RenderStructured() error = %v", err)
	}
	if got.DeliveryFormat != deliveryfmt.DeliveryFormatMarkdown ||
		!strings.Contains(got.Text, "model-a") || !strings.Contains(got.Text, "Model B") ||
		!strings.Contains(got.Text, "[active]") || !strings.Contains(got.Text, "[requested]") {
		t.Fatalf("presentation = %+v", got)
	}
	change, err := deliveryfmt.RenderStructured(context.Background(), registry, deliveryfmt.TransportMattermost, deliveryfmt.StructuredEnvelope[modelfmt.Response]{
		Descriptor: modelfmt.ResponseDescriptor,
		Body: modelfmt.Response{Change: &modelfmt.ChangeResult{
			Outcome: modelfmt.OutcomeChangedReplacement, EffectiveModel: "model-next", ContextPreserved: true,
		}},
	})
	if err != nil || change.DeliveryFormat != deliveryfmt.DeliveryFormatMarkdown ||
		!strings.Contains(change.Text, "changed replacement") || !strings.Contains(change.Text, "session and context preserved") {
		t.Fatalf("change presentation = %+v, %v", change, err)
	}
	if _, err := deliveryfmt.RenderStructured(context.Background(), registry, deliveryfmt.TransportMattermost, deliveryfmt.StructuredEnvelope[modelfmt.Response]{
		Descriptor: modelfmt.ResponseDescriptor,
		Body:       modelfmt.Response{AvailableModels: make([]modelfmt.AvailableModel, modelfmt.MaxAvailableModels+1)},
	}); err == nil {
		t.Fatal("invalid model body rendered without error")
	}
	if _, err := deliveryfmt.RenderStructured(context.Background(), deliveryfmt.NewStructuredRegistry(), deliveryfmt.TransportMattermost, deliveryfmt.StructuredEnvelope[modelfmt.Response]{
		Descriptor: modelfmt.ResponseDescriptor,
	}); !errors.Is(err, deliveryfmt.ErrStructuredRendererNotFound) {
		t.Fatalf("missing renderer error = %v", err)
	}
}

func TestStatusStructuredRegistrar(t *testing.T) {
	t.Parallel()
	registry := deliveryfmt.NewStructuredRegistry()
	if err := NewStatusStructuredRegistrar()(registry); err != nil {
		t.Fatal(err)
	}
	got, err := deliveryfmt.RenderStructured(context.Background(), registry, deliveryfmt.TransportMattermost, deliveryfmt.StructuredEnvelope[statusfmt.Response]{
		Descriptor: statusfmt.ResponseDescriptor,
		Body:       statusfmt.Response{ProviderID: "codex", HasRequestedModel: true, RequestedModel: "model-b", Model: "model-b", TurnActive: true, UserText: "**unsafe**"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.DeliveryFormat != deliveryfmt.DeliveryFormatMarkdown || !strings.Contains(got.Text, "\\*\\*unsafe\\*\\*") || !strings.Contains(got.Text, "Requested model") || !strings.Contains(got.Text, "Active model") || !strings.Contains(got.Text, "pending") || !strings.Contains(got.Text, "unknown") {
		t.Fatalf("presentation = %+v", got)
	}
	for _, descriptor := range []deliveryfmt.Descriptor[statusfmt.Response]{statusfmt.LegacyResponseDescriptor, statusfmt.LegacyV2ResponseDescriptor} {
		legacy, renderErr := deliveryfmt.RenderStructured(context.Background(), registry, deliveryfmt.TransportMattermost, deliveryfmt.StructuredEnvelope[statusfmt.Response]{Descriptor: descriptor, Body: statusfmt.Response{ProviderID: "codex", Model: "legacy-projection"}})
		if renderErr != nil || !strings.Contains(legacy.Text, "legacy\\-projection") || strings.Contains(legacy.Text, "Active model") || strings.Contains(legacy.Text, "Requested model") {
			t.Fatalf("legacy status presentation = %+v, error = %v", legacy, renderErr)
		}
	}
	idle, err := deliveryfmt.RenderStructured(context.Background(), registry, deliveryfmt.TransportMattermost, deliveryfmt.StructuredEnvelope[statusfmt.Response]{Descriptor: statusfmt.ResponseDescriptor})
	if err != nil || !strings.Contains(idle.Text, "No conversation turn is active") || strings.Contains(strings.ToLower(idle.Text), "idle") || strings.Contains(idle.Text, "Request:") {
		t.Fatalf("idle presentation = %+v, error = %v", idle, err)
	}
}

func TestPermissionStructuredRegistrarRendersReplyInstructions(t *testing.T) {
	registry := deliveryfmt.NewStructuredRegistry()
	if err := NewPermissionStructuredRegistrar()(registry); err != nil {
		t.Fatalf("NewPermissionStructuredRegistrar() error = %v", err)
	}
	presentation, err := deliveryfmt.RenderStructured(context.Background(), registry, deliveryfmt.TransportMattermost, deliveryfmt.StructuredEnvelope[permissioncmd.Request]{
		Descriptor: permissionfmt.RequestDescriptor,
		Body: permissioncmd.Request{
			ToolCall: permissioncmd.ToolCall{Title: "Run deployment"},
			Options:  []permissioncmd.Option{{ID: "allow", Name: "Allow once"}},
		},
	})
	if err != nil {
		t.Fatalf("RenderStructured() error = %v", err)
	}
	if got, want := presentation.DeliveryFormat, deliveryfmt.DeliveryFormatMarkdown; got != want {
		t.Fatalf("DeliveryFormat = %q, want %q", got, want)
	}
	if !strings.Contains(presentation.Text, "Reply with the number or option name") {
		t.Fatalf("presentation text = %q, want reply instructions", presentation.Text)
	}
}

func TestTurnFailureStructuredRegistrar(t *testing.T) {
	t.Parallel()
	registry := deliveryfmt.NewStructuredRegistry()
	if err := NewTurnFailureStructuredRegistrar()(registry); err != nil {
		t.Fatalf("register turn failure: %v", err)
	}
	got, err := deliveryfmt.RenderStructured(context.Background(), registry, deliveryfmt.TransportMattermost, deliveryfmt.StructuredEnvelope[deliveryfmt.TurnFailure]{
		Descriptor: deliveryfmt.TurnFailureDescriptor,
		Body:       deliveryfmt.TurnFailure{Text: "Provider error:\nmodel busy"},
	})
	if err != nil {
		t.Fatalf("render turn failure: %v", err)
	}
	if got.DeliveryFormat != deliveryfmt.DeliveryFormatNone {
		t.Fatalf("DeliveryFormat = %q", got.DeliveryFormat)
	}
	if got.Text != "```\nProvider error:\nmodel busy\n```" {
		t.Fatalf("rendered failure = %q", got.Text)
	}
	// Use the production formatter registry and transport contribution. Failure
	// presentation must retain the fenced body through identity formatting.
	var formats deliveryfmt.PromptRegistry
	app := fx.New(fx.NopLogger, deliveryfx.Module,
		fx.Provide(fx.Annotate(NewPromptRegistryContribution, fx.ResultTags(`group:"balda_delivery_prompt_contribution"`))),
		fx.Populate(&formats),
	)
	if err := app.Err(); err != nil {
		t.Fatal(err)
	}
	name, _, formatter, err := formats.Resolve(deliveryfmt.TransportMattermost, got.DeliveryFormat)
	if err != nil {
		t.Fatal(err)
	}
	message, err := formatter.Format(got.Text)
	if err != nil {
		t.Fatal(err)
	}
	if name != deliveryfmt.NamePlainText || message.Name != deliveryfmt.NamePlainText || message.Text != got.Text || message.PlainFallback != got.Text {
		t.Fatalf("failure must keep identity presentation, name=%s message=%+v", name, message)
	}
}
