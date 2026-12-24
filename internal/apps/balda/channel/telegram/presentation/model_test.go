package presentation

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/baldaworks/balda/internal/apps/balda/modelfmt"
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
		"Available models", "model-a", "Model A", "active", "requested", "Model C",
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
	for _, want := range []string{"model-a (active)", "model-a (locally executed)", "model-a", "Model A", "[active, requested]"} {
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
	for _, forbidden := range []string{"**bold**", "<script>", "<@U123>", "[link](https://evil.test)", "`code`", "@here", "@channel", "https://evil.test"} {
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
	first, err := RenderModel(body)
	if err != nil {
		t.Fatal(err)
	}
	second, err := RenderModel(body)
	if err != nil {
		t.Fatal(err)
	}
	if first != second {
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

func TestRenderModel64EntryMaxLengthAndAdversarialBounds(t *testing.T) {
	t.Parallel()

	pattern := "&<>_*[]~`#+=|@://www."
	truncateRunes := func(value string, limit int) string {
		runes := []rune(value)
		if len(runes) > limit {
			return string(runes[:limit])
		}
		return value
	}
	fill := func(prefix string, fillChar string, total int) string {
		prefixRunes := []rune(prefix)
		if len(prefixRunes) >= total {
			return string(prefixRunes[:total])
		}
		return prefix + strings.Repeat(fillChar, total-len(prefixRunes))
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
	buildModels := func(idLen, labelLen int, fillChar string, adversarial bool) []modelfmt.AvailableModel {
		models := make([]modelfmt.AvailableModel, 0, modelfmt.MaxAvailableModels)
		for i := 0; i < modelfmt.MaxAvailableModels; i++ {
			prefix := fmt.Sprintf("m%02d-", i)
			id := fill(prefix, fillChar, idLen)
			if adversarial {
				id = truncateRunes(prefix+strings.Repeat(pattern, 20), idLen)
			}
			label := fill(fmt.Sprintf("l%02d-", i), fillChar, labelLen)
			if adversarial {
				label = truncateRunes(fmt.Sprintf("l%02d-", i)+strings.Repeat(pattern, 20), labelLen)
			}
			models = append(models, modelfmt.AvailableModel{ID: id, Label: label})
		}
		return models
	}

	cases := []struct {
		name              string
		body              func() modelfmt.Response
		blankLabels       bool
		bothMarkers       bool
		adversarial       bool
		requested, active int
	}{
		{
			name: "30-char ids and labels", requested: 10, active: 20,
			body: func() modelfmt.Response {
				return marked(buildModels(30, 30, "a", false), 10, 20)
			},
		},
		{
			name: "runtime max ids and labels", requested: 0, active: 63,
			body: func() modelfmt.Response {
				return marked(buildModels(modelfmt.MaxModelIDBytes, modelfmt.MaxModelLabelBytes, "b", false), 0, 63)
			},
		},
		{
			name: "64-rune id and 96-rune label caps", requested: 1, active: 2,
			body: func() modelfmt.Response {
				return marked(buildModels(64, 96, "c", false), 1, 2)
			},
		},
		{
			name: "adversarial escaping entries", requested: 5, active: 6, adversarial: true,
			body: func() modelfmt.Response {
				return marked(buildModels(64, 96, "d", true), 5, 6)
			},
		},
		{
			name: "adversarial both markers", requested: 0, active: 0, bothMarkers: true, adversarial: true,
			body: func() modelfmt.Response {
				return marked(buildModels(64, 96, "e", true), 0, 0)
			},
		},
		{
			name: "blank labels", requested: 7, active: 8, blankLabels: true,
			body: func() modelfmt.Response {
				models := buildModels(64, 0, "f", false)
				for i := range models {
					models[i].Label = ""
				}
				return marked(models, 7, 8)
			},
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			body := test.body()
			text, err := RenderModel(body)
			if err != nil {
				t.Fatalf("RenderModel() error = %v", err)
			}
			if utf8.RuneCountInString(text) > maxModelOutputRunes {
				t.Fatalf("runes=%d, bound=%d", utf8.RuneCountInString(text), maxModelOutputRunes)
			}
			lines := strings.Split(text, "\n")
			if len(lines) != 4+len(body.AvailableModels) {
				t.Fatalf("line count = %d, want %d", len(lines), 4+len(body.AvailableModels))
			}
			for index, line := range lines[4:] {
				if !strings.HasPrefix(line, "  - ") || strings.TrimSpace(strings.TrimPrefix(line, "  - ")) == "" {
					t.Fatalf("entry line %d = %q", index, line)
				}
				if test.blankLabels {
					if strings.Contains(line, " (") || strings.Contains(line, "()") {
						t.Fatalf("blank-label entry rendered label: %q", line)
					}
				} else if !strings.Contains(line, " (") || strings.Contains(line, " ()") {
					t.Fatalf("labeled entry missing bounded label: %q", line)
				}
			}
			if test.bothMarkers {
				if strings.Count(text, "[active, requested]") != 1 ||
					strings.Contains(text, "[active]") || strings.Contains(text, "[requested]") {
					t.Fatalf("both-marker output = %q", text)
				}
			} else if strings.Count(text, "[active]") != 1 || strings.Count(text, "[requested]") != 1 {
				t.Fatalf("marker counts active=%d requested=%d in %q",
					strings.Count(text, "[active]"), strings.Count(text, "[requested]"), text)
			}
			if test.adversarial {
				for _, forbidden := range []string{"<", ">", pattern, "@://www."} {
					if strings.Contains(text, forbidden) {
						t.Fatalf("RenderModel() leaked %q in %q", forbidden, text)
					}
				}
			}
			again, err := RenderModel(body)
			if err != nil || again != text {
				t.Fatalf("RenderModel() not deterministic: %v", err)
			}
		})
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
