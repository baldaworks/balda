// Package ingressapp owns provider-neutral conversational intake settlement.
package ingressapp

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/baldaworks/balda/core/internal/apps/balda/agentcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/chatarchivecmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/runtimecatalogcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/sessioncmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/turncmd"
	"github.com/baldaworks/go-actorlayer"
	actortransport "github.com/baldaworks/go-actorlayer/transport"
	"github.com/rs/zerolog"
)

const (
	ReasonAccepted            = "accepted"
	ReasonInvalidInbound      = "invalid_inbound"
	ReasonEmptyInbound        = "empty_inbound"
	ReasonUnauthorized        = "unauthorized"
	ReasonSessionRejected     = "session_rejected"
	ReasonProviderUnavailable = "provider_unavailable"
	ReasonDispatchFailed      = "dispatch_failed"
)

// Authorization is the provider-neutral result of an access check.
type Authorization struct {
	Allowed bool
	Reason  string
}

// InboundContext is the minimum safe identity exposed to access and session
// precondition ports. Message text and attachments remain inside the use case.
type InboundContext struct {
	IntegrationID string
	InboundID     turncmd.InboundID
	SessionID     string
	ChannelType   string
	AddressKey    string
	AddressJSON   string
	UserID        string
	TopicID       int
	Direct        bool
	Source        string
}

// Authorizer checks whether one normalized inbound item may enter a session.
type Authorizer interface {
	Authorize(ctx context.Context, inbound InboundContext) (Authorization, error)
}

// AuthorizerFunc adapts a consumer-owned authorization function to Authorizer.
type AuthorizerFunc func(ctx context.Context, inbound InboundContext) (Authorization, error)

// Authorize implements Authorizer.
func (f AuthorizerFunc) Authorize(ctx context.Context, inbound InboundContext) (Authorization, error) {
	if f == nil {
		return Authorization{}, fmt.Errorf("conversational ingress authorization function is required")
	}
	return f(ctx, inbound)
}

// SessionPreparation contains runtime session identity established before
// durable acceptance. Locator ownership remains with the normalized inbound.
type SessionPreparation struct {
	ArchiveID string
	// Activation is the authoritative immutable lifecycle outcome for this
	// admission. Nil means the active lifetime was reused.
	Activation *sessioncmd.Activation
	SessionID  string

	Ready             bool
	Reason            string
	UserID            string
	RequesterUserID   string
	AgentSessionID    string
	TopicID           int
	WorkspaceDir      string
	RuntimeSnapshotID string
}

// SkillPinner resolves an explicit reference using trusted prepared-session scope.
type SkillPinner interface {
	PinExplicit(ctx context.Context, runtimeSnapshotID, text string) (string, *runtimecatalogcmd.SkillSelection, error)
}

// SessionPreparer enforces create/restore/session preconditions without
// exposing a concrete session implementation to conversational ingress.
type SessionPreparer interface {
	Prepare(ctx context.Context, inbound InboundContext) (SessionPreparation, error)
}

// ActivationAcknowledger clears one pending lifecycle outcome only after its
// turn has been durably admitted.
type ActivationAcknowledger interface {
	AcknowledgeActivation(sessionID string, activation sessioncmd.Activation) bool
}

// SessionPreparerFunc adapts a consumer-owned session preparation function to SessionPreparer.
type SessionPreparerFunc func(ctx context.Context, inbound InboundContext) (SessionPreparation, error)

// Prepare implements SessionPreparer.
func (f SessionPreparerFunc) Prepare(ctx context.Context, inbound InboundContext) (SessionPreparation, error) {
	if f == nil {
		return SessionPreparation{}, fmt.Errorf("conversational ingress session preparation function is required")
	}
	return f(ctx, inbound)
}

// Dispatcher durably publishes one SessionActor envelope.
type Dispatcher interface {
	Dispatch(ctx context.Context, env actorlayer.Envelope) (*actortransport.DispatchReceipt, error)
}

// DispatcherFunc adapts a consumer-owned durable dispatch function to Dispatcher.
type DispatcherFunc func(ctx context.Context, env actorlayer.Envelope) (*actortransport.DispatchReceipt, error)

// Dispatch implements Dispatcher.
func (f DispatcherFunc) Dispatch(ctx context.Context, env actorlayer.Envelope) (*actortransport.DispatchReceipt, error) {
	if f == nil {
		return nil, fmt.Errorf("conversational ingress dispatch function is required")
	}
	return f(ctx, env)
}

// Result describes provider-neutral intake settlement and durable acceptance.
type Result struct {
	Settlement turncmd.InboundSettlement
	InboundID  turncmd.InboundID
	DedupeKey  string
	Receipt    *actortransport.DispatchReceipt
}

// Service validates, gates, and durably accepts normalized conversational input.
// InputRecorder commits original human input before durable dispatch.
type InputRecorder interface {
	RecordInput(ctx context.Context, archiveID string, input chatarchivecmd.Input) (chatarchivecmd.Message, error)
}

type Service struct {
	archive     InputRecorder
	authorizer  Authorizer
	sessions    SessionPreparer
	activations ActivationAcknowledger
	dispatcher  Dispatcher
	logger      zerolog.Logger
	skills      SkillPinner
}

// New constructs a provider-neutral conversational ingress service.
func New(authorizer Authorizer, sessions SessionPreparer, dispatcher Dispatcher) (*Service, error) {
	return NewWithLoggerAndSkillPinner(authorizer, sessions, dispatcher, nil, zerolog.Nop())
}

// NewWithLogger constructs conversational ingress with safe settlement diagnostics.
func NewWithLogger(authorizer Authorizer, sessions SessionPreparer, dispatcher Dispatcher, logger zerolog.Logger) (*Service, error) {
	return NewWithLoggerAndSkillPinner(authorizer, sessions, dispatcher, nil, logger)
}

// NewWithLoggerAndSkillPinner constructs ingress with optional explicit-skill pinning.
func NewWithLoggerAndSkillPinner(
	authorizer Authorizer,
	sessions SessionPreparer,
	dispatcher Dispatcher,
	skills SkillPinner,
	logger zerolog.Logger,
) (*Service, error) {
	if authorizer == nil {
		return nil, fmt.Errorf("conversational ingress authorizer is required")
	}
	if sessions == nil {
		return nil, fmt.Errorf("conversational ingress session preparer is required")
	}
	if dispatcher == nil {
		return nil, fmt.Errorf("conversational ingress dispatcher is required")
	}
	service := &Service{authorizer: authorizer, sessions: sessions, dispatcher: dispatcher, logger: logger, skills: skills}
	service.activations, _ = sessions.(ActivationAcknowledger)
	return service, nil
}

// Process performs at most one durable SessionActor publish attempt.
func (s *Service) Process(ctx context.Context, inbound turncmd.NormalizedInbound) (Result, error) {
	logContext := inboundContext(inbound)
	stableID := strings.TrimSpace(string(inbound.ID))
	result := Result{
		InboundID: turncmd.InboundID(stableID),
		DedupeKey: inbound.Locator.ScopedKey(stableID),
	}
	payload, err := inbound.SessionTurn()
	if err != nil {
		return s.finish(logContext, terminalResult(result, ReasonInvalidInbound), ReasonInvalidInbound, actorlayer.DecodeError(err))
	}
	if strings.TrimSpace(payload.Text) == "" && len(payload.Attachments) == 0 {
		return s.finish(logContext, terminalResult(result, ReasonEmptyInbound), ReasonEmptyInbound, nil)
	}
	portContext := logContext

	authorization, err := s.authorizer.Authorize(ctx, portContext)
	if err != nil {
		settled, resultErr := errorResult(result, ReasonUnauthorized, err)
		return s.finish(logContext, settled, ReasonUnauthorized, resultErr)
	}
	if !authorization.Allowed {
		return s.finish(logContext, terminalResult(result, firstNonEmpty(authorization.Reason, ReasonUnauthorized)), ReasonUnauthorized, nil)
	}

	preparation, err := s.sessions.Prepare(ctx, portContext)
	if err != nil {
		if errors.Is(err, agentcmd.ErrProviderUnavailable) {
			s.sendProviderUnavailable(ctx, inbound, err)
			return s.finish(logContext, terminalResult(result, ReasonProviderUnavailable), ReasonProviderUnavailable, nil)
		}
		settled, resultErr := errorResult(result, ReasonSessionRejected, err)
		return s.finish(logContext, settled, ReasonSessionRejected, resultErr)
	}
	if !preparation.Ready {
		return s.finish(logContext, terminalResult(result, firstNonEmpty(preparation.Reason, ReasonSessionRejected)), ReasonSessionRejected, nil)
	}

	if preparation.SessionID != "" {
		payload.Locator.SessionID = preparation.SessionID
	}
	payload.Activation = preparation.Activation.Clone()
	if payload.Activation != nil {
		preparedSessionID := strings.TrimSpace(preparation.SessionID)
		if validationErr := payload.Activation.Validate(); validationErr != nil || preparedSessionID == "" ||
			payload.Activation.IntegrationID != payload.Locator.IntegrationID || payload.Activation.SessionID != preparedSessionID || payload.Activation.SessionID != strings.TrimSpace(payload.Locator.SessionID) {
			err = actorlayer.PolicyError(fmt.Errorf("prepared session activation does not match session locator"))
			settled, resultErr := errorResult(result, ReasonSessionRejected, err)
			return s.finish(logContext, settled, ReasonSessionRejected, resultErr)
		}
	}
	if payload.Activation != nil && s.activations == nil {
		err = actorlayer.TransientError(fmt.Errorf("session activation acknowledger is unavailable"))
		settled, resultErr := errorResult(result, ReasonSessionRejected, err)
		return s.finish(logContext, settled, ReasonSessionRejected, resultErr)
	}
	payload.UserID = firstNonEmpty(preparation.UserID, payload.UserID)
	payload.RequesterUserID = firstNonEmpty(preparation.RequesterUserID, inbound.UserID)
	payload.AgentSessionID = strings.TrimSpace(preparation.AgentSessionID)
	payload.TopicID = preparation.TopicID
	if s.skills != nil {
		payload.Text, payload.Skill, err = s.skills.PinExplicit(ctx, preparation.RuntimeSnapshotID, payload.Text)
		if err != nil {
			return s.finish(logContext, terminalResult(result, ReasonInvalidInbound), ReasonInvalidInbound, actorlayer.DecodeError(err))
		}
	}
	if s.archive != nil {
		if inbound.OriginalInput == nil {
			return s.finish(logContext, terminalResult(result, ReasonInvalidInbound), ReasonInvalidInbound, actorlayer.DecodeError(chatarchivecmd.ErrInvalid))
		}
		input := *inbound.OriginalInput
		input.Location.IntegrationID = inbound.Locator.IntegrationID
		recorded, archiveErr := s.archive.RecordInput(ctx, preparation.ArchiveID, input)
		if archiveErr != nil {
			if archiveErr == chatarchivecmd.ErrInvalid || archiveErr == chatarchivecmd.ErrConflict {
				archiveErr = actorlayer.PolicyError(archiveErr)
			} else {
				archiveErr = actorlayer.TransientError(archiveErr)
			}
			settled, resultErr := errorResult(result, ReasonSessionRejected, archiveErr)
			return s.finish(logContext, settled, ReasonSessionRejected, resultErr)
		}
		if recorded.SessionID != preparation.ArchiveID {
			return s.finish(logContext, terminalResult(result, ReasonSessionRejected), ReasonSessionRejected, nil)
		}
		payload.ArchiveID = recorded.SessionID
	}
	envelope, err := turncmd.SessionTurnEnvelope(payload)
	if err != nil {
		return s.finish(logContext, terminalResult(result, ReasonInvalidInbound), ReasonInvalidInbound, actorlayer.DecodeError(err))
	}
	receipt, err := s.dispatcher.Dispatch(ctx, envelope)
	if err != nil {
		settled, resultErr := errorResult(result, ReasonDispatchFailed, err)
		return s.finish(logContext, settled, ReasonDispatchFailed, resultErr)
	}
	if receipt == nil {
		err = actorlayer.TransientError(fmt.Errorf("session dispatch returned no receipt"))
		return s.finish(logContext, retryResult(result, ReasonDispatchFailed), ReasonDispatchFailed, err)
	}
	if payload.Activation != nil && !s.activations.AcknowledgeActivation(payload.Activation.SessionID, *payload.Activation) {
		s.logger.Warn().
			Str("session_id", payload.Activation.SessionID).
			Msg("session activation acknowledgment no longer matched pending outcome")
	}

	result.Receipt = receipt
	result.Settlement = turncmd.InboundSettlement{
		Outcome: turncmd.InboundAccepted,
		Reason:  ReasonAccepted,
	}
	return s.finish(logContext, result, ReasonAccepted, nil)
}

func (s *Service) sendProviderUnavailable(ctx context.Context, inbound turncmd.NormalizedInbound, cause error) {
	env, err := agentcmd.ProviderUnavailableEnvelope(inbound.Locator.ScopedKey(string(inbound.ID)), inbound.Locator)
	if err != nil {
		s.logger.Error().Err(err).Msg("failed to build provider unavailable delivery")
		return
	}
	if _, err := s.dispatcher.Dispatch(ctx, env); err != nil {
		s.logger.Warn().Err(err).Msg("failed to dispatch provider unavailable delivery")
	}
	s.logger.Warn().Err(cause).
		Str("transport", strings.TrimSpace(inbound.Locator.ChannelType)).
		Str("session_id", strings.TrimSpace(inbound.Locator.SessionID)).
		Msg("agent provider unavailable for conversational request")
}

func (s *Service) finish(inbound InboundContext, result Result, stage string, resultErr error) (Result, error) {
	event := s.logger.Debug()
	switch result.Settlement.Outcome {
	case turncmd.InboundRetry:
		event = s.logger.Warn()
	case turncmd.InboundAccepted:
		event = s.logger.Info()
	}
	errorClass := "none"
	if resultErr != nil {
		errorClass = string(actorlayer.ClassifyError(resultErr))
		if errorClass == "" {
			errorClass = "unclassified"
		}
	}
	event.
		Str("transport", strings.TrimSpace(inbound.ChannelType)).
		Str("source", strings.TrimSpace(inbound.Source)).
		Str("session_id", strings.TrimSpace(inbound.SessionID)).
		Str("inbound_id", strings.TrimSpace(string(result.InboundID))).
		Str("settlement_outcome", string(result.Settlement.Outcome)).
		Str("settlement_stage", strings.TrimSpace(stage)).
		Str("error_class", errorClass).
		Msg("conversational ingress settled")
	return result, resultErr
}

func inboundContext(inbound turncmd.NormalizedInbound) InboundContext {
	return InboundContext{
		InboundID:     inbound.ID,
		IntegrationID: inbound.Locator.IntegrationID,
		SessionID:     strings.TrimSpace(inbound.Locator.SessionID),
		ChannelType:   strings.TrimSpace(inbound.Locator.ChannelType),
		AddressKey:    strings.TrimSpace(inbound.Locator.AddressKey),
		AddressJSON:   strings.TrimSpace(inbound.Locator.AddressJSON),
		UserID:        strings.TrimSpace(inbound.UserID),
		TopicID:       inbound.TopicID,
		Direct:        inbound.Direct,
		Source:        strings.TrimSpace(inbound.Source),
	}
}

func errorResult(result Result, reason string, err error) (Result, error) {
	if actorlayer.IsRetryableError(err) {
		return retryResult(result, reason), err
	}
	return terminalResult(result, reason), err
}

func retryResult(result Result, reason string) Result {
	result.Settlement = turncmd.InboundSettlement{
		Outcome: turncmd.InboundRetry,
		Reason:  strings.TrimSpace(reason),
	}
	return result
}

func terminalResult(result Result, reason string) Result {
	result.Settlement = turncmd.InboundSettlement{
		Outcome: turncmd.InboundTerminal,
		Reason:  strings.TrimSpace(reason),
	}
	return result
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

// SetArchiveRecorder installs the mandatory production archive admission capability.
func (s *Service) SetArchiveRecorder(recorder InputRecorder) { s.archive = recorder }
