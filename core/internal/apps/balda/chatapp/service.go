package chatapp

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/baldaworks/balda/core/internal/apps/balda/actorcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/agentcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/chatarchivecmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/turncmd"
	"github.com/baldaworks/go-actorlayer"
	"github.com/rs/zerolog"
)

// ServiceParams contains dependencies for constructing a conversational ingress Service.
type ServiceParams struct {
	Archive    InputRecorder
	Sessions   SessionPreparer
	Dispatcher Dispatcher
	Questions  QuestionResolver // optional
	Authorizer Authorizer       // optional
	Skills     SkillPinner      // optional
	Logger     zerolog.Logger   // optional
}

// Service owns provider-neutral conversational ingress orchestration:
// question settlement, session preparation, and durable SessionActor publication.
// InputRecorder commits original human input before durable dispatch.
type InputRecorder interface {
	RecordInput(ctx context.Context, archiveID string, input chatarchivecmd.Input) (chatarchivecmd.Message, error)
}

type Service struct {
	archive     InputRecorder
	sessions    SessionPreparer
	activations ActivationAcknowledger
	dispatcher  Dispatcher
	questions   QuestionResolver
	authorizer  Authorizer
	skills      SkillPinner
	logger      zerolog.Logger
}

// NewService constructs a provider-neutral conversational ingress service.
func NewService(params ServiceParams) (*Service, error) {
	if params.Sessions == nil {
		return nil, fmt.Errorf("session preparer is required")
	}
	if params.Dispatcher == nil {
		return nil, fmt.Errorf("dispatcher is required")
	}
	authorizer := params.Authorizer
	if authorizer == nil {
		authorizer = AuthorizerFunc(func(context.Context, InboundContext) (Authorization, error) {
			return Authorization{Allowed: true}, nil
		})
	}
	service := &Service{
		archive:    params.Archive,
		sessions:   params.Sessions,
		dispatcher: params.Dispatcher,
		questions:  params.Questions,
		authorizer: authorizer,
		skills:     params.Skills,
		logger:     params.Logger.With().Str("component", "balda.chatapp").Logger(),
	}
	service.activations, _ = params.Sessions.(ActivationAcknowledger)
	return service, nil
}

// HandleChat handles a conversational ingress request, attempting question resolution first
// when applicable, then session preparation and durable turn dispatch.
func (s *Service) HandleChat(ctx context.Context, request Request) (Result, error) {
	if request.QuestionReply != nil && s.questions != nil {
		reply := *request.QuestionReply
		reply.ConversationKey = request.Locator.ScopedKey(reply.ConversationKey)
		reply.OriginalInput = request.OriginalInput.Clone()
		if reply.OriginalInput != nil {
			reply.OriginalInput.Location.IntegrationID = request.Locator.IntegrationID
		}
		request.QuestionReply = &reply
		handled, activated, err := s.handleQuestionReply(ctx, request)
		if err != nil {
			return Result{Settlement: retryChat(ReasonDispatchFailed)}, err
		}
		if handled {
			return Result{Settlement: terminalChat(ReasonAccepted), Activated: activated}, nil
		}
	}

	inbound := request.NormalizedInbound()
	logContext := inboundContextFromInbound(inbound)

	payload, err := inbound.SessionTurn()
	if err != nil {
		return s.finish(logContext, terminalResult(ReasonInvalidInbound), ReasonInvalidInbound, actorlayer.DecodeError(err))
	}
	if strings.TrimSpace(payload.Text) == "" && len(payload.Attachments) == 0 {
		return s.finish(logContext, terminalResult(ReasonEmptyInbound), ReasonEmptyInbound, nil)
	}

	auth, err := s.authorizer.Authorize(ctx, logContext)
	if err != nil {
		settled, resultErr := errorResult(ReasonUnauthorized, err)
		return s.finish(logContext, settled, ReasonUnauthorized, resultErr)
	}
	if !auth.Allowed {
		return s.finish(logContext, terminalResult(firstNonEmpty(auth.Reason, ReasonUnauthorized)), ReasonUnauthorized, nil)
	}

	prep, err := s.sessions.Prepare(ctx, logContext)
	if err != nil {
		if errors.Is(err, agentcmd.ErrProviderUnavailable) {
			s.sendProviderUnavailable(ctx, request, err)
			return s.finish(logContext, terminalResult(ReasonProviderUnavailable), ReasonProviderUnavailable, nil)
		}
		settled, resultErr := errorResult(ReasonSessionRejected, err)
		return s.finish(logContext, settled, ReasonSessionRejected, resultErr)
	}
	if !prep.Ready {
		return s.finish(logContext, terminalResult(firstNonEmpty(prep.Reason, ReasonSessionRejected)), ReasonSessionRejected, nil)
	}

	if prep.SessionID != "" {
		payload.Locator.SessionID = prep.SessionID
	}
	payload.Activation = prep.Activation.Clone()
	if payload.Activation != nil {
		preparedSessionID := strings.TrimSpace(prep.SessionID)
		if validationErr := payload.Activation.Validate(); validationErr != nil || preparedSessionID == "" ||
			payload.Activation.IntegrationID != payload.Locator.IntegrationID || payload.Activation.SessionID != preparedSessionID || payload.Activation.SessionID != strings.TrimSpace(payload.Locator.SessionID) {
			err = actorlayer.PolicyError(fmt.Errorf("prepared session activation does not match session locator"))
			settled, resultErr := errorResult(ReasonSessionRejected, err)
			return s.finish(logContext, settled, ReasonSessionRejected, resultErr)
		}
	}
	if payload.Activation != nil && s.activations == nil {
		err = actorlayer.TransientError(fmt.Errorf("session activation acknowledger is unavailable"))
		settled, resultErr := errorResult(ReasonSessionRejected, err)
		return s.finish(logContext, settled, ReasonSessionRejected, resultErr)
	}
	payload.UserID = firstNonEmpty(prep.UserID, payload.UserID)
	payload.RequesterUserID = firstNonEmpty(prep.RequesterUserID, inbound.UserID)
	payload.AgentSessionID = strings.TrimSpace(prep.AgentSessionID)
	payload.TopicID = prep.TopicID
	if s.skills != nil {
		payload.Text, payload.Skill, err = s.skills.PinExplicit(ctx, prep.RuntimeSnapshotID, payload.Text)
		if err != nil {
			return s.finish(logContext, terminalResult(ReasonInvalidInbound), ReasonInvalidInbound, actorlayer.DecodeError(err))
		}
	}

	if s.archive != nil {
		if inbound.OriginalInput == nil {
			return s.finish(logContext, terminalResult(ReasonInvalidInbound), ReasonInvalidInbound, actorlayer.DecodeError(chatarchivecmd.ErrInvalid))
		}
		input := *inbound.OriginalInput
		input.Location.IntegrationID = inbound.Locator.IntegrationID
		recorded, archiveErr := s.archive.RecordInput(ctx, prep.ArchiveID, input)
		if archiveErr != nil {
			if archiveErr == chatarchivecmd.ErrInvalid || archiveErr == chatarchivecmd.ErrConflict {
				archiveErr = actorlayer.PolicyError(archiveErr)
			} else {
				archiveErr = actorlayer.TransientError(archiveErr)
			}
			settled, resultErr := errorResult(ReasonSessionRejected, archiveErr)
			return s.finish(logContext, settled, ReasonSessionRejected, resultErr)
		}
		if recorded.SessionID != prep.ArchiveID {
			return s.finish(logContext, terminalResult(ReasonSessionRejected), ReasonSessionRejected, nil)
		}
		payload.ArchiveID = recorded.SessionID
	}
	envelope, err := turncmd.SessionTurnEnvelope(payload)
	if err != nil {
		return s.finish(logContext, terminalResult(ReasonInvalidInbound), ReasonInvalidInbound, actorlayer.DecodeError(err))
	}

	receipt, err := s.dispatcher.Dispatch(ctx, envelope)
	if err != nil {
		event := s.logger.Warn().Err(err).Str("session_id", request.Locator.SessionID)
		if actorcmd.IsCommandQueueFull(err) {
			event.Msg("session command queue full")
		} else {
			event.Msg("failed to dispatch session turn")
		}
		settled, resultErr := errorResult(ReasonDispatchFailed, err)
		return s.finish(logContext, settled, ReasonDispatchFailed, resultErr)
	}
	if receipt == nil {
		err = actorlayer.TransientError(fmt.Errorf("session dispatch returned no receipt"))
		return s.finish(logContext, retryResult(ReasonDispatchFailed), ReasonDispatchFailed, err)
	}
	if payload.Activation != nil && !s.activations.AcknowledgeActivation(payload.Activation.SessionID, *payload.Activation) {
		s.logger.Warn().
			Str("session_id", payload.Activation.SessionID).
			Msg("session activation acknowledgment no longer matched pending outcome")
	}

	res := Result{
		Settlement: turncmd.InboundSettlement{
			Outcome: turncmd.InboundAccepted,
			Reason:  ReasonAccepted,
		},
		Activated: true,
	}
	return s.finish(logContext, res, ReasonAccepted, nil)
}

func (s *Service) sendProviderUnavailable(ctx context.Context, request Request, cause error) {
	env, err := agentcmd.ProviderUnavailableEnvelope(request.Locator.ScopedKey(string(request.ID)), request.Locator)
	if err != nil {
		s.logger.Error().Err(err).Msg("failed to build provider unavailable delivery")
		return
	}
	if _, err := s.dispatcher.Dispatch(ctx, env); err != nil {
		s.logger.Warn().Err(err).Msg("failed to dispatch provider unavailable delivery")
	}
	s.logger.Warn().Err(cause).
		Str("transport", strings.TrimSpace(request.Locator.ChannelType)).
		Str("session_id", strings.TrimSpace(request.Locator.SessionID)).
		Msg("agent provider unavailable for conversational request")
}

func (s *Service) handleQuestionReply(ctx context.Context, request Request) (bool, bool, error) {
	if s.questions == nil || request.QuestionReply == nil {
		return false, false, nil
	}
	resolution, err := s.questions.ResolveQuestionReply(ctx, *request.QuestionReply)
	if err != nil || !resolution.Matched {
		return resolution.Matched, false, err
	}
	if !resolution.Settled {
		return true, false, nil
	}
	if s.dispatcher == nil {
		return true, false, actorlayer.TransientError(fmt.Errorf("runtime is unavailable"))
	}
	continuation := resolution.Continuation
	receipt, err := s.dispatcher.Dispatch(ctx, continuation)
	if err != nil {
		if resolution.RecoveryPending {
			s.logger.Warn().Err(err).Msg("saved question answer retained for autonomous admission")
			return true, true, nil
		}
		return true, false, err
	}
	if receipt == nil {
		if resolution.RecoveryPending {
			return true, true, nil
		}
		return true, false, actorlayer.TransientError(fmt.Errorf("question continuation dispatch returned no receipt"))
	}
	return true, true, nil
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
		Str("inbound_id", strings.TrimSpace(string(inbound.InboundID))).
		Str("settlement_outcome", string(result.Settlement.Outcome)).
		Str("settlement_stage", strings.TrimSpace(stage)).
		Str("error_class", errorClass).
		Msg("conversational ingress settled")
	return result, resultErr
}

func inboundContextFromInbound(inbound turncmd.NormalizedInbound) InboundContext {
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

func errorResult(reason string, err error) (Result, error) {
	if actorlayer.IsRetryableError(err) {
		return retryResult(reason), err
	}
	return terminalResult(reason), err
}

func retryResult(reason string) Result {
	return Result{
		Settlement: turncmd.InboundSettlement{
			Outcome: turncmd.InboundRetry,
			Reason:  strings.TrimSpace(reason),
		},
		Activated: false,
	}
}

func terminalResult(reason string) Result {
	return Result{
		Settlement: turncmd.InboundSettlement{
			Outcome: turncmd.InboundTerminal,
			Reason:  strings.TrimSpace(reason),
		},
		Activated: false,
	}
}

func terminalChat(reason string) turncmd.InboundSettlement {
	return turncmd.InboundSettlement{
		Outcome: turncmd.InboundTerminal,
		Reason:  strings.TrimSpace(reason),
	}
}

func retryChat(reason string) turncmd.InboundSettlement {
	return turncmd.InboundSettlement{
		Outcome: turncmd.InboundRetry,
		Reason:  strings.TrimSpace(reason),
	}
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
