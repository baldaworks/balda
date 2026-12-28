package session

import (
	"context"
	"strings"

	"github.com/baldaworks/balda/core/internal/apps/balda/chatarchivecmd"
	baldastate "github.com/baldaworks/balda/core/internal/apps/balda/state"
)

// recoverApplyingProviderOperation reconciles an applying provider switch
// strictly against its recorded target binding, model, snapshot, and archive
// epoch. It never substitutes another provider/model and keeps ambiguous or
// contradictory states recovery-fenced.
func (m *Manager) recoverApplyingProviderOperation(ctx context.Context, operation baldastate.RuntimeOperationRecord) error {
	if operation.State != baldastate.RuntimeOperationApplying ||
		operation.Kind != string(baldastate.RuntimeOperationKindProvider) ||
		strings.TrimSpace(operation.TargetProviderBindingJSON) == "" ||
		strings.TrimSpace(operation.TargetSnapshotID) == "" ||
		strings.TrimSpace(operation.TargetArchiveID) == "" {
		m.fenceRuntimeRecovery(operation.SessionID)
		return ErrRuntimeRecoveryRequired
	}

	m.fenceRuntimeRecovery(operation.SessionID)
	if m.sessionStore == nil || m.runtimeOperations == nil {
		return ErrRuntimeRecoveryRequired
	}

	record, found, err := m.sessionStore.GetBySessionID(ctx, operation.SessionID)
	if err != nil || !found || record.Status != baldastate.SessionStatusActive {
		return ErrRuntimeRecoveryRequired
	}

	expectedOutcome := baldastate.RuntimeOperationOutcomeContextPreserved
	if operation.TargetArchiveID != operation.ExpectedArchiveID {
		expectedOutcome = baldastate.RuntimeOperationOutcomeContextReset
	}

	// Case 1: canonical session metadata already committed the exact target
	// provider/model/snapshot/archive/generation; finalize the operation row.
	if providerRecoveryMatchesCommitted(record, operation, expectedOutcome) {
		terminal, err := m.runtimeOperations.Finalize(ctx, baldastate.RuntimeOperationFinalization{
			OperationID: operation.OperationID,
			InputHash:   operation.InputHash,
			Outcome:     expectedOutcome,
			ReasonCode:  baldastate.RuntimeOperationReasonChangedReplacement,
			At:          m.currentTime(),
		})
		if err != nil || !isPublicationTerminal(terminal, operation, expectedOutcome, baldastate.RuntimeOperationReasonChangedReplacement) {
			return ErrRuntimeRecoveryRequired
		}
		m.evictStaleProviderSession(operation.SessionID, operation.TargetArchiveID, operation.ExpectedGeneration+1)
		return nil
	}

	// Case 2: fresh-epoch fallback archive is already active while canonical
	// session metadata still holds the expected predecessor guard; forward-
	// complete the exact recorded target without substituting another provider.
	if expectedOutcome == baldastate.RuntimeOperationOutcomeContextReset &&
		record.ArchiveID == operation.ExpectedArchiveID &&
		record.RuntimeGeneration == operation.ExpectedGeneration &&
		record.RuntimeSnapshotID == operation.TargetSnapshotID &&
		m.archive != nil {
		archived, err := m.archive.Get(ctx, operation.TargetArchiveID)
		if err == nil && archived.Status == chatarchivecmd.StatusActive &&
			archived.StableID == operation.SessionID &&
			archived.RuntimeID == operation.TargetArchiveID {
			terminal, err := m.runtimeOperations.Finalize(ctx, baldastate.RuntimeOperationFinalization{
				OperationID: operation.OperationID,
				InputHash:   operation.InputHash,
				Outcome:     baldastate.RuntimeOperationOutcomeContextReset,
				ReasonCode:  baldastate.RuntimeOperationReasonChangedReplacement,
				At:          m.currentTime(),
			})
			if err != nil || !isPublicationTerminal(terminal, operation, baldastate.RuntimeOperationOutcomeContextReset, baldastate.RuntimeOperationReasonChangedReplacement) {
				return ErrRuntimeRecoveryRequired
			}
			m.evictStaleProviderSession(operation.SessionID, operation.TargetArchiveID, operation.ExpectedGeneration+1)
			return nil
		}
	}

	// Case 3: ambiguous or contradictory state remains fenced without mutation.
	return ErrRuntimeRecoveryRequired
}

func providerRecoveryMatchesCommitted(
	record baldastate.SessionRecord,
	operation baldastate.RuntimeOperationRecord,
	outcome baldastate.RuntimeOperationOutcome,
) bool {
	return record.ArchiveID == operation.TargetArchiveID &&
		record.RuntimeGeneration == operation.ExpectedGeneration+1 &&
		record.RuntimeSnapshotID == operation.TargetSnapshotID &&
		record.ProviderBindingJSON == operation.TargetProviderBindingJSON &&
		record.EffectiveModel == operation.TargetModel &&
		record.RequestedModel == nil &&
		record.RuntimeOutcome == string(outcome)
}

func (m *Manager) evictStaleProviderSession(sessionID, targetArchiveID string, targetGen uint64) {
	m.mu.Lock()
	topic := m.sessions[sessionID]
	if topic != nil {
		val, ok := topic.runtimeValue()
		if !ok || val.archiveID != targetArchiveID || val.generation != targetGen {
			delete(m.sessions, sessionID)
		}
	}
	m.mu.Unlock()
}
