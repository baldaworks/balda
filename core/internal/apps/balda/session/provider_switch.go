package session

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/chatarchivecmd"
	baldastate "github.com/baldaworks/balda/core/internal/apps/balda/state"
	"github.com/baldaworks/runtime/v2/agentproduct"
	"github.com/google/uuid"
	adksession "google.golang.org/adk/v2/session"
)

// ProviderSwitchStatus is a bounded command-neutral provider switch outcome.
type ProviderSwitchStatus string

const (
	ProviderSwitchSwitchedPreserved ProviderSwitchStatus = "switched_preserved"
	ProviderSwitchSwitchedReset     ProviderSwitchStatus = "switched_reset"
	ProviderSwitchUnchanged         ProviderSwitchStatus = "unchanged"
	ProviderSwitchUnsupported       ProviderSwitchStatus = "unsupported"
	ProviderSwitchIncompatible      ProviderSwitchStatus = "incompatible"
	ProviderSwitchBusy              ProviderSwitchStatus = "busy"
	ProviderSwitchConflict          ProviderSwitchStatus = "conflict"
	ProviderSwitchUnavailable       ProviderSwitchStatus = "unavailable"
	ProviderSwitchRecoveryRequired  ProviderSwitchStatus = "recovery_required"
)

// ProviderSwitchRequest identifies one idempotent provider switch operation.
type ProviderSwitchRequest struct {
	OperationID      string
	SessionID        string
	InputHash        string
	TargetProviderID string
}

// ProviderSwitchResult contains only bounded public evidence for one switch.
type ProviderSwitchResult struct {
	Status         ProviderSwitchStatus
	ProviderID     string
	EffectiveModel string
	ArchiveID      string
	Outcome        baldastate.RuntimeOperationOutcome
	Reason         baldastate.RuntimeOperationReason
	Generation     uint64
}

// SwitchProvider validates, prepares, and switches an ordinary conversation to
// TargetProviderID. Its caller must already hold TurnDispatcher FIFO admission.
func (m *Manager) SwitchProvider(ctx context.Context, request ProviderSwitchRequest) (ProviderSwitchResult, error) {
	request.OperationID = strings.TrimSpace(request.OperationID)
	request.SessionID = strings.TrimSpace(request.SessionID)
	request.TargetProviderID = strings.TrimSpace(request.TargetProviderID)
	if m == nil || m.runtimeOperations == nil || !validModelChangeText(request.OperationID, 128) ||
		!validModelChangeText(request.SessionID, 256) || !validModelChangeText(request.TargetProviderID, 128) ||
		!validModelInputHash(request.InputHash) {
		return ProviderSwitchResult{Status: ProviderSwitchConflict, Reason: baldastate.RuntimeOperationReasonInvalid}, ErrRuntimePublicationInvalid
	}

	endLifecycle, err := m.beginLifecycleOperation(ctx)
	if err != nil {
		m.logProviderSwitchUnavailable(request.SessionID, request.TargetProviderID, "begin_lifecycle", err)
		return ProviderSwitchResult{Status: ProviderSwitchUnavailable, Reason: baldastate.RuntimeOperationReasonUnavailable}, err
	}
	defer endLifecycle()

	unlockOperation := m.lockSessionOperation("\x00provider-operation:" + request.OperationID)
	defer unlockOperation()
	unlockSession := m.lockSessionOperation(request.SessionID)
	defer unlockSession()

	existing, found, err := m.runtimeOperations.Get(ctx, request.OperationID)
	if err != nil {
		m.logProviderSwitchUnavailable(request.SessionID, request.TargetProviderID, "read_operation", err)
		return ProviderSwitchResult{Status: ProviderSwitchUnavailable, Reason: baldastate.RuntimeOperationReasonUnavailable}, nil
	}
	if found && !sameProviderRequest(existing, request) {
		return ProviderSwitchResult{Status: ProviderSwitchConflict, Reason: baldastate.RuntimeOperationReasonInvalid}, nil
	}
	if !found {
		if err := m.recoverRuntimeOperation(ctx, request.SessionID); err != nil {
			return recoveryRequiredProviderResult()
		}
		existing, found, err = m.runtimeOperations.Get(ctx, request.OperationID)
		if err != nil {
			m.logProviderSwitchUnavailable(request.SessionID, request.TargetProviderID, "read_operation_post_recovery", err)
			return ProviderSwitchResult{Status: ProviderSwitchUnavailable, Reason: baldastate.RuntimeOperationReasonUnavailable}, nil
		}
	}
	if found && existing.State == baldastate.RuntimeOperationApplying {
		if err := m.recoverApplyingProviderOperation(ctx, existing); err != nil {
			return recoveryRequiredProviderResult()
		}
		existing, found, err = m.runtimeOperations.Get(ctx, request.OperationID)
		if err != nil || !found || !sameProviderRequest(existing, request) {
			return recoveryRequiredProviderResult()
		}
	}

	topic := m.activeTopicSession(request.SessionID)
	if topic == nil {
		topic, err = m.openColdProviderIncumbent(ctx, request.SessionID)
		if err != nil {
			m.logProviderSwitchUnavailable(request.SessionID, request.TargetProviderID, "open_cold_incumbent", err)
			if errors.Is(err, ErrRuntimeRecoveryRequired) {
				return recoveryRequiredProviderResult()
			}
			return unavailableProviderResult(nil)
		}
	}

	incumbent, value, ok := modelRuntimeValue(topic)
	if !ok {
		m.logProviderSwitchUnavailable(request.SessionID, request.TargetProviderID, "incumbent_runtime_value", nil)
		return unavailableProviderResult(topic)
	}
	if found && existing.State == baldastate.RuntimeOperationTerminal {
		return replayProviderResult(topic, value, existing)
	}
	if !found && strings.TrimSpace(value.providerID) == request.TargetProviderID {
		return ProviderSwitchResult{
			Status:         ProviderSwitchUnchanged,
			ProviderID:     value.providerID,
			EffectiveModel: value.effectiveModel,
			ArchiveID:      value.archiveID,
			Outcome:        baldastate.RuntimeOperationOutcome(value.outcome),
			Generation:     value.generation,
		}, nil
	}

	scoped, ok := m.runtimeManager.(UnpublishedSessionRuntimeManager)
	if !ok || value.generation == math.MaxUint64 || strings.TrimSpace(value.runtime.RuntimeSnapshotID) == "" ||
		strings.TrimSpace(value.archiveID) == "" {
		m.logProviderSwitchUnavailable(request.SessionID, request.TargetProviderID, "preconditions", nil)
		return unavailableProviderResult(topic)
	}

	// Prepare exact target provider candidate before any durable mutation.
	candidate, err := scoped.BuildUnpublishedSessionRuntime(ctx, SessionRuntimeRequest{
		Locator:           topic.locator,
		UserID:            value.userID,
		AgentSessionID:    value.sessionID,
		WorkspaceDir:      topic.workspaceDir,
		ProjectWorkspace:  m.projectWorkspace(topic.branchName),
		RuntimeSnapshotID: value.runtime.RuntimeSnapshotID,
		TargetProviderID:  request.TargetProviderID,
	})
	if err != nil || candidate == nil || candidate.Runtime() == nil {
		m.logProviderSwitchUnavailable(request.SessionID, request.TargetProviderID, "build_target_candidate", err)
		return unavailableProviderResult(topic)
	}
	candidateOwned := true
	defer func() {
		if candidateOwned {
			_ = candidate.Abort(context.WithoutCancel(ctx))
		}
	}()

	targetRT := candidate.Runtime()
	if strings.TrimSpace(targetRT.ProviderID) != request.TargetProviderID ||
		targetRT.RuntimeSnapshotID != value.runtime.RuntimeSnapshotID {
		m.logProviderSwitchUnavailable(request.SessionID, request.TargetProviderID, "target_binding_mismatch", nil)
		return unavailableProviderResult(topic)
	}

	// Open the incumbent ADK session on the target candidate without creating
	// or deleting history.
	targetSess, err := m.openExistingTargetSession(ctx, topic, targetRT, value)
	if err != nil {
		m.logProviderSwitchUnavailable(request.SessionID, request.TargetProviderID, "open_existing_target_session", err)
		return unavailableProviderResult(topic)
	}

	// Inspect fast-forward capability BEFORE packaging context so providers
	// without fast-forward support (e.g. ACP providers) proceed directly to
	// automatic fresh-epoch reset fallback regardless of incumbent history size.
	incumbentIdentity := RuntimeSessionIdentity{
		SessionService: value.runtime.SessionSvc, AppName: value.appName,
		UserID: value.userID, SessionID: value.sessionID,
	}
	ffEval := evaluateProviderFastForward(ctx, targetRT, targetSess, incumbentIdentity)
	if ctx.Err() != nil && ffEval.status == agentproduct.ContextUnsupported {
		return unavailableProviderResult(topic)
	}
	switch ffEval.status {
	case agentproduct.ContextReady, agentproduct.ContextSucceeded:
		intent := providerOperationIntent(request, value, value.archiveID, targetRT, m.currentTime())
		res, pubErr := m.commitSameEpochProviderSwitch(ctx, topic, incumbent, candidate, targetSess, intent)
		if pubErr == nil && res.Status == ProviderSwitchSwitchedPreserved {
			candidateOwned = false
		}
		return res, pubErr

	case agentproduct.ContextUnsupported:
		// Definitive unsupported: abort same-epoch candidate and automatically
		// execute fresh-epoch fallback in the same queued operation.
		expectedBinding := targetRT.ProviderBindingJSON
		_ = candidate.Abort(context.WithoutCancel(ctx))
		candidateOwned = false
		return m.executeProviderResetFallback(ctx, topic, incumbent, value, scoped, request, expectedBinding)

	case agentproduct.ContextAmbiguous:
		// Ambiguous fast-forward: fence admission and NEVER fall back to reset.
		intent := providerOperationIntent(request, value, value.archiveID, targetRT, m.currentTime())
		_, _ = m.runtimeOperations.Begin(ctx, intent)
		_ = m.runtimeOperations.MarkApplying(ctx, intent.OperationID, intent.InputHash)
		topic.fenceRuntimeRecovery()
		return recoveryRequiredProviderResult()

	case agentproduct.ContextIncompatible:
		return ProviderSwitchResult{
			Status: ProviderSwitchIncompatible, ProviderID: value.providerID,
			EffectiveModel: value.effectiveModel, ArchiveID: value.archiveID,
			Reason: baldastate.RuntimeOperationReasonIncompatible, Generation: value.generation,
		}, nil

	case agentproduct.ContextBusy:
		return ProviderSwitchResult{
			Status: ProviderSwitchBusy, ProviderID: value.providerID,
			EffectiveModel: value.effectiveModel, ArchiveID: value.archiveID,
			Reason: baldastate.RuntimeOperationReasonBusy, Generation: value.generation,
		}, nil

	default:
		m.logProviderSwitchFastForwardUnavailable(request.SessionID, request.TargetProviderID, ffEval)
		return ProviderSwitchResult{
			Status: ProviderSwitchUnavailable, ProviderID: value.providerID,
			EffectiveModel: value.effectiveModel, ArchiveID: value.archiveID,
			Reason: baldastate.RuntimeOperationReasonFailed, Generation: value.generation,
		}, nil
	}
}

func (m *Manager) openColdProviderIncumbent(ctx context.Context, sessionID string) (*TopicSession, error) {
	if m.sessionStore == nil {
		return nil, ErrRuntimeUnavailable
	}
	record, found, err := m.sessionStore.GetBySessionID(ctx, sessionID)
	if err != nil || !found || record.Status != baldastate.SessionStatusActive {
		return nil, ErrRuntimeUnavailable
	}
	return m.openExactModelRuntime(
		ctx, record, record.RuntimeSnapshotID, record.ProviderBindingJSON, record.RequestedModel, false,
	)
}

func (m *Manager) openExistingTargetSession(
	ctx context.Context,
	topic *TopicSession,
	targetRT *BuiltRuntime,
	value runtimeSlotValue,
) (adksession.Session, error) {
	if targetRT == nil {
		return nil, ErrRuntimeUnavailable
	}
	if m.agentBuilder != nil {
		return m.agentBuilder.OpenExistingRuntimeSession(
			ctx, targetRT, topic.agentName, value.userID, value.sessionID, topic.workspaceDir,
			RuntimeSessionContext{
				ArchiveID:      value.archiveID,
				BaldaSessionID: topic.sessionID,
				SessionBranch:  topic.branchName,
			},
		)
	}
	if targetRT.SessionSvc == nil {
		return nil, ErrRuntimeUnavailable
	}
	resp, err := targetRT.SessionSvc.Get(ctx, &adksession.GetRequest{
		AppName: targetRT.AppName, UserID: value.userID, SessionID: value.sessionID,
	})
	if err != nil || resp == nil || resp.Session == nil {
		return nil, ErrRuntimeUnavailable
	}
	return resp.Session, nil
}

type providerFastForwardEvaluation struct {
	status agentproduct.ContextChangeStatus
	snap   agentproduct.SessionControlSnapshot
	err    error
}

func evaluateProviderFastForward(
	ctx context.Context,
	targetRT *BuiltRuntime,
	targetSess adksession.Session,
	incumbentIdentity RuntimeSessionIdentity,
) providerFastForwardEvaluation {
	if targetRT == nil || targetRT.SessionControl == nil {
		return providerFastForwardEvaluation{status: agentproduct.ContextUnsupported}
	}
	// Some products know this up front. Inspect may otherwise open a
	// remote session solely to discover that context transfer is impossible.
	if control, ok := targetRT.SessionControl.(interface{ FastForwardUnsupported() bool }); ok && control.FastForwardUnsupported() {
		return providerFastForwardEvaluation{status: agentproduct.ContextUnsupported}
	}
	snap := targetRT.SessionControl.Inspect(ctx, targetSess)
	switch snap.Status {
	case agentproduct.ControlUnsupported:
		return providerFastForwardEvaluation{status: agentproduct.ContextUnsupported, snap: snap}
	case agentproduct.ControlBusy:
		return providerFastForwardEvaluation{status: agentproduct.ContextBusy, snap: snap}
	case agentproduct.ControlClosed:
		return providerFastForwardEvaluation{status: agentproduct.ContextClosed, snap: snap}
	case agentproduct.ControlReady:
		if !snap.FastForwardSupport {
			return providerFastForwardEvaluation{status: agentproduct.ContextUnsupported, snap: snap}
		}
		pkg, hasContext, err := buildPortableContextPackage(ctx, incumbentIdentity)
		if err != nil {
			if errors.Is(err, agentproduct.ErrInvalidContextPackage) {
				return providerFastForwardEvaluation{status: agentproduct.ContextIncompatible, snap: snap, err: err}
			}
			return providerFastForwardEvaluation{status: agentproduct.ContextFailed, snap: snap, err: err}
		}
		if !hasContext {
			return providerFastForwardEvaluation{status: agentproduct.ContextReady, snap: snap}
		}
		change := targetRT.SessionControl.FastForward(ctx, targetSess, pkg)
		return providerFastForwardEvaluation{status: change.Status, snap: snap}
	case agentproduct.ControlFailed:
		// A brand-new target runtime inspecting another provider's incumbent
		// session reports binding_mismatch when foreign native state prevents
		// same-epoch attachment. Fall back to a fresh archive epoch without
		// probing FastForward with an invalid or synthetic ContextPackage.
		// Non-binding failures (e.g. initialization_failed / pre_dispatch)
		// must fail closed.
		if snap.Reason == agentproduct.ReasonBindingMismatch {
			return providerFastForwardEvaluation{status: agentproduct.ContextUnsupported, snap: snap}
		}
		return providerFastForwardEvaluation{status: agentproduct.ContextFailed, snap: snap}
	default:
		return providerFastForwardEvaluation{status: agentproduct.ContextFailed, snap: snap}
	}
}

func (m *Manager) logProviderSwitchUnavailable(sessionID, targetProviderID, stage string, err error) {
	if m == nil {
		return
	}
	ev := m.logger.Warn().
		Str("session_id", strings.TrimSpace(sessionID)).
		Str("target_provider", strings.TrimSpace(targetProviderID)).
		Str("stage", stage)
	if err != nil {
		ev = ev.Err(err)
	}
	ev.Msg("provider switch unavailable")
}

func (m *Manager) logProviderSwitchFastForwardUnavailable(
	sessionID, targetProviderID string,
	eval providerFastForwardEvaluation,
) {
	if m == nil {
		return
	}
	ev := m.logger.Warn().
		Str("session_id", strings.TrimSpace(sessionID)).
		Str("target_provider", strings.TrimSpace(targetProviderID)).
		Str("stage", "evaluate_fast_forward").
		Str("ff_status", string(eval.status)).
		Str("inspect_status", string(eval.snap.Status)).
		Str("inspect_reason", string(eval.snap.Reason))
	if eval.err != nil {
		ev = ev.Err(eval.err)
	}
	ev.Msg("provider switch unavailable")
}

func (m *Manager) commitSameEpochProviderSwitch(
	ctx context.Context,
	topic *TopicSession,
	incumbent *RuntimeSlot,
	candidate UnpublishedSessionRuntimeCandidate,
	targetSess adksession.Session,
	intent baldastate.RuntimeOperationRecord,
) (ProviderSwitchResult, error) {
	targetRT := candidate.Runtime()
	slotCandidate, err := incumbent.independentProviderSuccessor(
		targetRT, targetSess, intent.TargetArchiveID, targetRT.RecipeModel,
		string(baldastate.RuntimeOperationOutcomeContextPreserved),
	)
	if err != nil {
		m.logProviderSwitchUnavailable(intent.SessionID, targetRT.ProviderID, "commit_independent_successor", err)
		return unavailableProviderResult(topic)
	}
	if err := candidate.ClaimForPublication(); err != nil {
		m.logProviderSwitchUnavailable(intent.SessionID, targetRT.ProviderID, "commit_claim_publication", err)
		_ = slotCandidate.abortUnpublished(context.WithoutCancel(ctx))
		return unavailableProviderResult(topic)
	}
	if err := candidate.Promote(); err != nil {
		m.logProviderSwitchUnavailable(intent.SessionID, targetRT.ProviderID, "commit_promote", err)
		_ = slotCandidate.abortUnpublished(context.WithoutCancel(ctx))
		return unavailableProviderResult(topic)
	}

	_, _, pubErr := m.publishRuntimeStateLocked(
		ctx, incumbent, slotCandidate, intent,
		baldastate.RuntimeOperationOutcomeContextPreserved, false,
		baldastate.RuntimeOperationReasonChangedReplacement,
	)
	if pubErr != nil {
		topic.fenceRuntimeRecovery()
		return recoveryRequiredProviderResult()
	}
	candidate.MarkPublished()
	if err := candidate.CompletePublication(); err != nil {
		topic.fenceRuntimeRecovery()
		return recoveryRequiredProviderResult()
	}
	return ProviderSwitchResult{
		Status:         ProviderSwitchSwitchedPreserved,
		ProviderID:     targetRT.ProviderID,
		EffectiveModel: targetRT.RecipeModel,
		ArchiveID:      intent.TargetArchiveID,
		Outcome:        baldastate.RuntimeOperationOutcomeContextPreserved,
		Reason:         baldastate.RuntimeOperationReasonChangedReplacement,
		Generation:     intent.ExpectedGeneration + 1,
	}, nil
}

func (m *Manager) executeProviderResetFallback(
	ctx context.Context,
	topic *TopicSession,
	incumbent *RuntimeSlot,
	value runtimeSlotValue,
	scoped UnpublishedSessionRuntimeManager,
	request ProviderSwitchRequest,
	expectedBinding string,
) (ProviderSwitchResult, error) {
	if m.archive == nil || m.agentBuilder == nil {
		m.logProviderSwitchUnavailable(request.SessionID, request.TargetProviderID, "fallback_missing_dependencies", nil)
		return unavailableProviderResult(topic)
	}
	targetArchiveID := uuid.NewString()

	// Build fresh target runtime in the new archive epoch while preserving
	// predecessor runtime_snapshot_id and leaving ModelOverride nil.
	candidate, err := scoped.BuildUnpublishedSessionRuntime(ctx, SessionRuntimeRequest{
		Locator:           topic.locator,
		UserID:            value.userID,
		AgentSessionID:    targetArchiveID,
		WorkspaceDir:      topic.workspaceDir,
		ProjectWorkspace:  m.projectWorkspace(topic.branchName),
		RuntimeSnapshotID: value.runtime.RuntimeSnapshotID,
		TargetProviderID:  request.TargetProviderID,
	})
	if err != nil || candidate == nil || candidate.Runtime() == nil {
		m.logProviderSwitchUnavailable(request.SessionID, request.TargetProviderID, "fallback_build_target_candidate", err)
		return unavailableProviderResult(topic)
	}
	candidateOwned := true
	defer func() {
		if candidateOwned {
			_ = candidate.Abort(context.WithoutCancel(ctx))
		}
	}()

	targetRT := candidate.Runtime()
	if strings.TrimSpace(targetRT.ProviderID) != request.TargetProviderID ||
		targetRT.RuntimeSnapshotID != value.runtime.RuntimeSnapshotID ||
		targetRT.ProviderBindingJSON != expectedBinding || ctx.Err() != nil {
		m.logProviderSwitchUnavailable(request.SessionID, request.TargetProviderID, "fallback_target_binding_mismatch", nil)
		return unavailableProviderResult(topic)
	}

	intent := providerOperationIntent(request, value, targetArchiveID, targetRT, m.currentTime())
	if _, err := m.runtimeOperations.Begin(ctx, intent); err != nil {
		m.logProviderSwitchUnavailable(request.SessionID, request.TargetProviderID, "fallback_operation_begin", err)
		if errors.Is(err, baldastate.ErrRuntimeOperationConflict) || errors.Is(err, baldastate.ErrRuntimeOperationInvalid) {
			return ProviderSwitchResult{Status: ProviderSwitchConflict, Reason: baldastate.RuntimeOperationReasonInvalid}, nil
		}
		return unavailableProviderResult(topic)
	}

	archiveIntent, err := m.reserveFreshLifetimeArchive(ctx, topic, value, intent)
	if err != nil {
		m.logProviderSwitchUnavailable(request.SessionID, request.TargetProviderID, "fallback_reserve_archive", err)
		_, _ = m.runtimeOperations.Finalize(context.WithoutCancel(ctx), baldastate.RuntimeOperationFinalization{
			OperationID: intent.OperationID, InputHash: intent.InputHash,
			Outcome: baldastate.RuntimeOperationOutcomeAborted, ReasonCode: baldastate.RuntimeOperationReasonUnavailable,
			At: m.currentTime(),
		})
		return unavailableProviderResult(topic)
	}

	freshSess, err := m.ensureFreshLifetimeSessionWithRuntime(ctx, topic, targetRT, value, targetArchiveID)
	if err != nil {
		m.logProviderSwitchUnavailable(request.SessionID, request.TargetProviderID, "fallback_ensure_fresh_session", err)
		_ = m.archive.Complete(context.WithoutCancel(ctx), archiveIntent.Token, chatarchivecmd.OutcomeAborted)
		_, _ = m.runtimeOperations.Finalize(context.WithoutCancel(ctx), baldastate.RuntimeOperationFinalization{
			OperationID: intent.OperationID, InputHash: intent.InputHash,
			Outcome: baldastate.RuntimeOperationOutcomeAborted, ReasonCode: baldastate.RuntimeOperationReasonUnavailable,
			At: m.currentTime(),
		})
		return unavailableProviderResult(topic)
	}

	slotCandidate, err := incumbent.independentProviderSuccessor(
		targetRT, freshSess, targetArchiveID, targetRT.RecipeModel,
		string(baldastate.RuntimeOperationOutcomeContextReset),
	)
	if err != nil {
		m.logProviderSwitchUnavailable(request.SessionID, request.TargetProviderID, "fallback_independent_successor", err)
		_ = m.archive.Complete(context.WithoutCancel(ctx), archiveIntent.Token, chatarchivecmd.OutcomeAborted)
		_, _ = m.runtimeOperations.Finalize(context.WithoutCancel(ctx), baldastate.RuntimeOperationFinalization{
			OperationID: intent.OperationID, InputHash: intent.InputHash,
			Outcome: baldastate.RuntimeOperationOutcomeAborted, ReasonCode: baldastate.RuntimeOperationReasonUnavailable,
			At: m.currentTime(),
		})
		return unavailableProviderResult(topic)
	}

	if err := candidate.ClaimForPublication(); err != nil {
		_ = slotCandidate.abortUnpublished(context.WithoutCancel(ctx))
		_ = m.archive.Complete(context.WithoutCancel(ctx), archiveIntent.Token, chatarchivecmd.OutcomeAborted)
		topic.fenceRuntimeRecovery()
		return recoveryRequiredProviderResult()
	}
	if err := candidate.Promote(); err != nil {
		_ = slotCandidate.abortUnpublished(context.WithoutCancel(ctx))
		_ = m.archive.Complete(context.WithoutCancel(ctx), archiveIntent.Token, chatarchivecmd.OutcomeAborted)
		topic.fenceRuntimeRecovery()
		return recoveryRequiredProviderResult()
	}

	if _, err := m.archive.Activate(ctx, archiveIntent.Token, nil); err != nil {
		_ = slotCandidate.abortUnpublished(context.WithoutCancel(ctx))
		topic.fenceRuntimeRecovery()
		return recoveryRequiredProviderResult()
	}

	_, _, pubErr := m.publishRuntimeStateLocked(
		ctx, incumbent, slotCandidate, intent,
		baldastate.RuntimeOperationOutcomeContextReset, false,
		baldastate.RuntimeOperationReasonChangedReplacement,
	)
	if pubErr != nil {
		topic.fenceRuntimeRecovery()
		return recoveryRequiredProviderResult()
	}
	candidateOwned = false
	candidate.MarkPublished()
	if err := candidate.CompletePublication(); err != nil {
		topic.fenceRuntimeRecovery()
		return recoveryRequiredProviderResult()
	}
	return ProviderSwitchResult{
		Status:         ProviderSwitchSwitchedReset,
		ProviderID:     targetRT.ProviderID,
		EffectiveModel: targetRT.RecipeModel,
		ArchiveID:      targetArchiveID,
		Outcome:        baldastate.RuntimeOperationOutcomeContextReset,
		Reason:         baldastate.RuntimeOperationReasonChangedReplacement,
		Generation:     intent.ExpectedGeneration + 1,
	}, nil
}

func providerOperationIntent(
	request ProviderSwitchRequest,
	value runtimeSlotValue,
	targetArchiveID string,
	targetRT *BuiltRuntime,
	at time.Time,
) baldastate.RuntimeOperationRecord {
	at = at.UTC()
	return baldastate.RuntimeOperationRecord{
		OperationID:               request.OperationID,
		SessionID:                 request.SessionID,
		InputHash:                 request.InputHash,
		Kind:                      string(baldastate.RuntimeOperationKindProvider),
		State:                     baldastate.RuntimeOperationPrepared,
		ExpectedArchiveID:         value.archiveID,
		ExpectedGeneration:        value.generation,
		TargetArchiveID:           targetArchiveID,
		TargetSnapshotID:          value.runtime.RuntimeSnapshotID,
		TargetProviderBindingJSON: targetRT.ProviderBindingJSON,
		TargetModel:               targetRT.RecipeModel,
		TargetRequestedModel:      nil,
		CreatedAt:                 at,
		UpdatedAt:                 at,
	}
}

func sameProviderRequest(operation baldastate.RuntimeOperationRecord, request ProviderSwitchRequest) bool {
	return operation.OperationID == request.OperationID &&
		operation.SessionID == request.SessionID &&
		operation.InputHash == request.InputHash &&
		operation.Kind == string(baldastate.RuntimeOperationKindProvider)
}

func replayProviderResult(
	topic *TopicSession,
	current runtimeSlotValue,
	operation baldastate.RuntimeOperationRecord,
) (ProviderSwitchResult, error) {
	providerID := providerIDFromBindingJSON(operation.TargetProviderBindingJSON)
	if providerID == "" {
		providerID = current.providerID
	}
	switch operation.Outcome {
	case string(baldastate.RuntimeOperationOutcomeContextPreserved):
		if current.archiveID == operation.TargetArchiveID &&
			current.generation == operation.ExpectedGeneration+1 &&
			current.runtime.RuntimeSnapshotID == operation.TargetSnapshotID &&
			current.runtime.ProviderBindingJSON == operation.TargetProviderBindingJSON {
			return ProviderSwitchResult{
				Status:         ProviderSwitchSwitchedPreserved,
				ProviderID:     providerID,
				EffectiveModel: operation.TargetModel,
				ArchiveID:      operation.TargetArchiveID,
				Outcome:        baldastate.RuntimeOperationOutcomeContextPreserved,
				Reason:         baldastate.RuntimeOperationReason(operation.ReasonCode),
				Generation:     operation.ExpectedGeneration + 1,
			}, nil
		}
	case string(baldastate.RuntimeOperationOutcomeContextReset):
		if current.archiveID == operation.TargetArchiveID &&
			current.generation == operation.ExpectedGeneration+1 &&
			current.runtime.RuntimeSnapshotID == operation.TargetSnapshotID &&
			current.runtime.ProviderBindingJSON == operation.TargetProviderBindingJSON {
			return ProviderSwitchResult{
				Status:         ProviderSwitchSwitchedReset,
				ProviderID:     providerID,
				EffectiveModel: operation.TargetModel,
				ArchiveID:      operation.TargetArchiveID,
				Outcome:        baldastate.RuntimeOperationOutcomeContextReset,
				Reason:         baldastate.RuntimeOperationReason(operation.ReasonCode),
				Generation:     operation.ExpectedGeneration + 1,
			}, nil
		}
	case string(baldastate.RuntimeOperationOutcomeAborted):
		return ProviderSwitchResult{
			Status:         ProviderSwitchUnavailable,
			ProviderID:     current.providerID,
			EffectiveModel: current.effectiveModel,
			ArchiveID:      current.archiveID,
			Outcome:        baldastate.RuntimeOperationOutcomeAborted,
			Reason:         baldastate.RuntimeOperationReason(operation.ReasonCode),
			Generation:     current.generation,
		}, nil
	}
	topic.fenceRuntimeRecovery()
	return recoveryRequiredProviderResult()
}

func providerIDFromBindingJSON(bindingJSON string) string {
	var parsed struct {
		RootProviderID string `json:"RootProviderID"`
		SnakeRootID    string `json:"root_provider_id"`
	}
	if json.Unmarshal([]byte(strings.TrimSpace(bindingJSON)), &parsed) != nil {
		return ""
	}
	if id := strings.TrimSpace(parsed.RootProviderID); id != "" {
		return id
	}
	return strings.TrimSpace(parsed.SnakeRootID)
}

func recoveryRequiredProviderResult() (ProviderSwitchResult, error) {
	return ProviderSwitchResult{
		Status: ProviderSwitchRecoveryRequired,
		Reason: baldastate.RuntimeOperationReasonUnavailable,
	}, ErrRuntimeRecoveryRequired
}

func unavailableProviderResult(topic *TopicSession) (ProviderSwitchResult, error) {
	if topic != nil {
		topic.runtimeMu.RLock()
		recoveryRequired := topic.recoveryRequired
		topic.runtimeMu.RUnlock()
		if recoveryRequired {
			return recoveryRequiredProviderResult()
		}
	}
	return ProviderSwitchResult{
		Status: ProviderSwitchUnavailable,
		Reason: baldastate.RuntimeOperationReasonUnavailable,
	}, nil
}
