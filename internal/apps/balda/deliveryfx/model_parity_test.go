package deliveryfx_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/baldaworks/balda/internal/apps/balda/channel/mattermost/mattermostfx"
	"github.com/baldaworks/balda/internal/apps/balda/channel/slackagent/slackagentfx"
	"github.com/baldaworks/balda/internal/apps/balda/channel/telegram/telegramfx"
	"github.com/baldaworks/balda/internal/apps/balda/channel/zulip/zulipfx"
	"github.com/baldaworks/balda/internal/apps/balda/deliveryfmt"
	"github.com/baldaworks/balda/internal/apps/balda/modelfmt"
)

type modelTransport struct {
	name     string
	format   deliveryfmt.DeliveryFormat
	register func(*deliveryfmt.StructuredRegistry) error
}

func modelTransports() []modelTransport {
	return []modelTransport{
		{name: deliveryfmt.TransportTelegram, format: deliveryfmt.DeliveryFormatRichMarkdown, register: telegramfx.NewModelStructuredRegistrar()},
		{name: deliveryfmt.TransportSlackAgent, format: deliveryfmt.DeliveryFormatMrkdwn, register: slackagentfx.NewModelStructuredRegistrar()},
		{name: deliveryfmt.TransportMattermost, format: deliveryfmt.DeliveryFormatMarkdown, register: mattermostfx.NewModelStructuredRegistrar()},
		{name: deliveryfmt.TransportZulip, format: deliveryfmt.DeliveryFormatMarkdown, register: zulipfx.NewModelStructuredRegistrar()},
	}
}

func newRegisteredModelRegistry(t *testing.T) *deliveryfmt.StructuredRegistry {
	t.Helper()
	registry := deliveryfmt.NewStructuredRegistry()
	for _, transport := range modelTransports() {
		if err := transport.register(registry); err != nil {
			t.Fatalf("register %s model renderer: %v", transport.name, err)
		}
		if err := deliveryfmt.RequireStructuredRenderer(registry, transport.name, modelfmt.ResponseDescriptor.Type); err != nil {
			t.Fatalf("require %s model renderer: %v", transport.name, err)
		}
		if err := transport.register(registry); err == nil {
			t.Fatalf("duplicate %s model renderer registration succeeded", transport.name)
		}
	}
	return registry
}

func renderModelAcrossTransports(
	t *testing.T,
	registry *deliveryfmt.StructuredRegistry,
	body modelfmt.Response,
) map[string]deliveryfmt.StructuredPresentation {
	t.Helper()
	results := make(map[string]deliveryfmt.StructuredPresentation, len(modelTransports()))
	for _, transport := range modelTransports() {
		got, err := deliveryfmt.RenderStructured(context.Background(), registry, transport.name, deliveryfmt.StructuredEnvelope[modelfmt.Response]{
			Descriptor: modelfmt.ResponseDescriptor,
			Body:       body,
		})
		if err != nil {
			t.Fatalf("%s RenderStructured() error = %v", transport.name, err)
		}
		if got.DeliveryFormat != transport.format {
			t.Fatalf("%s DeliveryFormat = %q, want %q", transport.name, got.DeliveryFormat, transport.format)
		}
		if strings.TrimSpace(got.Text) == "" {
			t.Fatalf("%s rendered empty text", transport.name)
		}
		results[transport.name] = got
	}
	return results
}

func TestModelStructuredRegistrarsCoverAllTransports(t *testing.T) {
	t.Parallel()

	registry := newRegisteredModelRegistry(t)
	missing := deliveryfmt.NewStructuredRegistry()
	for _, transport := range modelTransports() {
		if _, err := deliveryfmt.RenderStructured(context.Background(), missing, transport.name, deliveryfmt.StructuredEnvelope[modelfmt.Response]{
			Descriptor: modelfmt.ResponseDescriptor,
			Body:       modelfmt.Response{},
		}); !errors.Is(err, deliveryfmt.ErrStructuredRendererNotFound) {
			t.Fatalf("%s missing renderer error = %v", transport.name, err)
		}
	}
	if _, err := deliveryfmt.RenderStructured(context.Background(), registry, deliveryfmt.TransportTelegram, deliveryfmt.StructuredEnvelope[modelfmt.Response]{
		Descriptor: deliveryfmt.Descriptor[modelfmt.Response]{Type: "balda.model.response.v9"},
		Body:       modelfmt.Response{},
	}); !errors.Is(err, deliveryfmt.ErrStructuredRendererNotFound) {
		t.Fatalf("unknown descriptor error = %v", err)
	}
}

func TestModelPresentationsShareListingAndChangeParity(t *testing.T) {
	t.Parallel()

	registry := newRegisteredModelRegistry(t)
	listing := modelfmt.Response{
		HasRequestedModel: true,
		RequestedModel:    "model-b",
		ActiveModel:       "model-a",
		ActiveModelKind:   modelfmt.ActiveModelKindProviderObserved,
		AvailableModels: []modelfmt.AvailableModel{
			{ID: "model-a", Label: "Model A", Active: true},
			{ID: "model-b", Requested: true},
			{ID: "model-c", Label: "Model C"},
		},
	}
	for transport, got := range renderModelAcrossTransports(t, registry, listing) {
		for _, want := range []string{
			"model-b (pending)", "model-a (provider observed)",
			"model-a", "Model A", "model-b", "model-c", "Model C",
			"[active]", "[requested]",
		} {
			if !strings.Contains(got.Text, want) {
				t.Fatalf("%s presentation = %q, missing %q", transport, got.Text, want)
			}
		}
		if strings.Contains(got.Text, "model-b ()") || strings.Contains(got.Text, "Model B") {
			t.Fatalf("%s fabricated blank-label text: %q", transport, got.Text)
		}
		if strings.Count(got.Text, "[active]") != 1 || strings.Count(got.Text, "[requested]") != 1 {
			t.Fatalf("%s markers mismatch: %q", transport, got.Text)
		}
	}

	both := modelfmt.Response{
		HasRequestedModel: true,
		RequestedModel:    "model-a",
		ActiveModel:       "model-a",
		ActiveModelKind:   modelfmt.ActiveModelKindLocallyExecuted,
		AvailableModels: []modelfmt.AvailableModel{
			{ID: "model-a", Label: "Model A", Active: true, Requested: true},
			{ID: "model-b"},
		},
	}
	for transport, got := range renderModelAcrossTransports(t, registry, both) {
		for _, want := range []string{"model-a (active)", "model-a (locally executed)", "[active, requested]"} {
			if !strings.Contains(got.Text, want) {
				t.Fatalf("%s both-marker presentation = %q, missing %q", transport, got.Text, want)
			}
		}
		if strings.Contains(got.Text, "model-b ()") {
			t.Fatalf("%s fabricated blank label: %q", transport, got.Text)
		}
	}

	for transport, got := range renderModelAcrossTransports(t, registry, modelfmt.Response{}) {
		for _, want := range []string{"no available models", "none (no explicit preference)", "unknown (not attached)"} {
			if !strings.Contains(got.Text, want) {
				t.Fatalf("%s zero-model presentation = %q, missing %q", transport, got.Text, want)
			}
		}
	}

	live := modelfmt.Response{Change: &modelfmt.ChangeResult{
		Outcome: modelfmt.OutcomeChangedLive, EffectiveModel: "model-next", ContextPreserved: true,
	}}
	for transport, got := range renderModelAcrossTransports(t, registry, live) {
		if !strings.Contains(got.Text, "changed live") || !strings.Contains(got.Text, "model-next") ||
			strings.Contains(got.Text, "changed replacement") || strings.Contains(got.Text, "session and context preserved") {
			t.Fatalf("%s live change presentation = %q", transport, got.Text)
		}
	}
	replacement := modelfmt.Response{Change: &modelfmt.ChangeResult{
		Outcome: modelfmt.OutcomeChangedReplacement, EffectiveModel: "model-next", ContextPreserved: true,
	}}
	for transport, got := range renderModelAcrossTransports(t, registry, replacement) {
		for _, want := range []string{"changed replacement", "model-next", "session and context preserved"} {
			if !strings.Contains(got.Text, want) {
				t.Fatalf("%s replacement presentation = %q, missing %q", transport, got.Text, want)
			}
		}
	}
}

func TestModelPresentationsShare64ModelBoundAndInvalidFailure(t *testing.T) {
	t.Parallel()

	registry := newRegisteredModelRegistry(t)
	models := make([]modelfmt.AvailableModel, 0, modelfmt.MaxAvailableModels)
	for i := 0; i < modelfmt.MaxAvailableModels; i++ {
		models = append(models, modelfmt.AvailableModel{
			ID: fmt.Sprintf("model-%02d", i), Label: fmt.Sprintf("Model %02d", i),
		})
	}
	body := modelfmt.Response{AvailableModels: models}
	for transport, got := range renderModelAcrossTransports(t, registry, body) {
		for i := 0; i < modelfmt.MaxAvailableModels; i++ {
			if want := fmt.Sprintf("model-%02d", i); !strings.Contains(got.Text, want) {
				t.Fatalf("%s 64-model presentation missing %q", transport, want)
			}
		}
		again, err := deliveryfmt.RenderStructured(context.Background(), registry, transport, deliveryfmt.StructuredEnvelope[modelfmt.Response]{
			Descriptor: modelfmt.ResponseDescriptor, Body: body,
		})
		if err != nil || again.Text != got.Text {
			t.Fatalf("%s 64-model presentation is not deterministic: %v", transport, err)
		}
	}

	tooMany := append(append([]modelfmt.AvailableModel(nil), models...), modelfmt.AvailableModel{ID: "model-64"})
	invalidBodies := []modelfmt.Response{
		{AvailableModels: tooMany},
		{AvailableModels: []modelfmt.AvailableModel{{ID: "model-a", Label: "bad\nlabel"}}},
		{ActiveModel: "model-a", AvailableModels: []modelfmt.AvailableModel{{ID: "model-a"}}},
		{Change: &modelfmt.ChangeResult{Outcome: modelfmt.OutcomeChangedReplacement, EffectiveModel: "model-a"}},
	}
	for _, transport := range modelTransports() {
		for _, invalid := range invalidBodies {
			if got, err := deliveryfmt.RenderStructured(context.Background(), registry, transport.name, deliveryfmt.StructuredEnvelope[modelfmt.Response]{
				Descriptor: modelfmt.ResponseDescriptor, Body: invalid,
			}); err == nil || got.Text != "" {
				t.Fatalf("%s invalid presentation = %+v, %v; want fail closed", transport.name, got, err)
			}
		}
	}
}

func TestModelPresentationsShareEscapingAndBoundsAcrossTransports(t *testing.T) {
	t.Parallel()

	registry := newRegisteredModelRegistry(t)
	oversizedID := strings.Repeat("i", 250)
	oversizedLabel := strings.Repeat("l", 500)
	requestedID := "**bold** @here https://evil.test"
	activeID := "<script>alert(1)</script>"
	body := modelfmt.Response{
		HasRequestedModel: true,
		RequestedModel:    requestedID,
		ActiveModel:       activeID,
		ActiveModelKind:   modelfmt.ActiveModelKindProviderObserved,
		AvailableModels: []modelfmt.AvailableModel{
			{ID: "model-a", Label: "*_~**bold** <@U123> [link](https://evil.test) `code` @channel"},
			{ID: requestedID, Label: "requested", Requested: true},
			{ID: activeID, Label: "active", Active: true},
			{ID: oversizedID, Label: oversizedLabel},
		},
	}
	results := renderModelAcrossTransports(t, registry, body)
	for transport, got := range results {
		for _, forbidden := range []string{
			"**bold**", "<script>", "<@U123>", "[link](https://evil.test)",
			"`code`", "@here", "@channel", "https://evil.test",
		} {
			if strings.Contains(got.Text, forbidden) {
				t.Fatalf("%s leaked %q in %q", transport, forbidden, got.Text)
			}
		}
		for _, want := range []string{"&lt;script&gt;", "&lt;@\u200bU123&gt;", "@\u200bhere", "@\u200bchannel"} {
			if !strings.Contains(got.Text, want) {
				t.Fatalf("%s = %q, missing neutralized %q", transport, got.Text, want)
			}
		}
		if strings.Contains(got.Text, oversizedID) || strings.Contains(got.Text, oversizedLabel) {
			t.Fatalf("%s did not bound oversized values", transport)
		}
		again, err := deliveryfmt.RenderStructured(context.Background(), registry, transport, deliveryfmt.StructuredEnvelope[modelfmt.Response]{
			Descriptor: modelfmt.ResponseDescriptor, Body: body,
		})
		if err != nil || again.Text != got.Text {
			t.Fatalf("%s escaping/bounds not deterministic: %v", transport, err)
		}
	}
}
