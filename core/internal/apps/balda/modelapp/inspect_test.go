//go:build unit || (!integration && !e2e)

package modelapp

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/modelfmt"
	baldasession "github.com/baldaworks/balda/core/internal/apps/balda/session"
)

type modelInspectorFunc func(context.Context, string) (baldasession.ModelInspection, error)

func (f modelInspectorFunc) InspectModel(ctx context.Context, sessionID string) (baldasession.ModelInspection, error) {
	return f(ctx, sessionID)
}

func TestInspectMapsValidatedResponse(t *testing.T) {
	t.Parallel()

	requested := " model-b "
	var gotSessionID string
	service := newService(nil, nil, modelInspectorFunc(func(_ context.Context, sessionID string) (baldasession.ModelInspection, error) {
		gotSessionID = sessionID
		return baldasession.ModelInspection{
			RequestedModel:  &requested,
			ActiveModel:     " model-a ",
			ActiveModelKind: baldasession.ModelObservationProviderObserved,
			Models: []baldasession.ModelOption{
				{ID: "model-a", Label: " Model A "},
				{ID: "model-b", Label: ""},
				{ID: "Model-A", Label: "Wrong Case"},
				{ID: "model-a-suffix", Label: "Substring"},
				{ID: "model-c", Label: "Model C"},
			},
		}, nil
	}))

	got, err := service.Inspect(t.Context(), " session-a ")
	if err != nil {
		t.Fatalf("Inspect() error = %v", err)
	}
	if gotSessionID != "session-a" {
		t.Fatalf("inspector session = %q, want session-a", gotSessionID)
	}
	want := modelfmt.Response{
		RequestedModel:    "model-b",
		HasRequestedModel: true,
		ActiveModel:       "model-a",
		ActiveModelKind:   modelfmt.ActiveModelKindProviderObserved,
		AvailableModels: []modelfmt.AvailableModel{
			{ID: "model-a", Label: "Model A", Active: true},
			{ID: "model-b", Requested: true},
			{ID: "Model-A", Label: "Wrong Case"},
			{ID: "model-a-suffix", Label: "Substring"},
			{ID: "model-c", Label: "Model C"},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Inspect() = %+v, want %+v", got, want)
	}
	if err := modelfmt.Validate(got); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
}

func TestInspectMarksBothActiveAndRequestedOnExactMatch(t *testing.T) {
	t.Parallel()

	requested := "model-a"
	service := newService(nil, nil, modelInspectorFunc(func(context.Context, string) (baldasession.ModelInspection, error) {
		return baldasession.ModelInspection{
			RequestedModel:  &requested,
			ActiveModel:     "model-a",
			ActiveModelKind: baldasession.ModelObservationLocallyExecuted,
			Models: []baldasession.ModelOption{
				{ID: "model-a", Label: "Model A"},
				{ID: "model-b", Label: "Model B"},
			},
		}, nil
	}))

	got, err := service.Inspect(t.Context(), "session")
	if err != nil {
		t.Fatalf("Inspect() error = %v", err)
	}
	if !got.HasRequestedModel || got.RequestedModel != "model-a" ||
		got.ActiveModel != "model-a" || got.ActiveModelKind != modelfmt.ActiveModelKindLocallyExecuted {
		t.Fatalf("state = %+v", got)
	}
	if len(got.AvailableModels) != 2 || !got.AvailableModels[0].Active || !got.AvailableModels[0].Requested ||
		got.AvailableModels[1].Active || got.AvailableModels[1].Requested {
		t.Fatalf("markers = %+v", got.AvailableModels)
	}
}

func TestInspectAbsentRequestedAndActiveState(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		name      string
		requested *string
	}{
		{name: "nil requested", requested: nil},
		{name: "blank requested", requested: stringPointer("   ")},
		{name: "empty requested", requested: stringPointer("")},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			service := newService(nil, nil, modelInspectorFunc(func(context.Context, string) (baldasession.ModelInspection, error) {
				return baldasession.ModelInspection{RequestedModel: test.requested}, nil
			}))
			got, err := service.Inspect(t.Context(), "session")
			if err != nil {
				t.Fatalf("Inspect() error = %v", err)
			}
			if got.HasRequestedModel || got.RequestedModel != "" || got.ActiveModel != "" ||
				got.ActiveModelKind != "" || len(got.AvailableModels) != 0 {
				t.Fatalf("Inspect() = %+v", got)
			}
		})
	}
}

func TestInspectZeroAndMaxModels(t *testing.T) {
	t.Parallel()

	t.Run("zero models", func(t *testing.T) {
		t.Parallel()
		service := newService(nil, nil, modelInspectorFunc(func(context.Context, string) (baldasession.ModelInspection, error) {
			return baldasession.ModelInspection{}, nil
		}))
		got, err := service.Inspect(t.Context(), "session")
		if err != nil || len(got.AvailableModels) != 0 {
			t.Fatalf("Inspect() = %+v, %v", got, err)
		}
	})

	t.Run("64 models", func(t *testing.T) {
		t.Parallel()
		models := make([]baldasession.ModelOption, 0, modelfmt.MaxAvailableModels)
		for i := 0; i < modelfmt.MaxAvailableModels; i++ {
			models = append(models, baldasession.ModelOption{
				ID: fmt.Sprintf("model-%02d", i), Label: fmt.Sprintf("Model %02d", i),
			})
		}
		service := newService(nil, nil, modelInspectorFunc(func(context.Context, string) (baldasession.ModelInspection, error) {
			return baldasession.ModelInspection{
				ActiveModel: "model-63", ActiveModelKind: baldasession.ModelObservationProviderObserved, Models: models,
			}, nil
		}))
		got, err := service.Inspect(t.Context(), "session")
		if err != nil || len(got.AvailableModels) != modelfmt.MaxAvailableModels ||
			got.AvailableModels[63].ID != "model-63" || !got.AvailableModels[63].Active {
			t.Fatalf("Inspect() count=%d err=%v", len(got.AvailableModels), err)
		}
	})

	t.Run("65 models fails closed", func(t *testing.T) {
		t.Parallel()
		models := make([]baldasession.ModelOption, 0, modelfmt.MaxAvailableModels+1)
		for i := 0; i <= modelfmt.MaxAvailableModels; i++ {
			models = append(models, baldasession.ModelOption{ID: fmt.Sprintf("model-%02d", i)})
		}
		service := newService(nil, nil, modelInspectorFunc(func(context.Context, string) (baldasession.ModelInspection, error) {
			return baldasession.ModelInspection{Models: models}, nil
		}))
		got, err := service.Inspect(t.Context(), "session")
		if !errors.Is(err, ErrUnavailable) || len(got.AvailableModels) != 0 || got.ActiveModel != "" || got.HasRequestedModel {
			t.Fatalf("Inspect() = %+v, %v", got, err)
		}
	})
}

func TestInspectMapsInvalidAndRecoveryFailuresClosed(t *testing.T) {
	t.Parallel()

	tooMany := make([]baldasession.ModelOption, 0, modelfmt.MaxAvailableModels+1)
	for i := 0; i <= modelfmt.MaxAvailableModels; i++ {
		tooMany = append(tooMany, baldasession.ModelOption{ID: fmt.Sprintf("model-%02d", i)})
	}
	tests := []struct {
		name       string
		inspection baldasession.ModelInspection
	}{
		{name: "unknown active kind", inspection: baldasession.ModelInspection{
			ActiveModel: "model-a", ActiveModelKind: "future",
			Models: []baldasession.ModelOption{{ID: "model-a"}},
		}},
		{name: "active without kind", inspection: baldasession.ModelInspection{
			ActiveModel: "model-a", Models: []baldasession.ModelOption{{ID: "model-a"}},
		}},
		{name: "active not advertised", inspection: baldasession.ModelInspection{
			ActiveModel: "model-a", ActiveModelKind: baldasession.ModelObservationProviderObserved,
			Models: []baldasession.ModelOption{{ID: "model-b"}},
		}},
		{name: "duplicate ids", inspection: baldasession.ModelInspection{
			Models: []baldasession.ModelOption{{ID: "model-a"}, {ID: " model-a "}},
		}},
		{name: "blank id", inspection: baldasession.ModelInspection{
			Models: []baldasession.ModelOption{{ID: " "}},
		}},
		{name: "control in id", inspection: baldasession.ModelInspection{
			Models: []baldasession.ModelOption{{ID: "model\na"}},
		}},
		{name: "oversized id", inspection: baldasession.ModelInspection{
			Models: []baldasession.ModelOption{{ID: strings.Repeat("x", modelfmt.MaxModelIDBytes+1)}},
		}},
		{name: "oversized label", inspection: baldasession.ModelInspection{
			Models: []baldasession.ModelOption{{ID: "model-a", Label: strings.Repeat("x", modelfmt.MaxModelLabelBytes+1)}},
		}},
		{name: "over 64 models", inspection: baldasession.ModelInspection{Models: tooMany}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			service := newService(nil, nil, modelInspectorFunc(func(context.Context, string) (baldasession.ModelInspection, error) {
				return test.inspection, nil
			}))
			got, err := service.Inspect(t.Context(), "session")
			if !errors.Is(err, ErrUnavailable) {
				t.Fatalf("Inspect() error = %v, want unavailable", err)
			}
			if len(got.AvailableModels) != 0 || got.ActiveModel != "" || got.RequestedModel != "" {
				t.Fatalf("failure returned partial response: %+v", got)
			}
		})
	}
}

func TestInspectClassifiesErrorsWithoutLeaking(t *testing.T) {
	t.Parallel()

	t.Run("recovery required", func(t *testing.T) {
		t.Parallel()
		service := newService(nil, nil, modelInspectorFunc(func(context.Context, string) (baldasession.ModelInspection, error) {
			return baldasession.ModelInspection{}, fmt.Errorf("wrapped: %w", baldasession.ErrRuntimeRecoveryRequired)
		}))
		got, err := service.Inspect(t.Context(), "session")
		if !errors.Is(err, baldasession.ErrRuntimeRecoveryRequired) || len(got.AvailableModels) != 0 {
			t.Fatalf("Inspect() = %+v, %v", got, err)
		}
	})

	t.Run("raw error maps unavailable", func(t *testing.T) {
		t.Parallel()
		service := newService(nil, nil, modelInspectorFunc(func(context.Context, string) (baldasession.ModelInspection, error) {
			return baldasession.ModelInspection{}, errors.New("secret provider session detail")
		}))
		got, err := service.Inspect(t.Context(), "session")
		if !errors.Is(err, ErrUnavailable) || strings.Contains(err.Error(), "secret") || len(got.AvailableModels) != 0 {
			t.Fatalf("Inspect() = %+v, %v", got, err)
		}
	})
}

func TestInspectRejectsInvalidServiceAndSessionID(t *testing.T) {
	t.Parallel()

	calls := 0
	inspector := modelInspectorFunc(func(context.Context, string) (baldasession.ModelInspection, error) {
		calls++
		return baldasession.ModelInspection{}, nil
	})
	for _, test := range []struct {
		name    string
		service *Service
		id      string
	}{
		{name: "nil service", service: nil, id: "session"},
		{name: "nil inspector", service: newService(nil, nil, nil), id: "session"},
		{name: "blank session", service: newService(nil, nil, inspector), id: "  "},
		{name: "oversized session", service: newService(nil, nil, inspector), id: strings.Repeat("s", 257)},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := test.service.Inspect(t.Context(), test.id)
			if !errors.Is(err, ErrUnavailable) || len(got.AvailableModels) != 0 {
				t.Fatalf("Inspect() = %+v, %v", got, err)
			}
		})
	}
	if calls != 0 {
		t.Fatalf("invalid requests called inspector %d times", calls)
	}
}

func stringPointer(value string) *string { return &value }
