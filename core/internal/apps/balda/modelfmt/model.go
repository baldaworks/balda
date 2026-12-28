package modelfmt

import "strings"

const (
	requestedNoPreference  = "none (no explicit preference)"
	activeUnknown          = "unknown (not attached)"
	activeProviderObserved = "provider observed"
	activeLocallyExecuted  = "locally executed"
	changeLiveLabel        = "changed live"
	changeReplacementLabel = "changed replacement"
	contextPreservedNote   = "session and context preserved"
)

// Model is the shared semantic presentation of a validated response.
type Model struct {
	Requested string
	Active    string
	Available []Entry
	Change    *ChangeState
}

// Entry is the shared semantic presentation of one available model.
type Entry struct {
	ID        string
	Label     string
	Active    bool
	Requested bool
	// Markers lists canonical marker tokens in stable order: "active" then
	// "requested". Renderers style and place the tokens.
	Markers []string
}

// ChangeState is the shared semantic presentation of a successful change.
type ChangeState struct {
	Outcome          string
	OutcomeLabel     string
	EffectiveModel   string
	ContextPreserved bool
	ContextNote      string
}

// RequestedState returns the canonical requested-model state text.
func RequestedState(body Response) string {
	requested := strings.TrimSpace(body.RequestedModel)
	if !body.HasRequestedModel || requested == "" {
		return requestedNoPreference
	}
	if active, ok := authoritativeActiveModel(body); ok && active == requested {
		return requested + " (active)"
	}
	return requested + " (pending)"
}

// ActiveState returns the canonical active-model state text.
func ActiveState(body Response) string {
	active := strings.TrimSpace(body.ActiveModel)
	switch strings.TrimSpace(body.ActiveModelKind) {
	case ActiveModelKindProviderObserved:
		if active != "" {
			return active + " (" + activeProviderObserved + ")"
		}
	case ActiveModelKindLocallyExecuted:
		if active != "" {
			return active + " (" + activeLocallyExecuted + ")"
		}
	}
	return activeUnknown
}

// ModelFor produces the shared English semantics used by every transport.
func ModelFor(body Response) Model {
	model := Model{
		Requested: RequestedState(body),
		Active:    ActiveState(body),
	}
	if len(body.AvailableModels) > 0 {
		model.Available = make([]Entry, 0, len(body.AvailableModels))
		for _, available := range body.AvailableModels {
			entry := Entry{
				ID:        strings.TrimSpace(available.ID),
				Label:     strings.TrimSpace(available.Label),
				Active:    available.Active,
				Requested: available.Requested,
			}
			if entry.Active {
				entry.Markers = append(entry.Markers, "active")
			}
			if entry.Requested {
				entry.Markers = append(entry.Markers, "requested")
			}
			model.Available = append(model.Available, entry)
		}
	}
	if body.Change != nil {
		change := &ChangeState{
			Outcome:          strings.TrimSpace(body.Change.Outcome),
			EffectiveModel:   strings.TrimSpace(body.Change.EffectiveModel),
			ContextPreserved: body.Change.ContextPreserved,
		}
		switch change.Outcome {
		case OutcomeChangedLive:
			change.OutcomeLabel = changeLiveLabel
		case OutcomeChangedReplacement:
			change.OutcomeLabel = changeReplacementLabel
			if change.ContextPreserved {
				change.ContextNote = contextPreservedNote
			}
		}
		model.Change = change
	}
	return model
}

func authoritativeActiveModel(body Response) (string, bool) {
	active := strings.TrimSpace(body.ActiveModel)
	if active == "" {
		return "", false
	}
	switch strings.TrimSpace(body.ActiveModelKind) {
	case ActiveModelKindProviderObserved, ActiveModelKindLocallyExecuted:
		return active, true
	default:
		return "", false
	}
}
