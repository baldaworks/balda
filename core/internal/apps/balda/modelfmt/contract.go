// Package modelfmt defines the transport-neutral structured contract for
// presenting successful /model command responses.
package modelfmt

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/baldaworks/balda/core/internal/apps/balda/deliveryfmt"
)

const (
	// MaxAvailableModels is the Balda contract bound for an available-model listing.
	MaxAvailableModels = 64
	// MaxModelIDBytes bounds public model identifiers received from a control snapshot.
	MaxModelIDBytes = 256
	// MaxModelLabelBytes bounds public model labels received from a control snapshot.
	MaxModelLabelBytes = 512
)

const (
	// ActiveModelKindProviderObserved marks active evidence reported by the provider.
	ActiveModelKindProviderObserved = "provider_observed"
	// ActiveModelKindLocallyExecuted marks active evidence from local execution.
	ActiveModelKindLocallyExecuted = "locally_executed"

	// OutcomeChangedLive marks a model change applied to the live runtime.
	OutcomeChangedLive = "changed_live"
	// OutcomeChangedReplacement marks a model change that replaced the runtime.
	OutcomeChangedReplacement = "changed_replacement"
)

// Response contains the semantic values shown by a successful /model command.
// A nil Change selects listing mode; a non-nil Change selects change mode.
// Transport renderers own all labels and presentation markup.
type Response struct {
	// Listing mode (Change == nil): bare /model success.
	RequestedModel    string
	HasRequestedModel bool
	ActiveModel       string
	ActiveModelKind   string
	AvailableModels   []AvailableModel

	// Change mode (Change != nil): /model <model-id> success.
	Change *ChangeResult
}

// AvailableModel is one available model entry reported by the exact-session
// model-control snapshot.
type AvailableModel struct {
	ID        string
	Label     string
	Active    bool
	Requested bool
}

// ChangeResult reports one successful model change.
type ChangeResult struct {
	Outcome          string
	EffectiveModel   string
	ContextPreserved bool
}

// ResponseDescriptor identifies the versioned structured model response.
var ResponseDescriptor = deliveryfmt.Descriptor[Response]{
	Type: "balda.model.response.v1",
}

// Validate checks the transport-neutral contract invariants before a response
// may be carried in a structured envelope or rendered.
func Validate(body Response) error {
	if body.Change != nil {
		return validateChange(body)
	}
	return validateListing(body)
}

func validateChange(body Response) error {
	if body.RequestedModel != "" || body.HasRequestedModel ||
		body.ActiveModel != "" || body.ActiveModelKind != "" || len(body.AvailableModels) != 0 {
		return errors.New("change response must not carry listing fields")
	}
	change := body.Change
	if change.Outcome != OutcomeChangedLive && change.Outcome != OutcomeChangedReplacement {
		return fmt.Errorf("invalid change outcome %q", change.Outcome)
	}
	if err := validateModelID("effective model", change.EffectiveModel); err != nil {
		return err
	}
	if change.Outcome == OutcomeChangedReplacement && !change.ContextPreserved {
		return errors.New("replacement change must preserve context")
	}
	return nil
}

func validateListing(body Response) error {
	if len(body.AvailableModels) > MaxAvailableModels {
		return fmt.Errorf("available models exceed bound of %d", MaxAvailableModels)
	}
	if body.HasRequestedModel {
		if err := validateModelID("requested model", body.RequestedModel); err != nil {
			return err
		}
	} else if body.RequestedModel != "" {
		return errors.New("requested model must be empty when no preference is reported")
	}
	if err := validateActiveModel(body.ActiveModel, body.ActiveModelKind); err != nil {
		return err
	}

	seen := make(map[string]struct{}, len(body.AvailableModels))
	activeMatched := false
	for _, model := range body.AvailableModels {
		if err := validateModelID("available model id", model.ID); err != nil {
			return err
		}
		if model.Label != "" {
			if err := validateStructuralText("available model label", model.Label, MaxModelLabelBytes); err != nil {
				return err
			}
		}
		if _, duplicate := seen[model.ID]; duplicate {
			return fmt.Errorf("duplicate available model id %q", model.ID)
		}
		seen[model.ID] = struct{}{}

		wantActive := body.ActiveModel != "" && model.ID == body.ActiveModel
		wantRequested := body.HasRequestedModel && model.ID == body.RequestedModel
		if model.Active != wantActive {
			return fmt.Errorf("active marker for model %q does not match reported active model", model.ID)
		}
		if model.Requested != wantRequested {
			return fmt.Errorf("requested marker for model %q does not match reported requested model", model.ID)
		}
		if wantActive {
			activeMatched = true
		}
	}
	if body.ActiveModel != "" && !activeMatched {
		return fmt.Errorf("reported active model %q is not available", body.ActiveModel)
	}
	return nil
}

func validateActiveModel(model, kind string) error {
	if model == "" && kind == "" {
		return nil
	}
	if model == "" || kind == "" {
		return errors.New("active model and active model kind must be reported together")
	}
	switch kind {
	case ActiveModelKindProviderObserved, ActiveModelKindLocallyExecuted:
	default:
		return fmt.Errorf("invalid active model kind %q", kind)
	}
	return validateModelID("active model", model)
}

func validateModelID(field, value string) error {
	if value == "" {
		return fmt.Errorf("%s is required", field)
	}
	return validateStructuralText(field, value, MaxModelIDBytes)
}

func validateStructuralText(field, value string, maxBytes int) error {
	if len(value) > maxBytes {
		return fmt.Errorf("%s exceeds %d bytes", field, maxBytes)
	}
	if !utf8.ValidString(value) {
		return fmt.Errorf("%s must be valid UTF-8", field)
	}
	if strings.TrimSpace(value) != value {
		return fmt.Errorf("%s must be trimmed", field)
	}
	for _, r := range value {
		if unicode.IsControl(r) {
			return fmt.Errorf("%s must not contain control characters", field)
		}
	}
	return nil
}
