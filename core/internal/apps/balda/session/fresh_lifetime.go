package session

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/baldaworks/balda/core/internal/apps/balda/chatarchivecmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/sessioncmd"
	baldastate "github.com/baldaworks/balda/core/internal/apps/balda/state"
	"github.com/google/uuid"
	adksession "google.golang.org/adk/v2/session"
)

const baldaSessionIDStateKey = "balda_session_id"

// FreshLifetimeStatus is bounded command-neutral evidence for one local reset.
type FreshLifetimeStatus string

const (
	FreshLifetimeReset            FreshLifetimeStatus = "reset"
	FreshLifetimeConflict         FreshLifetimeStatus = "conflict"
	FreshLifetimeUnavailable      FreshLifetimeStatus = "unavailable"
	FreshLifetimeRecoveryRequired FreshLifetimeStatus = "recovery_required"
)

// FreshLifetimeRequest identifies one idempotent local lifetime rotation.
type FreshLifetimeRequest struct {
	OperationID string
	SessionID   string
	InputHash   string
}

// FreshLifetimeResult contains the bounded outcome and exact public receipt of
// a successfully published lifetime. It never exposes target-runtime identity.
type FreshLifetimeResult struct {
	Status     FreshLifetimeStatus
	Generation uint64
	Reason     baldastate.RuntimeOperationReason
	Activation *sessioncmd.Activation
}

// PreparedFreshLifetime owns one unpublished candidate reference until it is
// published or aborted. Only the plan that created the durable preparation may
// destructively roll it back; exact replay plans merely release their own ref.
type PreparedFreshLifetime struct {
	request          FreshLifetimeRequest
	operation        baldastate.RuntimeOperationRecord
	archiveToken     string
	ownsPreparation  bool
	incumbent        *RuntimeSlot
	candidate        *RuntimeSlot
	runtimeCandidate UnpublishedSessionRuntimeCandidate
	activation       *sessioncmd.Activation
	coldTopic        *TopicSession
	coldProviderID   string
	predecessor      *baldastate.SessionRecord
	settleOnce       sync.Once
	settleResult     FreshLifetimeResult
	settleErr        error
}

// PrepareFreshLifetime freezes and prepares an empty local ADK session inside
// the delivered TurnDispatcher replacement boundary.
func (m *Manager) PrepareFreshLifetime(ctx context.Context, request FreshLifetimeRequest) (*PreparedFreshLifetime, FreshLifetimeResult, error) {
	request.OperationID = strings.TrimSpace(request.OperationID)
	request.SessionID = strings.TrimSpace(request.SessionID)
	if m == nil || m.runtimeOperations == nil || m.archive == nil || m.agentBuilder == nil ||
		!validFreshLifetimeText(request.OperationID, 128) || !validFreshLifetimeText(request.SessionID, 256) ||
		!validModelInputHash(request.InputHash) {
		return nil, FreshLifetimeResult{Status: FreshLifetimeConflict, Reason: baldastate.RuntimeOperationReasonInvalid}, ErrRuntimePublicationInvalid
	}
	// Canceled requests still settle any durable preparation below. The
	// lifecycle guard fences shutdown without skipping that reconciliation.
	endLifecycle, err := m.beginLifecycleOperation(context.WithoutCancel(ctx))
	if err != nil {
		return nil, freshLifetimeUnavailable(), err
	}
	defer endLifecycle()

	unlockOperation := m.lockSessionOperation("\x00lifetime-operation:" + request.OperationID)
	defer unlockOperation()
	unlockSession := m.lockSessionOperation(request.SessionID)
	defer unlockSession()

	existing, found, err := m.readFreshLifetimeOperation(ctx, request.OperationID)
	if err != nil {
		m.fenceRuntimeRecovery(request.SessionID)
		result, resultErr := freshLifetimeRecoveryRequired()
		return nil, result, resultErr
	}
	if found && !sameFreshLifetimeRequest(existing, request) {
		return nil, FreshLifetimeResult{Status: FreshLifetimeConflict, Reason: baldastate.RuntimeOperationReasonInvalid}, nil
	}
	topic := m.activeTopicSession(request.SessionID)
	if found {
		switch existing.State {
		case baldastate.RuntimeOperationTerminal:
			if existing.Kind == string(baldastate.RuntimeOperationKindLifetimePreference) &&
				existing.Outcome == string(baldastate.RuntimeOperationOutcomeContextReset) &&
				!m.completeTerminalFreshLifetimePublication(ctx, existing, topic) {
				result, resultErr := freshLifetimeRecoveryRequired()
				return nil, result, resultErr
			}
			return nil, m.replayFreshLifetime(ctx, topic, existing), nil
		case baldastate.RuntimeOperationApplying:
			topic.fenceRuntimeRecovery()
			result, resultErr := freshLifetimeRecoveryRequired()
			return nil, result, resultErr
		case baldastate.RuntimeOperationPrepared:
		default:
			result, resultErr := freshLifetimeRecoveryRequired()
			return nil, result, resultErr
		}
	}
	if topic == nil {
		if found {
			result, resultErr := freshLifetimeRecoveryRequired()
			return nil, result, resultErr
		}
		return m.prepareColdFreshLifetime(ctx, request)
	}
	lease, err := topic.AcquireRuntime()
	if err != nil {
		result, resultErr := freshLifetimeRuntimeUnavailable(topic)
		return nil, result, resultErr
	}
	defer lease.Release()
	incumbent := lease.slot
	value := incumbent.value
	if value.runtime.SessionSvc == nil || value.session == nil || value.providerID == "" || value.archiveID == "" ||
		value.generation == math.MaxUint64 || value.runtime.RuntimeSnapshotID == "" {
		return nil, freshLifetimeUnavailable(), nil
	}
	if result, blocked := m.checkFreshLifetimePending(ctx, topic, value, existing, found); blocked {
		return nil, result, nil
	}
	if found && existing.Kind == string(baldastate.RuntimeOperationKindLifetime) {
		if existing.State != baldastate.RuntimeOperationPrepared || existing.ExpectedArchiveID != value.archiveID ||
			existing.ExpectedGeneration != value.generation || existing.TargetSnapshotID != value.runtime.RuntimeSnapshotID ||
			existing.TargetProviderBindingJSON != value.runtime.ProviderBindingJSON || existing.TargetModel != value.effectiveModel {
			topic.fenceRuntimeRecovery()
			result, resultErr := freshLifetimeRecoveryRequired()
			return nil, result, resultErr
		}
		archiveIntent, reserveErr := m.reserveFreshLifetimeArchive(ctx, topic, value, existing)
		if reserveErr != nil {
			return nil, freshLifetimeUnavailable(), nil
		}
		sess, sessionErr := m.ensureFreshLifetimeSession(ctx, topic, value, existing.TargetArchiveID)
		if sessionErr != nil {
			return nil, freshLifetimeUnavailable(), nil
		}
		candidate, candidateErr := incumbent.sharedLifetimeSuccessor(sess, existing.TargetArchiveID, string(baldastate.RuntimeOperationOutcomeContextReset))
		if candidateErr != nil {
			return nil, freshLifetimeUnavailable(), nil
		}
		return &PreparedFreshLifetime{
			request: request, operation: existing, archiveToken: archiveIntent.Token,
			incumbent: incumbent, candidate: candidate,
		}, FreshLifetimeResult{}, nil
	}
	recordCtx, cancelRecord := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
	record, recordFound, err := m.sessionStore.GetBySessionID(recordCtx, request.SessionID)
	cancelRecord()
	if err != nil || !recordFound || record.ArchiveID != value.archiveID || record.RuntimeGeneration != value.generation ||
		record.RuntimeSnapshotID != value.runtime.RuntimeSnapshotID || record.ProviderBindingJSON != value.runtime.ProviderBindingJSON {
		return nil, freshLifetimeUnavailable(), nil
	}
	operation := existing
	ownsPreparation := !found
	if !found {
		operation, err = m.selectFreshLifetimeIntent(ctx, request, record, topic.workspaceDir)
		if err != nil {
			return nil, freshLifetimeUnavailable(), err
		}
		operation, err = m.runtimeOperations.Begin(ctx, operation)
		if err != nil {
			operation, found, err = m.readFreshLifetimeOperation(ctx, request.OperationID)
			if err != nil {
				topic.fenceRuntimeRecovery()
				result, resultErr := freshLifetimeRecoveryRequired()
				return nil, result, resultErr
			}
			if !found {
				return nil, freshLifetimeUnavailable(), nil
			}
			if !sameFreshLifetimeRequest(operation, request) {
				return nil, FreshLifetimeResult{Status: FreshLifetimeConflict, Reason: baldastate.RuntimeOperationReasonInvalid}, nil
			}
		}
	}
	if operation.State == baldastate.RuntimeOperationTerminal {
		return nil, m.replayFreshLifetime(context.WithoutCancel(ctx), topic, operation), nil
	}
	if operation.State == baldastate.RuntimeOperationApplying {
		topic.fenceRuntimeRecovery()
		result, resultErr := freshLifetimeRecoveryRequired()
		return nil, result, resultErr
	}
	if operation.State != baldastate.RuntimeOperationPrepared || operation.TargetSnapshotID == "" ||
		operation.TargetArchiveID != deterministicFreshLifetimeID(request) || !freshLifetimeIncumbentRecordMatches(record, operation) {
		topic.fenceRuntimeRecovery()
		result, resultErr := freshLifetimeRecoveryRequired()
		return nil, result, resultErr
	}

	archiveIntent, err := m.reserveFreshLifetimeArchive(ctx, topic, value, operation)
	if err != nil {
		if !ownsPreparation {
			return nil, freshLifetimeUnavailable(), nil
		}
		return m.rollbackFreshLifetimePreparation(ctx, topic, value, operation, value.runtime.SessionSvc)
	}
	scoped, ok := m.runtimeManager.(UnpublishedSessionRuntimeManager)
	if !ok {
		if !ownsPreparation {
			return nil, freshLifetimeUnavailable(), nil
		}
		return m.rollbackFreshLifetimePreparation(ctx, topic, value, operation, value.runtime.SessionSvc)
	}
	runtimeCandidate, err := scoped.BuildUnpublishedSessionRuntime(ctx, SessionRuntimeRequest{
		Locator: topic.locator, UserID: value.userID, AgentSessionID: operation.TargetArchiveID,
		WorkspaceDir: topic.workspaceDir, RuntimeSnapshotID: operation.TargetSnapshotID,
		ProjectWorkspace:    m.projectWorkspace(topic.branchName),
		ProviderBindingJSON: operation.TargetProviderBindingJSON,
		ModelOverride:       cloneOptionalModel(operation.TargetRequestedModel),
	})
	if err != nil || runtimeCandidate == nil || runtimeCandidate.Runtime() == nil ||
		runtimeCandidate.ExpectedBaseToken() != value.runtime.RuntimeBaseToken ||
		runtimeCandidate.Runtime().RecipeModel != operation.TargetModel {
		if runtimeCandidate != nil {
			_ = runtimeCandidate.Abort(ctx)
		}
		if !ownsPreparation {
			return nil, freshLifetimeUnavailable(), nil
		}
		return m.rollbackFreshLifetimePreparation(ctx, topic, value, operation, value.runtime.SessionSvc)
	}
	sess, err := m.ensureFreshLifetimeSessionWithRuntime(ctx, topic, runtimeCandidate.Runtime(), value, operation.TargetArchiveID)
	if err != nil {
		if !ownsPreparation {
			_ = runtimeCandidate.Abort(ctx)
			return nil, freshLifetimeUnavailable(), nil
		}
		plan, result, rollbackErr := m.rollbackFreshLifetimePreparation(ctx, topic, value, operation, runtimeCandidate.Runtime().SessionSvc)
		if abortErr := runtimeCandidate.Abort(context.WithoutCancel(ctx)); abortErr != nil {
			result, resultErr := freshLifetimeRecoveryRequired()
			return nil, result, resultErr
		}
		return plan, result, rollbackErr
	}
	activation, err := buildActivationFromReceipt(
		topic,
		sessioncmd.ActivationCreated,
		runtimeCandidate.Runtime().PublicRuntimeMetadata,
		operation.TargetModel,
		sessioncmd.ConfigurationSummary{},
		nil,
	)
	if err != nil {
		if !ownsPreparation {
			_ = runtimeCandidate.Abort(ctx)
			return nil, freshLifetimeUnavailable(), nil
		}
		plan, result, rollbackErr := m.rollbackFreshLifetimePreparation(ctx, topic, value, operation, runtimeCandidate.Runtime().SessionSvc)
		if abortErr := runtimeCandidate.Abort(context.WithoutCancel(ctx)); abortErr != nil {
			result, resultErr := freshLifetimeRecoveryRequired()
			return nil, result, resultErr
		}
		return plan, result, rollbackErr
	}
	candidate, err := incumbent.independentLifetimeSuccessor(runtimeCandidate.Runtime(), sess, operation.TargetArchiveID, operation.TargetModel, string(baldastate.RuntimeOperationOutcomeContextReset))
	if err != nil {
		if !ownsPreparation {
			_ = runtimeCandidate.Abort(ctx)
			return nil, freshLifetimeUnavailable(), nil
		}
		plan, result, rollbackErr := m.rollbackFreshLifetimePreparation(ctx, topic, value, operation, runtimeCandidate.Runtime().SessionSvc)
		if abortErr := runtimeCandidate.Abort(context.WithoutCancel(ctx)); abortErr != nil {
			result, resultErr := freshLifetimeRecoveryRequired()
			return nil, result, resultErr
		}
		return plan, result, rollbackErr
	}
	return &PreparedFreshLifetime{
		request: request, operation: operation, archiveToken: archiveIntent.Token,
		ownsPreparation: ownsPreparation, incumbent: incumbent, candidate: candidate, runtimeCandidate: runtimeCandidate,
		activation: activation,
	}, FreshLifetimeResult{}, nil
}

func (m *Manager) completeTerminalFreshLifetimePublication(ctx context.Context, operation baldastate.RuntimeOperationRecord, topic *TopicSession) bool {
	if topic == nil || !m.freshLifetimeDurableTargetMatches(ctx, operation) {
		return topic == nil
	}
	value, ok := topic.runtimeValue()
	if !ok || !freshLifetimeActiveTargetMatches(value, operation) {
		return false
	}
	scoped, ok := m.runtimeManager.(UnpublishedSessionRuntimeManager)
	if !ok {
		return true
	}
	candidate, adopted := scoped.AdoptPromotedSessionRuntime(operation.SessionID, 0, SessionRuntimeRequest{
		Locator: topic.locator, UserID: value.userID, AgentSessionID: operation.TargetArchiveID,
		WorkspaceDir: topic.workspaceDir, RuntimeSnapshotID: operation.TargetSnapshotID,
		ProjectWorkspace:    m.projectWorkspace(topic.branchName),
		ProviderBindingJSON: operation.TargetProviderBindingJSON,
		ModelOverride:       cloneOptionalModel(operation.TargetRequestedModel), ExpectedRecipeModel: operation.TargetModel,
		RecoveryFence: true,
	})
	if !adopted {
		return scoped.CompleteSessionRuntimeRecovery(operation.SessionID, value.runtime.RuntimeBaseToken) == nil
	}
	if !freshLifetimeRuntimeMatchesSlot(candidate.Runtime(), topic.runtime) {
		return false
	}
	candidate.MarkPublished()
	if candidate.CompletePublication() != nil {
		return false
	}
	topic.runtimeMu.RLock()
	recoveryRequired := topic.recoveryRequired
	topic.runtimeMu.RUnlock()
	return !recoveryRequired || topic.completeRecoveredRuntime(
		topic.runtime,
		operation.TargetArchiveID,
		operation.ExpectedGeneration+1,
	)
}

func (m *Manager) checkFreshLifetimePending(
	ctx context.Context,
	topic *TopicSession,
	value runtimeSlotValue,
	existing baldastate.RuntimeOperationRecord,
	found bool,
) (FreshLifetimeResult, bool) {
	checkCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
	defer cancel()
	pending, err := m.archive.Pending(checkCtx, topic.locator.IntegrationID, topic.locator.ChannelType, topic.locator.AddressKey)
	switch {
	case errors.Is(err, chatarchivecmd.ErrNotFound):
		return FreshLifetimeResult{}, false
	case err != nil:
		return freshLifetimeUnavailable(), true
	case found && existing.State == baldastate.RuntimeOperationPrepared &&
		pending.Token == deterministicFreshLifetimeArchiveToken(existing.OperationID) &&
		freshLifetimeArchiveIntentMatches(pending, existing, m.sessionRecordFromValue(topic, baldastate.SessionStatusActive, value)):
		return FreshLifetimeResult{}, false
	default:
		return FreshLifetimeResult{Status: FreshLifetimeConflict, Reason: baldastate.RuntimeOperationReasonInvalid}, true
	}
}

// PublishFreshLifetime commits one already prepared local lifetime. The caller
// must hold the delivered TurnDispatcher replacement boundary.
func (m *Manager) PublishFreshLifetime(ctx context.Context, prepared *PreparedFreshLifetime) (FreshLifetimeResult, error) {
	if m == nil || prepared == nil || (prepared.predecessor == nil && (prepared.incumbent == nil || prepared.candidate == nil)) {
		return FreshLifetimeResult{Status: FreshLifetimeConflict, Reason: baldastate.RuntimeOperationReasonInvalid}, ErrRuntimePublicationInvalid
	}
	prepared.settleOnce.Do(func() {
		prepared.settleResult, prepared.settleErr = m.publishFreshLifetime(ctx, prepared)
	})
	return cloneFreshLifetimeResult(prepared.settleResult), prepared.settleErr
}

func (m *Manager) publishFreshLifetime(ctx context.Context, prepared *PreparedFreshLifetime) (result FreshLifetimeResult, resultErr error) {
	published := false
	defer func() {
		if published {
			return
		}
		if err := m.releaseFreshLifetimeCandidate(ctx, prepared); err != nil {
			m.fenceRuntimeRecovery(prepared.request.SessionID)
			result, resultErr = freshLifetimeRecoveryRequired()
		}
	}()
	if prepared.predecessor != nil {
		endLifecycle, err := m.beginLifecycleOperation(context.WithoutCancel(ctx))
		if err != nil {
			return freshLifetimeUnavailable(), err
		}
		defer endLifecycle()
	}
	request := prepared.request
	unlockOperation := m.lockSessionOperation("\x00lifetime-operation:" + request.OperationID)
	defer unlockOperation()
	unlockSession := m.lockSessionOperation(request.SessionID)
	defer unlockSession()

	topic := m.activeTopicSession(request.SessionID)
	if topic == nil && prepared.coldTopic != nil {
		topic = prepared.coldTopic
	}
	if topic == nil {
		return freshLifetimeRecoveryRequired()
	}
	operation, found, err := m.runtimeOperations.Get(ctx, request.OperationID)
	if err != nil || !found || !sameFreshLifetimeRequest(operation, request) {
		topic.fenceRuntimeRecovery()
		return freshLifetimeRecoveryRequired()
	}
	if operation.State == baldastate.RuntimeOperationTerminal {
		return m.replayFreshLifetime(ctx, topic, operation), nil
	}
	if operation.State == baldastate.RuntimeOperationPrepared {
		if err := m.runtimeOperations.MarkApplying(ctx, operation.OperationID, operation.InputHash); err != nil {
			operation, found, err = m.runtimeOperations.Get(ctx, operation.OperationID)
			if err != nil || !found || !sameFreshLifetimeRequest(operation, request) || operation.State != baldastate.RuntimeOperationApplying {
				if topic != nil {
					topic.fenceRuntimeRecovery()
				}
				return freshLifetimeRecoveryRequired()
			}
		} else {
			operation.State = baldastate.RuntimeOperationApplying
		}
	}
	if prepared.predecessor != nil {
		return m.publishColdFreshLifetime(ctx, prepared, operation)
	}
	legacy := operation.Kind == string(baldastate.RuntimeOperationKindLifetime)
	candidateMatches := legacyFreshLifetimeCandidateMatches(prepared.incumbent, prepared.candidate, operation)
	if !legacy {
		candidateMatches = freshLifetimeCandidateMatches(prepared.incumbent, prepared.candidate, operation)
	}
	guardMatches := topic.matchesRuntimeGuard(prepared.incumbent, operation.ExpectedArchiveID, operation.ExpectedGeneration)
	if operation.State != baldastate.RuntimeOperationApplying ||
		!guardMatches ||
		!candidateMatches ||
		(!legacy && (prepared.runtimeCandidate == nil || prepared.runtimeCandidate.ClaimForPublication() != nil)) ||
		!prepared.candidate.claimPublication() {
		topic.fenceRuntimeRecovery()
		return freshLifetimeRecoveryRequired()
	}

	live := m.sessionRecordFromValue(topic, baldastate.SessionStatusActive, prepared.candidate.value)
	if !legacy {
		live.RequestedModel = cloneOptionalModel(operation.TargetRequestedModel)
	}
	if _, err := m.archive.Activate(ctx, prepared.archiveToken, &live); err != nil &&
		!m.freshLifetimeDurableTargetMatches(ctx, operation) {
		prepared.candidate.releasePublicationClaim(false)
		topic.fenceRuntimeRecovery()
		return freshLifetimeRecoveryRequired()
	}
	if legacy {
		terminal, ok := m.finalizeFreshLifetime(ctx, operation)
		if !ok || !isPublicationTerminal(terminal, operation, baldastate.RuntimeOperationOutcomeContextReset, "") ||
			!topic.swapRuntime(prepared.incumbent, prepared.candidate, operation.ExpectedArchiveID, operation.ExpectedGeneration) {
			prepared.candidate.releasePublicationClaim(false)
			topic.fenceRuntimeRecovery()
			return freshLifetimeRecoveryRequired()
		}
		prepared.candidate.releasePublicationClaim(true)
		published = true
		prepared.incumbent.beginDrain()
		return FreshLifetimeResult{
			Status: FreshLifetimeReset, Generation: operation.ExpectedGeneration + 1,
			Activation: prepared.activation.Clone(),
		}, nil
	}
	if !legacy && prepared.runtimeCandidate.Promote() != nil {
		prepared.candidate.releasePublicationClaim(false)
		topic.fenceRuntimeRecovery()
		return freshLifetimeRecoveryRequired()
	}
	if !m.publishFreshLifetimeSlot(topic, prepared, operation) {
		// The base is already promoted and remains protected by its barrier.
		// Retain its owner for forward recovery; abort must not erase it.
		prepared.candidate.releasePublicationClaim(true)
		published = true
		topic.fenceRuntimeRecovery()
		return freshLifetimeRecoveryRequired()
	}
	prepared.candidate.releasePublicationClaim(true)
	if !legacy {
		prepared.runtimeCandidate.MarkPublished()
	}
	published = true
	if prepared.incumbent != nil {
		prepared.incumbent.beginDrain()
	}
	terminal, ok := m.finalizeFreshLifetime(ctx, operation)
	if !ok || !isPublicationTerminal(terminal, operation, baldastate.RuntimeOperationOutcomeContextReset, "") {
		topic.fenceRuntimeRecovery()
		return freshLifetimeRecoveryRequired()
	}
	if prepared.runtimeCandidate.CompletePublication() != nil {
		topic.fenceRuntimeRecovery()
		return freshLifetimeRecoveryRequired()
	}
	return FreshLifetimeResult{
		Status: FreshLifetimeReset, Generation: operation.ExpectedGeneration + 1,
		Activation: prepared.activation.Clone(),
	}, nil
}

func (m *Manager) publishColdFreshLifetime(
	ctx context.Context,
	prepared *PreparedFreshLifetime,
	operation baldastate.RuntimeOperationRecord,
) (FreshLifetimeResult, error) {
	if operation.State != baldastate.RuntimeOperationApplying || prepared.predecessor == nil ||
		!m.coldFreshLifetimeGuard(ctx, *prepared.predecessor, operation) {
		return freshLifetimeRecoveryRequired()
	}
	service, appName, userID, ok := m.freshLifetimeRecoveryService(operation.SessionID, *prepared.predecessor)
	if !ok {
		return freshLifetimeRecoveryRequired()
	}
	response, err := service.Get(ctx, &adksession.GetRequest{
		AppName: appName, UserID: userID, SessionID: operation.TargetArchiveID,
	})
	if err != nil || response == nil || !freshLifetimeSessionMatches(
		response.Session, appName, userID, operation.TargetArchiveID, operation.SessionID,
	) {
		return freshLifetimeRecoveryRequired()
	}
	live := freshLifetimeTargetRecord(*prepared.predecessor, operation)
	if _, err := m.archive.Activate(ctx, prepared.archiveToken, &live); err != nil &&
		!m.freshLifetimeDurableTargetMatches(ctx, operation) {
		return freshLifetimeRecoveryRequired()
	}
	terminal, finalized := m.finalizeFreshLifetime(ctx, operation)
	if !finalized || !isPublicationTerminal(
		terminal, operation, baldastate.RuntimeOperationOutcomeContextReset, "",
	) {
		return freshLifetimeRecoveryRequired()
	}
	return FreshLifetimeResult{
		Status: FreshLifetimeReset, Generation: operation.ExpectedGeneration + 1,
		Activation: prepared.activation.Clone(),
	}, nil
}

// AbortFreshLifetime safely abandons a prepared candidate before the
// replacement boundary has begun.
func (m *Manager) AbortFreshLifetime(ctx context.Context, prepared *PreparedFreshLifetime) (FreshLifetimeResult, error) {
	if m == nil || prepared == nil {
		return FreshLifetimeResult{Status: FreshLifetimeConflict, Reason: baldastate.RuntimeOperationReasonInvalid}, ErrRuntimePublicationInvalid
	}
	prepared.settleOnce.Do(func() {
		prepared.settleResult, prepared.settleErr = m.abortFreshLifetime(ctx, prepared)
	})
	return cloneFreshLifetimeResult(prepared.settleResult), prepared.settleErr
}

func cloneFreshLifetimeResult(result FreshLifetimeResult) FreshLifetimeResult {
	result.Activation = result.Activation.Clone()
	return result
}

func (m *Manager) abortFreshLifetime(ctx context.Context, prepared *PreparedFreshLifetime) (result FreshLifetimeResult, resultErr error) {
	defer func() {
		if err := m.releaseFreshLifetimeCandidate(ctx, prepared); err != nil {
			m.fenceRuntimeRecovery(prepared.request.SessionID)
			result, resultErr = freshLifetimeRecoveryRequired()
		}
	}()
	unlockOperation := m.lockSessionOperation("\x00lifetime-operation:" + prepared.request.OperationID)
	defer unlockOperation()
	unlockSession := m.lockSessionOperation(prepared.request.SessionID)
	defer unlockSession()
	if !prepared.ownsPreparation {
		operation, found, err := m.readFreshLifetimeOperation(ctx, prepared.request.OperationID)
		if err != nil || !found || !sameFreshLifetimeRequest(operation, prepared.request) {
			return freshLifetimeUnavailable(), nil
		}
		if operation.State == baldastate.RuntimeOperationTerminal {
			return m.replayFreshLifetime(context.WithoutCancel(ctx), m.activeTopicSession(prepared.request.SessionID), operation), nil
		}
		return freshLifetimeUnavailable(), nil
	}
	operation, found, err := m.readFreshLifetimeOperation(ctx, prepared.request.OperationID)
	if err != nil || !found || !sameFreshLifetimeRequest(operation, prepared.request) {
		m.fenceRuntimeRecovery(prepared.request.SessionID)
		return freshLifetimeRecoveryRequired()
	}
	topic := m.activeTopicSession(prepared.request.SessionID)
	if operation.State == baldastate.RuntimeOperationTerminal {
		return m.replayFreshLifetime(context.WithoutCancel(ctx), topic, operation), nil
	}
	if operation.State != baldastate.RuntimeOperationPrepared || (topic == nil && prepared.predecessor == nil) {
		m.fenceRuntimeRecovery(prepared.request.SessionID)
		return freshLifetimeRecoveryRequired()
	}
	if prepared.predecessor != nil {
		service, appName, _, ok := m.freshLifetimeRecoveryService(operation.SessionID, *prepared.predecessor)
		if !ok {
			return freshLifetimeRecoveryRequired()
		}
		_, result, err = m.rollbackFreshLifetimeRecord(ctx, *prepared.predecessor, operation, service, appName)
		if err == nil {
			m.endSessionHooksForRuntime(context.WithoutCancel(ctx), prepared.coldTopic, operation.TargetArchiveID, prepared.coldProviderID)
		}
		return result, err
	}
	service := prepared.incumbent.value.runtime.SessionSvc
	if prepared.runtimeCandidate != nil && prepared.runtimeCandidate.Runtime() != nil {
		service = prepared.runtimeCandidate.Runtime().SessionSvc
	}
	_, result, err = m.rollbackFreshLifetimePreparation(ctx, topic, prepared.incumbent.value, operation, service)
	return result, err
}

func (m *Manager) selectFreshLifetimeIntent(ctx context.Context, request FreshLifetimeRequest, record baldastate.SessionRecord, workspace string) (baldastate.RuntimeOperationRecord, error) {
	selector, ok := m.runtimeManager.(currentSessionRuntimeSelector)
	if !ok {
		return baldastate.RuntimeOperationRecord{}, ErrRuntimeUnavailable
	}
	snapshot, err := selector.CurrentSessionSnapshot(ctx, workspace)
	if err != nil {
		return baldastate.RuntimeOperationRecord{}, err
	}
	if strings.TrimSpace(snapshot) == "" {
		return baldastate.RuntimeOperationRecord{}, ErrRuntimeUnavailable
	}
	binding, model, err := selector.CurrentSessionProvider(ctx)
	if err != nil {
		return baldastate.RuntimeOperationRecord{}, err
	}
	at := m.currentTime().UTC()
	return baldastate.RuntimeOperationRecord{
		OperationID: request.OperationID, SessionID: request.SessionID, InputHash: request.InputHash,
		Kind: string(baldastate.RuntimeOperationKindLifetimePreference), State: baldastate.RuntimeOperationPrepared,
		ExpectedArchiveID: record.ArchiveID, ExpectedGeneration: record.RuntimeGeneration,
		ExpectedProviderBindingJSON: record.ProviderBindingJSON, ExpectedEffectiveModel: record.EffectiveModel,
		TargetArchiveID: deterministicFreshLifetimeID(request), TargetSnapshotID: snapshot, TargetProviderBindingJSON: binding, TargetModel: model,
		CreatedAt: at, UpdatedAt: at,
	}, nil
}

func deterministicFreshLifetimeID(request FreshLifetimeRequest) string {
	name := request.SessionID + "\x00" + request.OperationID + "\x00" + request.InputHash
	return uuid.NewSHA1(uuid.NameSpaceOID, []byte(name)).String()
}

func deterministicFreshLifetimeArchiveToken(operationID string) string {
	return uuid.NewSHA1(uuid.NameSpaceOID, []byte(operationID+"\x00archive")).String()
}

func sameFreshLifetimeRequest(operation baldastate.RuntimeOperationRecord, request FreshLifetimeRequest) bool {
	return operation.OperationID == request.OperationID && operation.SessionID == request.SessionID &&
		operation.InputHash == request.InputHash &&
		(operation.Kind == string(baldastate.RuntimeOperationKindLifetime) || operation.Kind == string(baldastate.RuntimeOperationKindLifetimePreference)) &&
		operation.TargetArchiveID == deterministicFreshLifetimeID(request)
}

func (m *Manager) reserveFreshLifetimeArchive(ctx context.Context, topic *TopicSession, value runtimeSlotValue, operation baldastate.RuntimeOperationRecord) (chatarchivecmd.Intent, error) {
	old, err := m.archive.Get(ctx, value.archiveID)
	if err != nil || old.Status != chatarchivecmd.StatusActive || old.StableID != topic.sessionID ||
		old.RuntimeID != value.sessionID || old.Location.Channel != topic.locator.ChannelType || old.Location.IntegrationID != topic.locator.IntegrationID || old.Location.AddressKey != topic.locator.AddressKey {
		return chatarchivecmd.Intent{}, chatarchivecmd.ErrConflict
	}
	return m.beginFreshLifetimeArchive(ctx, old, operation)
}

func (m *Manager) beginFreshLifetimeArchive(ctx context.Context, old chatarchivecmd.Session, operation baldastate.RuntimeOperationRecord) (chatarchivecmd.Intent, error) {
	now := operation.CreatedAt.UTC()
	target := old
	target.ID = operation.TargetArchiveID
	target.RuntimeID = operation.TargetArchiveID
	target.Status = ""
	target.StartedAt = now
	target.ObservedAt = now
	target.EndedAt = time.Time{}
	target.EndReason = ""
	target.CoverageStart = time.Time{}
	target.PredecessorID = old.ID
	target.BootID = m.bootID
	intent := chatarchivecmd.Intent{
		Token: deterministicFreshLifetimeArchiveToken(operation.OperationID),
		Kind:  chatarchivecmd.KindFresh, Session: target, OldID: old.ID, Reason: string(BoundaryReasonReset), At: now,
	}
	return m.archive.Begin(ctx, intent)
}

func (m *Manager) readFreshLifetimeOperation(ctx context.Context, operationID string) (baldastate.RuntimeOperationRecord, bool, error) {
	operation, found, err := m.runtimeOperations.Get(ctx, operationID)
	if err == nil {
		return operation, found, nil
	}
	resolutionCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
	defer cancel()
	return m.runtimeOperations.Get(resolutionCtx, operationID)
}

func (m *Manager) rollbackFreshLifetimePreparation(
	ctx context.Context,
	topic *TopicSession,
	value runtimeSlotValue,
	operation baldastate.RuntimeOperationRecord,
	service adksession.Service,
) (*PreparedFreshLifetime, FreshLifetimeResult, error) {
	return m.rollbackFreshLifetimeRecord(ctx, m.sessionRecordFromValue(topic, baldastate.SessionStatusActive, value), operation, service, value.appName)
}

func (m *Manager) rollbackFreshLifetimeRecord(ctx context.Context, record baldastate.SessionRecord, operation baldastate.RuntimeOperationRecord, service adksession.Service, appName string) (*PreparedFreshLifetime, FreshLifetimeResult, error) {
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
	defer cancel()
	current, found, err := m.runtimeOperations.Get(cleanupCtx, operation.OperationID)
	if err != nil || !found || !samePublicationIntent(current, operation) ||
		current.State != baldastate.RuntimeOperationPrepared {
		m.fenceRuntimeRecovery(record.SessionID)
		result, resultErr := freshLifetimeRecoveryRequired()
		return nil, result, resultErr
	}
	if err := m.deletePreparedFreshSession(cleanupCtx, service, appName, record.UserID, current); err != nil {
		m.fenceRuntimeRecovery(record.SessionID)
		result, resultErr := freshLifetimeRecoveryRequired()
		return nil, result, resultErr
	}
	pending, err := m.archive.Pending(cleanupCtx, record.IntegrationID, record.ChannelType, record.AddressKey)
	switch {
	case err == nil:
		if pending.Token != deterministicFreshLifetimeArchiveToken(current.OperationID) ||
			!freshLifetimeArchiveIntentMatches(pending, current, record) ||
			m.archive.Complete(cleanupCtx, pending.Token, chatarchivecmd.OutcomeAborted) != nil {
			m.fenceRuntimeRecovery(record.SessionID)
			result, resultErr := freshLifetimeRecoveryRequired()
			return nil, result, resultErr
		}
	case errors.Is(err, chatarchivecmd.ErrNotFound):
	default:
		m.fenceRuntimeRecovery(record.SessionID)
		result, resultErr := freshLifetimeRecoveryRequired()
		return nil, result, resultErr
	}
	reason := baldastate.RuntimeOperationReasonUnavailable
	if errors.Is(ctx.Err(), context.Canceled) {
		reason = baldastate.RuntimeOperationReasonCanceled
	} else if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		reason = baldastate.RuntimeOperationReasonDeadlineExceeded
	}
	if _, ok := m.finalizeFreshLifetimeAbortedWithReason(cleanupCtx, current, reason); !ok {
		m.fenceRuntimeRecovery(record.SessionID)
		result, resultErr := freshLifetimeRecoveryRequired()
		return nil, result, resultErr
	}
	return nil, FreshLifetimeResult{Status: FreshLifetimeUnavailable, Reason: reason}, nil
}

func (m *Manager) releaseFreshLifetimeCandidate(ctx context.Context, prepared *PreparedFreshLifetime) error {
	if prepared == nil || prepared.candidate == nil {
		return nil
	}
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
	defer cancel()
	err := prepared.candidate.abortUnpublished(cleanupCtx)
	if prepared.runtimeCandidate != nil {
		err = errors.Join(err, prepared.runtimeCandidate.Abort(cleanupCtx))
	}
	return err
}

func (m *Manager) ensureFreshLifetimeSession(ctx context.Context, topic *TopicSession, value runtimeSlotValue, targetID string) (adksession.Session, error) {
	return m.ensureFreshLifetimeSessionWithRuntime(ctx, topic, &value.runtime, value, targetID)
}

func (m *Manager) ensureFreshLifetimeSessionWithRuntime(ctx context.Context, topic *TopicSession, runtime *BuiltRuntime, value runtimeSlotValue, targetID string) (adksession.Session, error) {
	if runtime == nil || runtime.SessionSvc == nil {
		return nil, fmt.Errorf("%w: runtime session service unavailable", ErrRuntimeUnavailable)
	}
	request := &adksession.GetRequest{AppName: value.appName, UserID: value.userID, SessionID: targetID}
	response, err := runtime.SessionSvc.Get(ctx, request)
	if errors.Is(err, adksession.ErrNotFound) {
		_, createErr := m.agentBuilder.CreateFreshRuntimeSession(
			ctx, runtime, runtime.ProviderID, value.userID, targetID, topic.workspaceDir,
			RuntimeSessionContext{ArchiveID: targetID, BaldaSessionID: topic.sessionID, SessionBranch: topic.branchName},
		)
		response, err = runtime.SessionSvc.Get(ctx, request)
		if err != nil && createErr != nil {
			return nil, fmt.Errorf("%w: create fresh runtime session: %w", ErrRuntimeUnavailable, createErr)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("%w: load fresh runtime session: %w", ErrRuntimeUnavailable, err)
	}
	if response == nil || !freshLifetimeSessionMatches(response.Session, value.appName, value.userID, targetID, topic.sessionID) {
		return nil, fmt.Errorf("%w: fresh runtime session identity mismatch", ErrRuntimeUnavailable)
	}
	return response.Session, nil
}

func freshLifetimeSessionMatches(sess adksession.Session, appName, userID, runtimeID, stableID string) bool {
	return freshLifetimeSessionIdentityMatches(sess, appName, userID, runtimeID, stableID) &&
		sess.Events() != nil && sess.Events().Len() == 0
}

func freshLifetimeSessionIdentityMatches(sess adksession.Session, appName, userID, runtimeID, stableID string) bool {
	return sess != nil && sess.AppName() == appName && sess.UserID() == userID && sess.ID() == runtimeID &&
		archiveStateString(sess, chatarchivecmd.EpochStateKey) == runtimeID &&
		archiveStateString(sess, baldaSessionIDStateKey) == stableID
}

func freshLifetimeCandidateMatches(incumbent, candidate *RuntimeSlot, operation baldastate.RuntimeOperationRecord) bool {
	if incumbent == nil || candidate == nil || !runtimeCandidateMatches(incumbent, candidate, operation, baldastate.RuntimeOperationOutcomeContextReset) {
		return false
	}
	left, right := incumbent.value, candidate.value
	return right.runtime.RuntimeBaseToken != 0 && right.runtime.RuntimeBaseToken != left.runtime.RuntimeBaseToken &&
		right.runtime.RuntimeSnapshotID == operation.TargetSnapshotID &&
		right.runtime.ProviderBindingJSON == operation.TargetProviderBindingJSON &&
		right.runtime.RecipeModel == operation.TargetModel && right.runtime.ProviderID == right.providerID &&
		right.sessionID == operation.TargetArchiveID && right.appName == left.appName && right.userID == left.userID &&
		freshLifetimeSessionMatches(right.session, left.appName, left.userID, operation.TargetArchiveID, operation.SessionID)
}

func legacyFreshLifetimeCandidateMatches(incumbent, candidate *RuntimeSlot, operation baldastate.RuntimeOperationRecord) bool {
	if incumbent == nil || candidate == nil || !runtimeCandidateMatches(incumbent, candidate, operation, baldastate.RuntimeOperationOutcomeContextReset) {
		return false
	}
	left, right := incumbent.value, candidate.value
	return sameIdentityObject(left.runtime.Agent, right.runtime.Agent) &&
		sameIdentityObject(left.runtime.Runner, right.runtime.Runner) &&
		sameIdentityObject(left.runtime.SessionSvc, right.runtime.SessionSvc) &&
		sameIdentityObject(left.runtime.SessionControl, right.runtime.SessionControl) &&
		right.providerID == left.providerID && right.sessionID == operation.TargetArchiveID &&
		freshLifetimeSessionMatches(right.session, left.appName, left.userID, operation.TargetArchiveID, operation.SessionID)
}

func (m *Manager) finalizeFreshLifetime(ctx context.Context, operation baldastate.RuntimeOperationRecord) (baldastate.RuntimeOperationRecord, bool) {
	at := m.currentTime().UTC()
	if operation.UpdatedAt.After(at) {
		at = operation.UpdatedAt
	}
	terminal, err := m.runtimeOperations.Finalize(ctx, baldastate.RuntimeOperationFinalization{
		OperationID: operation.OperationID, InputHash: operation.InputHash,
		Outcome: baldastate.RuntimeOperationOutcomeContextReset, At: at,
	})
	if err == nil {
		return terminal, m.freshLifetimeDurableTargetMatches(ctx, operation)
	}
	terminal, found, getErr := m.runtimeOperations.Get(ctx, operation.OperationID)
	return terminal, getErr == nil && found && isPublicationTerminal(terminal, operation, baldastate.RuntimeOperationOutcomeContextReset, "") &&
		m.freshLifetimeDurableTargetMatches(ctx, operation)
}

func (m *Manager) finalizeFreshLifetimeAbortedWithReason(
	ctx context.Context,
	operation baldastate.RuntimeOperationRecord,
	reason baldastate.RuntimeOperationReason,
) (baldastate.RuntimeOperationRecord, bool) {
	at := m.currentTime().UTC()
	if operation.UpdatedAt.After(at) {
		at = operation.UpdatedAt
	}
	terminal, err := m.runtimeOperations.Finalize(ctx, baldastate.RuntimeOperationFinalization{
		OperationID: operation.OperationID, InputHash: operation.InputHash,
		Outcome: baldastate.RuntimeOperationOutcomeAborted, ReasonCode: reason, At: at,
	})
	return terminal, err == nil && isPublicationTerminal(terminal, operation, baldastate.RuntimeOperationOutcomeAborted, reason)
}

func (m *Manager) freshLifetimeDurableTargetMatches(ctx context.Context, operation baldastate.RuntimeOperationRecord) bool {
	record, found, err := m.sessionStore.GetBySessionID(ctx, operation.SessionID)
	if err != nil || !found {
		return false
	}
	return record.ArchiveID == operation.TargetArchiveID && record.RuntimeGeneration == operation.ExpectedGeneration+1 &&
		record.RuntimeSnapshotID == operation.TargetSnapshotID && record.ProviderBindingJSON == operation.TargetProviderBindingJSON &&
		sameOptionalModel(record.RequestedModel, operation.TargetRequestedModel) &&
		record.EffectiveModel == operation.TargetModel && record.RuntimeOutcome == string(baldastate.RuntimeOperationOutcomeContextReset)
}

// ResolveFreshLifetimeResult reads durable replay evidence without preparing a candidate.
func (m *Manager) ResolveFreshLifetimeResult(ctx context.Context, request FreshLifetimeRequest) (FreshLifetimeResult, bool, error) {
	request.OperationID = strings.TrimSpace(request.OperationID)
	request.SessionID = strings.TrimSpace(request.SessionID)
	if m == nil || m.runtimeOperations == nil || !validFreshLifetimeText(request.OperationID, 128) ||
		!validFreshLifetimeText(request.SessionID, 256) || !validModelInputHash(request.InputHash) {
		return FreshLifetimeResult{Status: FreshLifetimeConflict}, false, ErrRuntimePublicationInvalid
	}
	unlock := m.lockSessionOperation("\x00lifetime-operation:" + request.OperationID)
	defer unlock()
	unlockSession := m.lockSessionOperation(request.SessionID)
	defer unlockSession()
	operation, found, err := m.readFreshLifetimeOperation(ctx, request.OperationID)
	if err != nil {
		result, resultErr := freshLifetimeRecoveryRequired()
		return result, true, resultErr
	}
	if !found {
		return FreshLifetimeResult{}, false, nil
	}
	if !sameFreshLifetimeRequest(operation, request) {
		return FreshLifetimeResult{Status: FreshLifetimeConflict}, true, nil
	}
	if operation.State != baldastate.RuntimeOperationTerminal {
		result, resultErr := freshLifetimeRecoveryRequired()
		return result, true, resultErr
	}
	return m.replayFreshLifetime(ctx, m.activeTopicSession(request.SessionID), operation), true, nil
}

func (m *Manager) replayFreshLifetime(ctx context.Context, topic *TopicSession, operation baldastate.RuntimeOperationRecord) FreshLifetimeResult {
	if operation.Outcome == string(baldastate.RuntimeOperationOutcomeContextReset) && m.freshLifetimeDurableTargetMatches(ctx, operation) {
		var activation *sessioncmd.Activation
		var err error
		if topic != nil {
			activation, err = m.buildActivation(topic, sessioncmd.ActivationCreated, nil)
		} else {
			record, found, recordErr := m.sessionStore.GetBySessionID(ctx, operation.SessionID)
			switch {
			case recordErr == nil && found && m.freshLifetimeArchiveTargetMatches(ctx, operation, record):
				agentName := strings.TrimSpace(record.AgentName)
				if agentName == "" {
					agentName = defaultSessionLabel
				}
				configuration, configurationErr := decodeConfigurationSummary(
					operation.TargetConfigurationSummaryJSON, operation.TargetRequestedModel,
				)
				if configurationErr != nil {
					err = configurationErr
					break
				}
				activation, err = buildActivationFromReceipt(
					&TopicSession{sessionID: record.SessionID, agentName: agentName},
					sessioncmd.ActivationCreated,
					sessioncmd.PublicRuntimeMetadata{},
					"",
					configuration,
					nil,
				)
			case recordErr != nil:
				err = recordErr
			default:
				err = ErrNoPersistedSession
			}
		}
		if err == nil {
			return FreshLifetimeResult{
				Status: FreshLifetimeReset, Generation: operation.ExpectedGeneration + 1,
				Activation: activation,
			}
		}
	}
	if operation.Outcome == string(baldastate.RuntimeOperationOutcomeAborted) {
		return freshLifetimeUnavailable()
	}
	if topic != nil {
		topic.fenceRuntimeRecovery()
	}
	result, _ := freshLifetimeRecoveryRequired()
	return result
}

func (m *Manager) deletePreparedFreshSession(ctx context.Context, service adksession.Service, appName, userID string, operation baldastate.RuntimeOperationRecord) error {
	response, err := service.Get(ctx, &adksession.GetRequest{AppName: appName, UserID: userID, SessionID: operation.TargetArchiveID})
	if errors.Is(err, adksession.ErrNotFound) {
		return nil
	}
	if err != nil || response == nil || !freshLifetimeSessionMatches(response.Session, appName, userID, operation.TargetArchiveID, operation.SessionID) {
		return ErrRuntimeRecoveryRequired
	}
	return service.Delete(ctx, &adksession.DeleteRequest{AppName: appName, UserID: userID, SessionID: operation.TargetArchiveID})
}

func validFreshLifetimeText(value string, limit int) bool {
	return value != "" && len(value) <= limit && utf8.ValidString(value) && strings.TrimSpace(value) == value &&
		!strings.ContainsAny(value, "\r\n\x00")
}

func freshLifetimeUnavailable() FreshLifetimeResult {
	return FreshLifetimeResult{Status: FreshLifetimeUnavailable, Reason: baldastate.RuntimeOperationReasonUnavailable}
}

func freshLifetimeRuntimeUnavailable(topic *TopicSession) (FreshLifetimeResult, error) {
	if topic != nil {
		topic.runtimeMu.RLock()
		recovery := topic.recoveryRequired
		topic.runtimeMu.RUnlock()
		if recovery {
			return freshLifetimeRecoveryRequired()
		}
	}
	return freshLifetimeUnavailable(), nil
}

func freshLifetimeRecoveryRequired() (FreshLifetimeResult, error) {
	return FreshLifetimeResult{Status: FreshLifetimeRecoveryRequired, Reason: baldastate.RuntimeOperationReasonUnavailable}, ErrRuntimeRecoveryRequired
}
