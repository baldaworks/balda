package session

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/baldaworks/balda/core/internal/apps/balda/chatarchivecmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/providers"
	baldastate "github.com/baldaworks/balda/core/internal/apps/balda/state"
	"github.com/baldaworks/runtime/v2/agentproduct"
)

const (
	// maxInspectionModels mirrors the Balda structured contract bound, which is
	// stricter than the runtime's provable control snapshot bound.
	maxInspectionModels    = 64
	maxInspectionModelID   = 256
	maxInspectionLabelSize = 512
	maxInspectionRevision  = 512
)

// ModelOption is one ordered available-model descriptor from an exact-session
// model-control snapshot. It contains only public model metadata.
type ModelOption struct {
	ID    string
	Label string
}

// ModelInspection is an immutable, read-only snapshot of one session's
// requested/active model state and available models.
type ModelInspection struct {
	RequestedModel  *string
	ActiveModel     string
	ActiveModelKind ModelObservationKind
	Models          []ModelOption
}

// InspectModel reads requested/active model state and available models from the
// exact retained session runtime without mutating durable metadata, the runtime
// journal, FIFO state, history, or provider model state.
func (m *Manager) InspectModel(ctx context.Context, sessionID string) (ModelInspection, error) {
	if m == nil || m.sessionStore == nil {
		return ModelInspection{}, ErrRuntimeUnavailable
	}
	trimmedID := strings.TrimSpace(sessionID)
	if trimmedID == "" || len(trimmedID) > 256 {
		return ModelInspection{}, ErrRuntimeUnavailable
	}

	endLifecycle, err := m.beginLifecycleOperation(ctx)
	if err != nil {
		return ModelInspection{}, ErrRuntimeUnavailable
	}
	defer endLifecycle()

	unlock := m.lockSessionOperation(trimmedID)
	defer unlock()

	record, found, err := m.sessionStore.GetBySessionID(ctx, trimmedID)
	if err != nil || !found || strings.TrimSpace(record.SessionID) != trimmedID ||
		record.Status != "" && record.Status != baldastate.SessionStatusActive {
		return ModelInspection{}, ErrRuntimeUnavailable
	}
	if _, err := LocatorFromRecord(record); err != nil {
		return ModelInspection{}, ErrRuntimeUnavailable
	}
	if strings.TrimSpace(record.UserID) == "" || strings.TrimSpace(record.ArchiveID) == "" ||
		strings.TrimSpace(record.RuntimeSnapshotID) == "" || strings.TrimSpace(record.ProviderBindingJSON) == "" {
		return ModelInspection{}, ErrRuntimeUnavailable
	}
	bindingJSON := strings.TrimSpace(record.ProviderBindingJSON)
	canonical, err := providers.CanonicalBindingJSON(bindingJSON)
	if err != nil || canonical != bindingJSON {
		return ModelInspection{}, ErrRuntimeRecoveryRequired
	}
	var binding providers.Binding
	if err := json.Unmarshal([]byte(canonical), &binding); err != nil {
		return ModelInspection{}, ErrRuntimeRecoveryRequired
	}

	if m.archive != nil {
		archived, err := m.archive.Get(ctx, strings.TrimSpace(record.ArchiveID))
		if err != nil || archived.Status != chatarchivecmd.StatusActive ||
			archived.StableID != record.SessionID || strings.TrimSpace(archived.RuntimeID) == "" ||
			archived.Location.Channel != record.ChannelType ||
			archived.Location.IntegrationID != record.IntegrationID ||
			archived.Location.AddressKey != record.AddressKey {
			return ModelInspection{}, ErrRuntimeUnavailable
		}
	} else {
		return ModelInspection{}, ErrRuntimeUnavailable
	}

	if m.runtimeOperations != nil {
		if _, unresolved, err := m.runtimeOperations.GetUnresolvedBySession(ctx, trimmedID); err != nil || unresolved {
			return ModelInspection{}, ErrRuntimeRecoveryRequired
		}
	}
	if record.RuntimeOutcome == string(baldastate.RuntimeOperationOutcomeCleanupIncomplete) {
		return ModelInspection{}, ErrRuntimeRecoveryRequired
	}

	requested := normalizedRequestedModel(record.RequestedModel)
	topic := m.activeTopicSession(trimmedID)
	if topic == nil {
		topic, err = m.openExactModelRuntime(
			ctx, record, record.RuntimeSnapshotID, record.ProviderBindingJSON, requested, false,
		)
		if err != nil {
			m.modelReadFailure("open_exact")
			if errors.Is(err, ErrRuntimeRecoveryRequired) {
				return ModelInspection{}, ErrRuntimeRecoveryRequired
			}
			return ModelInspection{}, ErrRuntimeUnavailable
		}
	}
	return m.inspectModelRuntime(ctx, topic, record, requested)
}

func normalizedRequestedModel(value *string) *string {
	if value == nil {
		return nil
	}
	trimmed := strings.TrimSpace(*value)
	if trimmed == "" {
		return nil
	}
	return &trimmed
}

func (m *Manager) modelReadFailure(stage string) {
	m.logger.Warn().Str("stage", stage).Msg("session model inspection failed")
}

func (m *Manager) inspectModelRuntime(
	ctx context.Context,
	topic *TopicSession,
	record baldastate.SessionRecord,
	requested *string,
) (ModelInspection, error) {
	if topic == nil {
		return ModelInspection{}, ErrRuntimeUnavailable
	}
	lease, err := topic.AcquireRuntime()
	if err != nil {
		m.modelReadFailure("acquire")
		if errors.Is(err, ErrRuntimeRecoveryRequired) {
			return ModelInspection{}, ErrRuntimeRecoveryRequired
		}
		return ModelInspection{}, ErrRuntimeUnavailable
	}
	defer lease.Release()
	if !inspectionLeaseMatchesRecord(lease, record) {
		m.modelReadFailure("identity")
		return ModelInspection{}, ErrRuntimeRecoveryRequired
	}
	controller := lease.slot.value.runtime.ModelController
	if controller == nil {
		m.modelReadFailure("controller_missing")
		return ModelInspection{}, ErrRuntimeUnavailable
	}
	snapshot := controller.InspectSessionControl(ctx, runtimeIdentity(lease.slot.value))
	models, active, kind, ok := normalizeInspectionSnapshot(snapshot)
	if !ok {
		stage := "snapshot_invalid"
		if snapshot.Status != agentproduct.ControlReady {
			stage = "controller_not_ready"
		} else if len(snapshot.Models) > maxInspectionModels {
			stage = "model_limit"
		}
		m.modelReadFailure(stage)
		return ModelInspection{}, ErrRuntimeUnavailable
	}
	return ModelInspection{
		RequestedModel:  requested,
		ActiveModel:     active,
		ActiveModelKind: kind,
		Models:          models,
	}, nil
}

func inspectionLeaseMatchesRecord(lease *RuntimeLease, record baldastate.SessionRecord) bool {
	if lease == nil || lease.slot == nil {
		return false
	}
	value := lease.slot.value
	bindingMatches := strings.TrimSpace(value.runtime.ProviderBindingJSON) == strings.TrimSpace(record.ProviderBindingJSON)
	if record.RuntimeGeneration == 0 && strings.TrimSpace(record.ProviderBindingJSON) == "" {
		bindingMatches = true
	}
	return value.archiveID == strings.TrimSpace(record.ArchiveID) &&
		value.generation == record.RuntimeGeneration &&
		strings.TrimSpace(value.runtime.RuntimeSnapshotID) == strings.TrimSpace(record.RuntimeSnapshotID) &&
		bindingMatches &&
		value.effectiveModel == strings.TrimSpace(record.EffectiveModel) &&
		value.outcome == strings.TrimSpace(record.RuntimeOutcome) &&
		value.runtime.SessionSvc != nil && value.session != nil &&
		value.appName == value.session.AppName() &&
		value.userID == strings.TrimSpace(record.UserID) && value.userID == value.session.UserID() &&
		value.sessionID != "" && value.sessionID == value.session.ID()
}

func normalizeInspectionSnapshot(
	snapshot agentproduct.SessionControlSnapshot,
) ([]ModelOption, string, ModelObservationKind, bool) {
	if snapshot.Status != agentproduct.ControlReady || len(snapshot.Models) > maxInspectionModels ||
		(snapshot.ControlRevision != "" && !validInspectionRevision(snapshot.ControlRevision)) {
		return nil, "", "", false
	}
	if current := strings.TrimSpace(snapshot.CurrentModel); current != "" && !validInspectionModelID(current) {
		return nil, "", "", false
	}
	options := make([]ModelOption, 0, len(snapshot.Models))
	seen := make(map[string]struct{}, len(snapshot.Models))
	for _, model := range snapshot.Models {
		id := strings.TrimSpace(model.ID)
		if !validInspectionModelID(id) {
			return nil, "", "", false
		}
		if _, duplicate := seen[id]; duplicate {
			return nil, "", "", false
		}
		seen[id] = struct{}{}
		if model.Label != "" && !validInspectionLabel(model.Label) {
			return nil, "", "", false
		}
		options = append(options, ModelOption{ID: id, Label: model.Label})
	}
	observation, ok := snapshotModelObservation(snapshot)
	if !ok {
		return options, "", "", true
	}
	return options, observation.Model, observation.Kind, true
}

func validInspectionModelID(value string) bool {
	return value != "" && len(value) <= maxInspectionModelID && inspectionStructuralText(value)
}

func validInspectionLabel(value string) bool {
	return len(value) <= maxInspectionLabelSize && strings.TrimSpace(value) == value && inspectionStructuralText(value)
}

func validInspectionRevision(value string) bool {
	return len(value) <= maxInspectionRevision && strings.TrimSpace(value) == value && inspectionStructuralText(value)
}

func inspectionStructuralText(value string) bool {
	if !utf8.ValidString(value) {
		return false
	}
	for _, r := range value {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}
