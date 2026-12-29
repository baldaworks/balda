//go:build unit || (!integration && !e2e)

package deliveryfx_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/baldaworks/balda/core/internal/apps/balda/channel/mattermost/mattermostfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/channel/slackagent/slackagentfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/channel/telegram/telegramfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/channel/zulip/zulipfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliveryfmt"
	"github.com/baldaworks/balda/core/internal/apps/balda/modelfmt"
)

type modelTransport struct {
	name      string
	format    deliveryfmt.DeliveryFormat
	maxOutput int
	register  func(*deliveryfmt.StructuredRegistry) error
}

func modelTransports() []modelTransport {
	return []modelTransport{
		{name: deliveryfmt.TransportTelegram, format: deliveryfmt.DeliveryFormatRichMarkdown, maxOutput: 32768, register: telegramfx.NewModelStructuredRegistrar()},
		{name: deliveryfmt.TransportSlackAgent, format: deliveryfmt.DeliveryFormatMrkdwn, maxOutput: 12000, register: slackagentfx.NewModelStructuredRegistrar()},
		{name: deliveryfmt.TransportMattermost, format: deliveryfmt.DeliveryFormatMarkdown, maxOutput: 12000, register: mattermostfx.NewModelStructuredRegistrar()},
		{name: deliveryfmt.TransportZulip, format: deliveryfmt.DeliveryFormatMarkdown, maxOutput: 10000, register: zulipfx.NewModelStructuredRegistrar()},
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
		if utf8.RuneCountInString(got.Text) > transport.maxOutput {
			t.Fatalf("%s text runes=%d exceeds bound %d",
				transport.name, utf8.RuneCountInString(got.Text), transport.maxOutput)
		}
		if transport.name != deliveryfmt.TransportTelegram && len(got.Text) > transport.maxOutput {
			t.Fatalf("%s text bytes=%d exceeds bound %d", transport.name, len(got.Text), transport.maxOutput)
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
			"Model A", "model-c", "Model C",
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
			"**bold**", "<script>", "<@U123>",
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

func TestModelPresentationsShare64EntryMaxLengthAndAdversarialBounds(t *testing.T) {
	t.Parallel()

	registry := newRegisteredModelRegistry(t)
	pattern := "&<>_*[]~`#+=|@://www."
	truncate := func(value string, limit int) string {
		runes := []rune(value)
		if len(runes) > limit {
			return string(runes[:limit])
		}
		return value
	}
	fill := func(prefix, char string, total int) string {
		prefixRunes := []rune(prefix)
		if len(prefixRunes) >= total {
			return string(prefixRunes[:total])
		}
		return prefix + strings.Repeat(char, total-len(prefixRunes))
	}
	marked := func(models []modelfmt.AvailableModel, requested, active int) modelfmt.Response {
		body := modelfmt.Response{AvailableModels: models}
		if requested >= 0 {
			body.HasRequestedModel = true
			body.RequestedModel = models[requested].ID
			models[requested].Requested = true
		}
		if active >= 0 {
			body.ActiveModel = models[active].ID
			body.ActiveModelKind = modelfmt.ActiveModelKindProviderObserved
			models[active].Active = true
		}
		return body
	}
	build := func(idLen, labelLen int, char string, adversarial, blank bool) []modelfmt.AvailableModel {
		models := make([]modelfmt.AvailableModel, 0, modelfmt.MaxAvailableModels)
		for i := 0; i < modelfmt.MaxAvailableModels; i++ {
			prefix := fmt.Sprintf("m%02d-", i)
			id := fill(prefix, char, idLen)
			label := ""
			if !blank {
				label = fill(fmt.Sprintf("l%02d-", i), char, labelLen)
			}
			if adversarial {
				id = truncate(prefix+strings.Repeat(pattern, 20), idLen)
				if !blank {
					label = truncate(fmt.Sprintf("l%02d-", i)+strings.Repeat(pattern, 20), labelLen)
				}
			}
			models = append(models, modelfmt.AvailableModel{ID: id, Label: label})
		}
		return models
	}
	cases := []struct {
		name        string
		body        func() modelfmt.Response
		blank       bool
		both        bool
		adversarial bool
		requested   int
		active      int
	}{
		{name: "30-char ids and labels", requested: 10, active: 20, body: func() modelfmt.Response {
			return marked(build(30, 30, "a", false, false), 10, 20)
		}},
		{name: "runtime max ids and labels", requested: 0, active: 63, body: func() modelfmt.Response {
			return marked(build(modelfmt.MaxModelIDBytes, modelfmt.MaxModelLabelBytes, "b", false, false), 0, 63)
		}},
		{name: "64-rune id and 96-rune label caps", requested: 1, active: 2, body: func() modelfmt.Response {
			return marked(build(64, 96, "c", false, false), 1, 2)
		}},
		{name: "adversarial escaping entries", requested: 5, active: 6, adversarial: true, body: func() modelfmt.Response {
			return marked(build(64, 96, "d", true, false), 5, 6)
		}},
		{name: "adversarial both markers", requested: 0, active: 0, both: true, adversarial: true, body: func() modelfmt.Response {
			return marked(build(64, 96, "e", true, false), 0, 0)
		}},
		{name: "blank labels", requested: 7, active: 8, blank: true, body: func() modelfmt.Response {
			return marked(build(64, 0, "f", false, true), 7, 8)
		}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			body := test.body()
			for transport, got := range renderModelAcrossTransports(t, registry, body) {
				lines := strings.Split(got.Text, "\n")
				if len(lines) != 4+len(body.AvailableModels) {
					t.Fatalf("%s line count = %d, want %d", transport, len(lines), 4+len(body.AvailableModels))
				}
				prefix := "  - "
				if transport == deliveryfmt.TransportSlackAgent {
					prefix = "  • "
				}
				for index, line := range lines[4:] {
					entry, ok := strings.CutPrefix(line, prefix)
					if !ok || !strings.Contains(entry, "m") {
						t.Fatalf("%s entry line %d = %q", transport, index, line)
					}
					if test.blank && (strings.Contains(line, " (") || strings.Contains(line, "()")) {
						t.Fatalf("%s blank-label entry rendered label: %q", transport, line)
					}
					if !test.blank && (!strings.Contains(line, " (") || strings.Contains(line, " ()")) {
						t.Fatalf("%s labeled entry missing bounded label: %q", transport, line)
					}
				}
				if test.both {
					if strings.Count(got.Text, "[active, requested]") != 1 ||
						strings.Contains(got.Text, "[active]") || strings.Contains(got.Text, "[requested]") {
						t.Fatalf("%s both-marker output = %q", transport, got.Text)
					}
				} else if strings.Count(got.Text, "[active]") != 1 || strings.Count(got.Text, "[requested]") != 1 {
					t.Fatalf("%s marker counts active=%d requested=%d",
						transport, strings.Count(got.Text, "[active]"), strings.Count(got.Text, "[requested]"))
				}
				if test.adversarial {
					forbiddenValues := []string{"<", ">", pattern, "@://www."}
					if transport == deliveryfmt.TransportSlackAgent {
						forbiddenValues = append(forbiddenValues, "`")
					}
					for _, forbidden := range forbiddenValues {
						if strings.Contains(got.Text, forbidden) {
							t.Fatalf("%s leaked %q in %q", transport, forbidden, got.Text)
						}
					}
				}
				again, err := deliveryfmt.RenderStructured(context.Background(), registry, transport, deliveryfmt.StructuredEnvelope[modelfmt.Response]{
					Descriptor: modelfmt.ResponseDescriptor, Body: body,
				})
				if err != nil || again.Text != got.Text {
					t.Fatalf("%s 64-entry rendering is not deterministic: %v", transport, err)
				}
			}
		})
	}
}
