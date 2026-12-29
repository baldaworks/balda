//go:build unit || (!integration && !e2e)

package presentation

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/baldaworks/balda/core/internal/apps/balda/modelfmt"
)

func TestRenderModelListingSemantics(t *testing.T) {
	t.Parallel()

	body := modelfmt.Response{
		HasRequestedModel: true,
		RequestedModel:    "model-b",
		ActiveModel:       "model-a",
		ActiveModelKind:   modelfmt.ActiveModelKindProviderObserved,
		AvailableModels: []modelfmt.AvailableModel{
			{ID: "model-a", Label: "Model A", Active: true},
			{ID: "model-b", Label: "Model B", Requested: true},
			{ID: "model-c", Label: "Model C"},
		},
	}
	text, err := RenderModel(body)
	if err != nil {
		t.Fatalf("RenderModel() error = %v", err)
	}
	for _, want := range []string{
		"model-b (pending)", "model-a (provider observed)",
		"Available models", "Model A", "active", "requested", "Model C",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("RenderModel() = %q, missing %q", text, want)
		}
	}
	// model-a is active only, model-b requested only, model-c neither.
	lines := strings.Split(text, "\n")
	var lineA, lineB, lineC string
	for _, line := range lines {
		switch {
		case strings.Contains(line, "model-a ("):
			lineA = line
		case strings.Contains(line, "model-b ("):
			lineB = line
		case strings.Contains(line, "model-c ("):
			lineC = line
		}
	}
	if !strings.Contains(lineA, "active") || strings.Contains(lineA, "requested") {
		t.Fatalf("active-only entry = %q", lineA)
	}
	if strings.Contains(lineB, "active") || !strings.Contains(lineB, "requested") {
		t.Fatalf("requested-only entry = %q", lineB)
	}
	if strings.Contains(lineC, "active") || strings.Contains(lineC, "requested") {
		t.Fatalf("plain entry = %q", lineC)
	}
}

func TestRenderModelRequestedActiveStateAndBothMarkers(t *testing.T) {
	t.Parallel()

	body := modelfmt.Response{
		HasRequestedModel: true,
		RequestedModel:    "model-a",
		ActiveModel:       "model-a",
		ActiveModelKind:   modelfmt.ActiveModelKindLocallyExecuted,
		AvailableModels: []modelfmt.AvailableModel{
			{ID: "model-a", Label: "Model A", Active: true, Requested: true},
			{ID: "model-b"},
		},
	}
	text, err := RenderModel(body)
	if err != nil {
		t.Fatalf("RenderModel() error = %v", err)
	}
	for _, want := range []string{"model-a (active)", "model-a (locally executed)", "Model A", "[active, requested]"} {
		if !strings.Contains(text, want) {
			t.Fatalf("RenderModel() = %q, missing %q", text, want)
		}
	}
	if strings.Contains(text, "model-b ()") {
		t.Fatalf("blank label fabricated label: %q", text)
	}
}

func TestRenderModelZeroAnd64Models(t *testing.T) {
	t.Parallel()

	zero, err := RenderModel(modelfmt.Response{})
	if err != nil {
		t.Fatalf("zero RenderModel() error = %v", err)
	}
	if !strings.Contains(zero, "no available models") || !strings.Contains(zero, "none (no explicit preference)") || !strings.Contains(zero, "unknown (not attached)") {
		t.Fatalf("zero presentation = %q", zero)
	}

	models := make([]modelfmt.AvailableModel, 0, modelfmt.MaxAvailableModels)
	for i := 0; i < modelfmt.MaxAvailableModels; i++ {
		models = append(models, modelfmt.AvailableModel{ID: fmt.Sprintf("model-%02d", i), Label: fmt.Sprintf("Model %02d", i)})
	}
	text, err := RenderModel(modelfmt.Response{AvailableModels: models})
	if err != nil {
		t.Fatalf("64 RenderModel() error = %v", err)
	}
	for i := 0; i < modelfmt.MaxAvailableModels; i++ {
		want := fmt.Sprintf("model-%02d", i)
		if !strings.Contains(text, want) {
			t.Fatalf("64 presentation missing %q", want)
		}
	}
	if utf8.RuneCountInString(text) > maxModelOutputRunes {
		t.Fatalf("64 presentation length = %d, bound %d", utf8.RuneCountInString(text), maxModelOutputRunes)
	}
}

func TestRenderModelChangeOutcomes(t *testing.T) {
	t.Parallel()

	live, err := RenderModel(modelfmt.Response{Change: &modelfmt.ChangeResult{
		Outcome: modelfmt.OutcomeChangedLive, EffectiveModel: "model-next", ContextPreserved: true,
	}})
	if err != nil {
		t.Fatalf("live RenderModel() error = %v", err)
	}
	if !strings.Contains(live, "changed live") || !strings.Contains(live, "model-next") || strings.Contains(live, "replacement") {
		t.Fatalf("live presentation = %q", live)
	}
	replacement, err := RenderModel(modelfmt.Response{Change: &modelfmt.ChangeResult{
		Outcome: modelfmt.OutcomeChangedReplacement, EffectiveModel: "model-next", ContextPreserved: true,
	}})
	if err != nil {
		t.Fatalf("replacement RenderModel() error = %v", err)
	}
	if !strings.Contains(replacement, "changed replacement") || !strings.Contains(replacement, "model-next") ||
		!strings.Contains(replacement, "session and context preserved") {
		t.Fatalf("replacement presentation = %q", replacement)
	}
}

func TestRenderModelEscapesAdversarialValuesAndBounds(t *testing.T) {
	t.Parallel()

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
			{ID: "model-a", Label: "**bold** <@U123> [link](https://evil.test) `code` @channel"},
			{ID: requestedID, Label: "requested", Requested: true},
			{ID: activeID, Label: "active", Active: true},
			{ID: oversizedID, Label: oversizedLabel},
		},
	}
	text, err := RenderModel(body)
	if err != nil {
		t.Fatalf("RenderModel() error = %v", err)
	}
	for _, forbidden := range []string{"**bold**", "<script>", "<@U123>", "`code`", "@here", "@channel", "https://evil.test"} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("RenderModel() leaked %q in %q", forbidden, text)
		}
	}
	for _, want := range []string{"&lt;script&gt;", "&lt;@\u200bU123&gt;", "@\u200bhere", "@\u200bchannel"} {
		if !strings.Contains(text, want) {
			t.Fatalf("RenderModel() = %q, missing neutralized %q", text, want)
		}
	}
	if strings.Contains(text, oversizedID) || strings.Contains(text, oversizedLabel) {
		t.Fatal("oversized values were not bounded")
	}
	second, err := RenderModel(body)
	if err != nil {
		t.Fatal(err)
	}
	if text != second {
		t.Fatal("bounded output is not deterministic")
	}
	if count := strings.Count(text, "\n  - "); count != len(body.AvailableModels) {
		t.Fatalf("entry count = %d, want %d in %q", count, len(body.AvailableModels), text)
	}
}

func TestRenderModelRejectsInvalidResponses(t *testing.T) {
	t.Parallel()

	tooMany := make([]modelfmt.AvailableModel, 0, modelfmt.MaxAvailableModels+1)
	for i := 0; i <= modelfmt.MaxAvailableModels; i++ {
		tooMany = append(tooMany, modelfmt.AvailableModel{ID: fmt.Sprintf("model-%02d", i)})
	}
	for _, body := range []modelfmt.Response{
		{AvailableModels: tooMany},
		{AvailableModels: []modelfmt.AvailableModel{{ID: "model-a", Label: "bad\nlabel"}}},
		{ActiveModel: "model-a", AvailableModels: []modelfmt.AvailableModel{{ID: "model-a"}}},
		{Change: &modelfmt.ChangeResult{Outcome: modelfmt.OutcomeChangedReplacement, EffectiveModel: "model-a"}},
	} {
		if text, err := RenderModel(body); err == nil || text != "" {
			t.Fatalf("RenderModel(%+v) = %q, %v; want fail closed", body, text, err)
		}
	}
}

func TestRenderModelUsesTelegramRichCharacterLimitForMultibyteText(t *testing.T) {
	t.Parallel()

	idPrefix := "m"
	label := strings.Repeat("😎", 96)
	models := make([]modelfmt.AvailableModel, 0, modelfmt.MaxAvailableModels)
	for i := 0; i < modelfmt.MaxAvailableModels; i++ {
		id := fmt.Sprintf("%s%02d", idPrefix, i) + strings.Repeat("😀", 61)
		models = append(models, modelfmt.AvailableModel{ID: id, Label: label})
	}
	text, err := RenderModel(modelfmt.Response{AvailableModels: models})
	if err != nil {
		t.Fatalf("RenderModel() error = %v", err)
	}
	id := models[len(models)-1].ID
	if utf8.RuneCountInString(text) > maxModelOutputRunes {
		t.Fatalf("runes = %d, bound = %d", utf8.RuneCountInString(text), maxModelOutputRunes)
	}
	if len(text) <= maxModelOutputRunes {
		t.Fatalf("bytes = %d, want > %d to exercise the character-based Telegram bound", len(text), maxModelOutputRunes)
	}
	if !strings.Contains(text, id+" ("+label+")") {
		t.Fatal("valid multibyte entry was truncated despite fitting the Telegram character bound")
	}
}
