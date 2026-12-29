//go:build unit || (!integration && !e2e)

package modelfmt

import (
	"fmt"
	"strings"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/deliveryfmt"
)

func TestResponseDescriptorCarriesVersionedModelResponse(t *testing.T) {
	t.Parallel()

	env := deliveryfmt.StructuredEnvelope[Response]{
		Descriptor: ResponseDescriptor,
		Body: Response{
			HasRequestedModel: true,
			RequestedModel:    "model-b",
			ActiveModel:       "model-a",
			ActiveModelKind:   ActiveModelKindProviderObserved,
			AvailableModels: []AvailableModel{
				{ID: "model-a", Label: "Model A", Active: true},
				{ID: "model-b", Label: "Model B", Requested: true},
			},
		},
	}
	if got, want := env.Type(), deliveryfmt.MessageType("balda.model.response.v1"); got != want {
		t.Fatalf("Type() = %q, want %q", got, want)
	}
	if err := Validate(env.Body); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
}

func TestValidateListingAcceptsValidBodies(t *testing.T) {
	t.Parallel()

	models64 := make([]AvailableModel, 0, MaxAvailableModels)
	for i := 0; i < MaxAvailableModels; i++ {
		models64 = append(models64, AvailableModel{ID: fmt.Sprintf("model-%02d", i), Label: fmt.Sprintf("Model %02d", i)})
	}
	tests := []struct {
		name string
		body Response
	}{
		{name: "zero models", body: Response{}},
		{name: "zero models with requested and active absent", body: Response{HasRequestedModel: true, RequestedModel: "pending-model"}},
		{name: "64 models", body: Response{AvailableModels: models64}},
		{name: "blank label preserved", body: Response{AvailableModels: []AvailableModel{{ID: "model-a"}}}},
		{name: "provider observed active", body: Response{
			HasRequestedModel: true, RequestedModel: "model-b",
			ActiveModel: "model-a", ActiveModelKind: ActiveModelKindProviderObserved,
			AvailableModels: []AvailableModel{
				{ID: "model-a", Label: "Model A", Active: true},
				{ID: "model-b", Label: "Model B", Requested: true},
			},
		}},
		{name: "locally executed active with both markers", body: Response{
			HasRequestedModel: true, RequestedModel: "model-a",
			ActiveModel: "model-a", ActiveModelKind: ActiveModelKindLocallyExecuted,
			AvailableModels: []AvailableModel{
				{ID: "model-a", Active: true, Requested: true},
				{ID: "model-b"},
			},
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			if err := Validate(test.body); err != nil {
				t.Fatalf("Validate() error = %v", err)
			}
		})
	}
}

func TestValidateListingRejectsInvalidBodies(t *testing.T) {
	t.Parallel()

	tooMany := make([]AvailableModel, 0, MaxAvailableModels+1)
	for i := 0; i <= MaxAvailableModels; i++ {
		tooMany = append(tooMany, AvailableModel{ID: fmt.Sprintf("model-%02d", i)})
	}
	tests := []struct {
		name string
		body Response
	}{
		{name: "over 64 models", body: Response{AvailableModels: tooMany}},
		{name: "blank id", body: Response{AvailableModels: []AvailableModel{{ID: " "}}}},
		{name: "untrimmed id", body: Response{AvailableModels: []AvailableModel{{ID: " model-a "}}}},
		{name: "control in id", body: Response{AvailableModels: []AvailableModel{{ID: "model\na"}}}},
		{name: "oversized id", body: Response{AvailableModels: []AvailableModel{{ID: strings.Repeat("x", MaxModelIDBytes+1)}}}},
		{name: "duplicate id", body: Response{AvailableModels: []AvailableModel{{ID: "model-a"}, {ID: "model-a"}}}},
		{name: "control in label", body: Response{AvailableModels: []AvailableModel{{ID: "model-a", Label: "label\tbad"}}}},
		{name: "untrimmed label", body: Response{AvailableModels: []AvailableModel{{ID: "model-a", Label: " label "}}}},
		{name: "oversized label", body: Response{AvailableModels: []AvailableModel{{ID: "model-a", Label: strings.Repeat("x", MaxModelLabelBytes+1)}}}},
		{name: "invalid utf8 label", body: Response{AvailableModels: []AvailableModel{{ID: "model-a", Label: string([]byte{0xff})}}}},
		{name: "requested without flag", body: Response{RequestedModel: "model-a", AvailableModels: []AvailableModel{{ID: "model-a"}}}},
		{name: "flag without requested", body: Response{HasRequestedModel: true}},
		{name: "invalid active kind", body: Response{
			ActiveModel: "model-a", ActiveModelKind: "future",
			AvailableModels: []AvailableModel{{ID: "model-a"}},
		}},
		{name: "active model without kind", body: Response{
			ActiveModel:     "model-a",
			AvailableModels: []AvailableModel{{ID: "model-a"}},
		}},
		{name: "active kind without model", body: Response{
			ActiveModelKind: ActiveModelKindProviderObserved,
			AvailableModels: []AvailableModel{{ID: "model-a"}},
		}},
		{name: "active model not listed", body: Response{
			ActiveModel: "model-a", ActiveModelKind: ActiveModelKindProviderObserved,
			AvailableModels: []AvailableModel{{ID: "model-b"}},
		}},
		{name: "active marker missing", body: Response{
			ActiveModel: "model-a", ActiveModelKind: ActiveModelKindLocallyExecuted,
			AvailableModels: []AvailableModel{{ID: "model-a"}},
		}},
		{name: "active marker on wrong id", body: Response{
			ActiveModel: "model-a", ActiveModelKind: ActiveModelKindProviderObserved,
			AvailableModels: []AvailableModel{{ID: "model-a", Active: true}, {ID: "model-b", Active: true}},
		}},
		{name: "case insensitive marker not accepted", body: Response{
			ActiveModel: "model-a", ActiveModelKind: ActiveModelKindProviderObserved,
			AvailableModels: []AvailableModel{{ID: "model-a", Active: true}, {ID: "Model-A", Active: true}},
		}},
		{name: "requested marker missing", body: Response{
			HasRequestedModel: true, RequestedModel: "model-b",
			AvailableModels: []AvailableModel{{ID: "model-b"}},
		}},
		{name: "requested marker without requested model", body: Response{
			AvailableModels: []AvailableModel{{ID: "model-a", Requested: true}},
		}},
		{name: "requested marker on wrong id", body: Response{
			HasRequestedModel: true, RequestedModel: "model-a",
			AvailableModels: []AvailableModel{{ID: "model-a", Requested: true}, {ID: "model-b", Requested: true}},
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			if err := Validate(test.body); err == nil {
				t.Fatalf("Validate() succeeded for %+v", test.body)
			}
		})
	}
}

func TestValidateChangeMode(t *testing.T) {
	t.Parallel()

	valid := []struct {
		name   string
		change ChangeResult
	}{
		{name: "live", change: ChangeResult{Outcome: OutcomeChangedLive, EffectiveModel: "model-a", ContextPreserved: true}},
		{name: "replacement", change: ChangeResult{Outcome: OutcomeChangedReplacement, EffectiveModel: "model-b", ContextPreserved: true}},
	}
	for _, test := range valid {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			if err := Validate(Response{Change: &test.change}); err != nil {
				t.Fatalf("Validate() error = %v", err)
			}
		})
	}

	invalid := []struct {
		name string
		body Response
	}{
		{name: "invalid outcome", body: Response{Change: &ChangeResult{Outcome: "unknown", EffectiveModel: "model-a"}}},
		{name: "blank effective", body: Response{Change: &ChangeResult{Outcome: OutcomeChangedLive, EffectiveModel: " "}}},
		{name: "control in effective", body: Response{Change: &ChangeResult{Outcome: OutcomeChangedLive, EffectiveModel: "model\na"}}},
		{name: "replacement without context preserved", body: Response{Change: &ChangeResult{Outcome: OutcomeChangedReplacement, EffectiveModel: "model-a"}}},
		{name: "listing fields in change mode", body: Response{
			RequestedModel: "model-a", Change: &ChangeResult{Outcome: OutcomeChangedLive, EffectiveModel: "model-a"},
		}},
		{name: "available models in change mode", body: Response{
			AvailableModels: []AvailableModel{{ID: "model-a"}},
			Change:          &ChangeResult{Outcome: OutcomeChangedLive, EffectiveModel: "model-a"},
		}},
	}
	for _, test := range invalid {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			if err := Validate(test.body); err == nil {
				t.Fatalf("Validate() succeeded for %+v", test.body)
			}
		})
	}
}

func TestModelForSemantics(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		body      Response
		requested string
		active    string
	}{
		{name: "no requested or active", body: Response{}, requested: "none (no explicit preference)", active: "unknown (not attached)"},
		{name: "requested pending", body: Response{HasRequestedModel: true, RequestedModel: "model-b"}, requested: "model-b (pending)", active: "unknown (not attached)"},
		{name: "requested active", body: Response{HasRequestedModel: true, RequestedModel: "model-a", ActiveModel: "model-a", ActiveModelKind: ActiveModelKindProviderObserved}, requested: "model-a (active)", active: "model-a (provider observed)"},
		{name: "locally executed active", body: Response{ActiveModel: "model-a", ActiveModelKind: ActiveModelKindLocallyExecuted}, requested: "none (no explicit preference)", active: "model-a (locally executed)"},
		{name: "unknown evidence kind fails closed", body: Response{ActiveModel: "model-a", ActiveModelKind: "future"}, requested: "none (no explicit preference)", active: "unknown (not attached)"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			model := ModelFor(test.body)
			if model.Requested != test.requested || model.Active != test.active {
				t.Fatalf("ModelFor() requested=%q active=%q, want requested=%q active=%q", model.Requested, model.Active, test.requested, test.active)
			}
		})
	}

	listing := ModelFor(Response{
		HasRequestedModel: true, RequestedModel: "model-b",
		ActiveModel: "model-a", ActiveModelKind: ActiveModelKindProviderObserved,
		AvailableModels: []AvailableModel{
			{ID: "model-a", Label: "Model A", Active: true},
			{ID: "model-b", Requested: true},
			{ID: "model-c", Label: "Model C", Active: true, Requested: true},
		},
	})
	if len(listing.Available) != 3 {
		t.Fatalf("Available len = %d, want 3", len(listing.Available))
	}
	if got, want := strings.Join(listing.Available[0].Markers, ","), "active"; got != want {
		t.Fatalf("first markers = %q, want %q", got, want)
	}
	if got, want := listing.Available[1].Label, ""; got != want {
		t.Fatalf("blank label = %q, want empty", got)
	}
	if got, want := strings.Join(listing.Available[1].Markers, ","), "requested"; got != want {
		t.Fatalf("second markers = %q, want %q", got, want)
	}
	if got, want := strings.Join(listing.Available[2].Markers, ","), "active,requested"; got != want {
		t.Fatalf("third markers = %q, want %q", got, want)
	}

	live := ModelFor(Response{Change: &ChangeResult{Outcome: OutcomeChangedLive, EffectiveModel: "model-a", ContextPreserved: true}})
	if live.Change == nil || live.Change.OutcomeLabel != "changed live" || live.Change.EffectiveModel != "model-a" || live.Change.ContextNote != "" {
		t.Fatalf("live change = %+v", live.Change)
	}
	replacement := ModelFor(Response{Change: &ChangeResult{Outcome: OutcomeChangedReplacement, EffectiveModel: "model-b", ContextPreserved: true}})
	if replacement.Change == nil || replacement.Change.OutcomeLabel != "changed replacement" ||
		replacement.Change.ContextNote != "session and context preserved" {
		t.Fatalf("replacement change = %+v", replacement.Change)
	}
}
