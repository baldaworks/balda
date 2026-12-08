package sessionturnapp

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	baldaexecution "github.com/baldaworks/balda/internal/apps/balda/actorcmd"
	"github.com/baldaworks/balda/internal/apps/balda/appports"
	"github.com/baldaworks/balda/internal/apps/balda/attachment"
	"github.com/baldaworks/balda/internal/apps/balda/automode"
	"github.com/baldaworks/balda/internal/apps/balda/chatarchivecmd"
	"github.com/baldaworks/balda/internal/apps/balda/deliverycmd"
	"github.com/baldaworks/balda/internal/apps/balda/deliveryfmt"
	baldajobs "github.com/baldaworks/balda/internal/apps/balda/jobs"
	"github.com/baldaworks/balda/internal/apps/balda/permissioncmd"
	"github.com/baldaworks/balda/internal/apps/balda/progress"
	"github.com/baldaworks/balda/internal/apps/balda/questioncmd"
	"github.com/baldaworks/balda/internal/apps/balda/runtimecatalogcmd"
	baldasession "github.com/baldaworks/balda/internal/apps/balda/session"
	"github.com/baldaworks/balda/internal/apps/balda/sessionturn"
	"github.com/baldaworks/balda/internal/apps/balda/telegramref"
	"github.com/baldaworks/balda/internal/apps/balda/turncmd"
	"github.com/baldaworks/balda/internal/apps/balda/turnstatuscmd"
	"github.com/baldaworks/balda/internal/apps/balda/usageview"
	"github.com/baldaworks/go-actorlayer"
	actortransport "github.com/baldaworks/go-actorlayer/transport"
	"github.com/normahq/go-adk-acpagent/v2/acperror"
	"github.com/rs/zerolog"
	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/runner"
	adksession "google.golang.org/adk/v2/session"
	"google.golang.org/genai"
)

var errProviderTurnFailed = errors.New("provider turn failed")

type jobEventAppender interface {
	AppendEvent(ctx context.Context, jobID string, eventType string, actor string, messageID string, payload any) error
}

// PrivateOutputRecorder keeps one private run result before optional delivery.
type PrivateOutputRecorder interface {
	RecordPrivateOutput(ctx context.Context, jobID, output string, failed bool) error
}

// WebhookTurnClaimer durably marks the first provider invocation for a webhook job.
type WebhookTurnClaimer interface {
	ClaimWebhookTurn(ctx context.Context, jobID string) (bool, error)
}

type runtimeStateReader interface {
	RuntimeStateValue(ctx context.Context, locator baldasession.SessionLocator, key string) (any, bool, error)
}

type archiveRuntimeStateWriter interface {
	UpdateRuntimeStateForArchive(ctx context.Context, locator baldasession.SessionLocator, archiveID string, state map[string]any) (bool, error)
}

// TurnRuntimeState is the state view fenced to the runtime lease and archive
// used by one provider turn.
type TurnRuntimeState interface {
	RuntimeStateValue(ctx context.Context, key string) (any, bool, error)
	UpdateRuntimeState(ctx context.Context, state map[string]any) error
}

// CompletedTurn is the transport-neutral input handed to the optional
// session-memory capture hook after ADK reports TurnComplete. The hook owns
// normalization and durable publication; sessionturnapp only owns the seam.
type CompletedTurn struct {
	UserText       string
	AssistantText  string
	Locator        baldasession.SessionLocator
	SessionID      string
	AgentSessionID string
	SourceTurnID   string
	CompletedAt    time.Time
	TerminalStatus TerminalStatus
	TrustedTools   []TrustedToolEvidence
}

// TrustedToolEvidence is a typed provider-tool response explicitly marked as
// eligible for session-memory capture. The downstream capture policy still
// enforces its own tool-name allowlist before durable ingress.
type TrustedToolEvidence struct {
	Name   string
	CallID string
	Text   string
}

// TerminalStatus is the provider-terminal outcome exposed through the capture
// port. The composition adapter translates it to the session-memory contract.
type TerminalStatus string

const (
	TerminalStatusSuccess     TerminalStatus = "success"
	TerminalStatusFailed      TerminalStatus = "failed"
	TerminalStatusInterrupted TerminalStatus = "interrupted"
)

// CompletedTurnCapture is a small consuming-package port. Capture failures
// are reported to the caller but must never change the user-facing delivery
// result of a completed turn.
type CompletedTurnCapture interface {
	CaptureCompletedTurn(ctx context.Context, turn CompletedTurn) error
}

const (
	responseSourceNone            = "none"
	responseSourceAutoDone        = "auto_done"
	responseSourceAutoWaitForUser = "auto_wait_for_user"
)

type TurnExecutionService struct {
	dispatcher         actortransport.Dispatcher
	jobEvents          jobEventAppender
	sessions           runtimeStateReader
	turnCapture        CompletedTurnCapture
	turnActivity       appports.TurnStatusRecorder
	finalArchive       FinalArchive
	hooks              HookRunner
	privateOutput      PrivateOutputRecorder
	webhookClaims      WebhookTurnClaimer
	progressHook       ProgressTransportHook
	formatComposer     *FormatPromptComposer
	runtimeStateWriter archiveRuntimeStateWriter
	structuredRegistry deliveryfmt.StructuredMessageRegistry
	logger             zerolog.Logger
	autoMaxTurns       int
	now                func() time.Time
}

func (s *TurnExecutionService) currentTime() time.Time {
	if s == nil || s.now == nil {
		return time.Now()
	}
	return s.now()
}

type ExecutionRequest struct {
	ArchiveID        string
	SteeringMessages []turncmd.SteeringMessage
	WorkspaceDir     string
	Text             string
	Attachments      []attachment.Descriptor
	Runner           *runner.Runner
	UserID           string
	RequesterUserID  string
	SessionID        string
	JobID            string
	AgentSessionID   string
	Locator          baldasession.SessionLocator
	DeliveryLocator  baldasession.SessionLocator
	MessageID        int
	DeliveryOptions  deliveryfmt.Options
	Deliver          bool
	ProgressEmitter  SessionProgressEmitter
	OutboundFrom     actorlayer.ActorAddress
	RunOptions       []runner.RunOption
	MemoryRefresh    sessionturn.MemoryRefresh
	SelectedSkill    *runtimecatalogcmd.LoadedSkill
	TurnSource       string
	DedupeKey        string
	RuntimeState     TurnRuntimeState
}

func NewTurnExecutionService(dispatcher actortransport.Dispatcher, jobEvents *baldajobs.JobEventsService, sessions *baldasession.Manager, logger zerolog.Logger, autoMaxTurns int) *TurnExecutionService {
	return NewTurnExecutionServiceWithJobEvents(dispatcher, jobEvents, sessions, logger, autoMaxTurns)
}

func NewTurnExecutionServiceWithJobEvents(dispatcher actortransport.Dispatcher, jobEvents jobEventAppender, sessions runtimeStateReader, logger zerolog.Logger, autoMaxTurns int) *TurnExecutionService {
	return NewTurnExecutionServiceWithJobEventsAndCapture(dispatcher, jobEvents, sessions, logger, autoMaxTurns, nil)
}

// NewTurnExecutionServiceWithJobEventsAndCapture creates a turn executor with
// an optional completed-turn capture hook. The legacy constructor remains the
// default so existing callers keep the same behavior until composition-root
// wiring opts into session memory.
func NewTurnExecutionServiceWithJobEventsAndCapture(
	dispatcher actortransport.Dispatcher,
	jobEvents jobEventAppender,
	sessions runtimeStateReader,
	logger zerolog.Logger,
	autoMaxTurns int,
	turnCapture CompletedTurnCapture,
) *TurnExecutionService {
	return NewTurnExecutionServiceWithFormats(
		dispatcher,
		jobEvents,
		sessions,
		logger,
		autoMaxTurns,
		turnCapture,
		nil,
	)
}

// NewTurnExecutionServiceWithFormats creates a turn executor with optional
// completed-turn capture and turn-aware message-format prompt composition.
func NewTurnExecutionServiceWithFormats(
	dispatcher actortransport.Dispatcher,
	jobEvents jobEventAppender,
	sessions runtimeStateReader,
	logger zerolog.Logger,
	autoMaxTurns int,
	turnCapture CompletedTurnCapture,
	registry messageFormatRegistry,
) *TurnExecutionService {
	var formatComposer *FormatPromptComposer
	if registry != nil {
		formatComposer = NewFormatPromptComposer(registry)
	}
	stateWriter, _ := sessions.(archiveRuntimeStateWriter)
	return &TurnExecutionService{
		dispatcher:         dispatcher,
		jobEvents:          jobEvents,
		sessions:           sessions,
		turnCapture:        turnCapture,
		progressHook:       noopProgressTransportHook{},
		formatComposer:     formatComposer,
		runtimeStateWriter: stateWriter,
		logger:             logger.With().Str("component", "balda.turn_execution").Logger(),
		autoMaxTurns:       automode.NormalizeMaxTurns(autoMaxTurns),
		now:                time.Now,
	}
}

// SetStructuredMessageRegistry installs the deterministic service-message renderers
// at composition time. Delivered provider failures require this registry.
func (s *TurnExecutionService) SetStructuredMessageRegistry(registry deliveryfmt.StructuredMessageRegistry) {
	if s != nil {
		s.structuredRegistry = registry
	}
}

// SetCompletedTurnCapture installs the optional capture hook at the
// composition root without changing the established constructor contract.
func (s *TurnExecutionService) SetCompletedTurnCapture(capture CompletedTurnCapture) {
	if s == nil {
		return
	}
	s.turnCapture = capture
}

// SetTurnStatusRecorder installs operational activity recording.
func (s *TurnExecutionService) SetTurnStatusRecorder(recorder appports.TurnStatusRecorder) {
	if s != nil {
		s.turnActivity = recorder
	}
}

// SetPrivateOutputRecorder binds the durable result writer at composition time.
func (s *TurnExecutionService) SetPrivateOutputRecorder(recorder PrivateOutputRecorder) {
	if s != nil {
		s.privateOutput = recorder
	}
}

// SetWebhookTurnClaimer binds the durable webhook invocation guard at composition time.
func (s *TurnExecutionService) SetWebhookTurnClaimer(claimer WebhookTurnClaimer) {
	if s != nil {
		s.webhookClaims = claimer
	}
}

func (s *TurnExecutionService) SetProgressTransportHook(hook ProgressTransportHook) {
	if s == nil {
		return
	}
	if hook == nil {
		s.progressHook = noopProgressTransportHook{}
		return
	}
	s.progressHook = hook
}

func (s *TurnExecutionService) dispatchJobDelivery(
	ctx context.Context,
	jobID string,
	locator baldasession.SessionLocator,
	sessionID string,
	format deliveryfmt.DeliveryFormat,
	text string,
	dedupeSuffix string,
) error {
	if s == nil || s.dispatcher == nil {
		return fmt.Errorf("runtime is unavailable")
	}
	env, err := deliverycmd.AgentReplyEnvelopeWithFormatAndSettlement(jobID, actorlayer.ActorAddress{Target: baldaexecution.ActorTypeSession, Key: sessionID}, locator, format, deliverycmd.SettlementOutbox, text, dedupeSuffix)
	if err != nil {
		return err
	}
	_, err = s.dispatcher.Dispatch(ctx, env)
	return err
}

func (s *TurnExecutionService) appendJobEvent(
	ctx context.Context,
	jobID string,
	eventType string,
	actor string,
	messageID string,
	payload any,
) error {
	if s == nil || s.jobEvents == nil || strings.TrimSpace(jobID) == "" {
		return nil
	}
	return s.jobEvents.AppendEvent(ctx, jobID, eventType, actor, messageID, payload)
}

func (s *TurnExecutionService) Execute(ctx context.Context, req ExecutionRequest) (runErr error) {
	finalAccepted := false
	defer func() {
		if finalAccepted && runErr != nil {
			runErr = &turncmd.FinalOutcomeAcceptedError{Cause: runErr}
		}
	}()
	if req.Runner == nil {
		return fmt.Errorf("session turn: no runner in session %s", req.SessionID)
	}
	if strings.TrimSpace(req.AgentSessionID) == "" {
		req.AgentSessionID = req.SessionID
	}

	topicID := 0
	if address, ok, err := telegramref.DecodeLocator(req.Locator); err == nil && ok {
		topicID = address.TopicID
	}

	req.DeliveryOptions = deliveryfmt.NormalizeOptions(req.DeliveryOptions)
	privateRun := turncmd.IsPrivateRun(req.TurnSource, req.SessionID)
	if privateRun && req.Deliver && req.DeliveryLocator.ChannelType == "" {
		return fmt.Errorf("private report locator is required")
	}
	hookContext, err := s.submitHooks(ctx, req)
	if err != nil {
		return err
	}
	providerText := req.Text
	if hookContext != "" {
		providerText += "\n\n<balda_hook_context>\n" + hookContext + "\n</balda_hook_context>"
	}
	var (
		formatState *formatStateChange
		formatErr   error
	)
	if !privateRun && s.formatComposer != nil {
		providerText, formatState, formatErr = s.formatComposer.Compose(
			ctx,
			req.RuntimeState,
			req.Locator,
			req.DeliveryOptions.DeliveryFormat,
			providerText,
		)
		if formatErr != nil {
			return fmt.Errorf("compose message format prompt: %w", formatErr)
		}
	}
	providerText = composeApplicationMemoryPrompt(providerText, req.MemoryRefresh)
	providerText = composeSelectedSkillPrompt(providerText, req.SelectedSkill)
	userContent, err := buildUserContent(providerText, req.Attachments)
	if err != nil {
		return fmt.Errorf("build user content: %w", err)
	}
	jobBackedDelivery := req.Deliver && strings.TrimSpace(req.JobID) != "" && s.dispatcher != nil
	progressPolicy := req.DeliveryOptions.ProgressPolicy
	deliveryFormat := req.DeliveryOptions.DeliveryFormat

	runCtx := zerolog.Ctx(ctx).With().
		Str("channel_type", req.Locator.ChannelType).
		Str("address_key", req.Locator.AddressKey).
		Int("topic_id", topicID).
		Str("session_id", req.SessionID).
		Str("job_id", strings.TrimSpace(req.JobID)).
		Bool("job_backed_delivery", jobBackedDelivery).
		Str("agent_session_id", req.AgentSessionID).
		Str("transport_user_id", req.UserID).
		Logger().
		WithContext(ctx)
	inputPartCount := 0
	inputTextPartCount := 0
	inputInlineDataPartCount := 0
	inputFileDataPartCount := 0
	inputTextCharCount := 0
	inlineMIMETypes := []string{}
	if userContent != nil {
		inlineMIMETypes = make([]string, 0, len(userContent.Parts))
		inputPartCount = len(userContent.Parts)
		for _, part := range userContent.Parts {
			if part == nil {
				continue
			}
			if part.Text != "" {
				inputTextPartCount++
				inputTextCharCount += len(part.Text)
			}
			if part.InlineData != nil {
				inputInlineDataPartCount++
				if mimeType := strings.TrimSpace(part.InlineData.MIMEType); mimeType != "" {
					inlineMIMETypes = append(inlineMIMETypes, mimeType)
				}
			}
			if part.FileData != nil {
				inputFileDataPartCount++
			}
		}
	}
	zerolog.Ctx(runCtx).Info().
		Int("attachments_count", len(req.Attachments)).
		Int("input_part_count", inputPartCount).
		Int("input_text_part_count", inputTextPartCount).
		Int("input_text_char_count", inputTextCharCount).
		Int("input_inline_data_part_count", inputInlineDataPartCount).
		Int("input_file_data_part_count", inputFileDataPartCount).
		Strs("input_inline_data_mime_types", inlineMIMETypes).
		Msg("assembled provider user content")
	if !privateRun {
		if err := s.startAutoCycleIfNeeded(ctx, req); err != nil {
			return err
		}
	}
	requesterUserID := strings.TrimSpace(req.RequesterUserID)
	if requesterUserID == "" {
		requesterUserID = strings.TrimSpace(req.UserID)
	}
	permissionOutcomes := &permissionOutcomeRecorder{}
	runCtx = permissioncmd.WithOutcomeSink(runCtx, permissionOutcomes)
	if !privateRun {
		runCtx = permissioncmd.WithInteraction(runCtx, questioncmd.InteractionContext{
			ArchiveID:   req.ArchiveID,
			SessionID:   req.SessionID,
			ChannelKind: req.Locator.ChannelType,
			Locator:     req.Locator,
			RequestedBy: questioncmd.UserRef{UserID: requesterUserID},
			Origin:      questioncmd.InteractionOrigin{RootJobID: strings.TrimSpace(req.JobID)},
		})
	}

	progressEmitter := req.ProgressEmitter
	if privateRun {
		progressEmitter = nil
	} else if progressEmitter == nil && req.Deliver && s.dispatcher != nil {
		progressEmitter = NewSessionProgressDispatcher(
			s.dispatcher,
			req.OutboundFrom,
			req.Locator,
			req.JobID,
			topicID,
			progressPolicy,
			jobBackedDelivery,
			s.progressHook,
			zerolog.Ctx(runCtx).With().Logger(),
		)
	}

	var streamedText strings.Builder
	var memoryStreamedText strings.Builder
	var trustedTools []TrustedToolEvidence
	sawTurnComplete := false
	var terminalFinishReason genai.FinishReason
	terminalErrorCode := ""
	terminalErrorMessage := ""
	lastNonRetryErrorMessage := ""
	var terminalProviderError *acperror.ProviderError
	sawToolOutput := false
	if req.TurnSource == turncmd.SourceWebhook {
		if s.webhookClaims == nil {
			return fmt.Errorf("%w: claimer is unavailable", turncmd.ErrWebhookTurnClaimUnavailable)
		}
		claimed, err := s.webhookClaims.ClaimWebhookTurn(ctx, req.JobID)
		if err != nil {
			return fmt.Errorf("%w: %w", turncmd.ErrWebhookTurnClaimUnavailable, err)
		}
		if !claimed {
			return turncmd.ErrWebhookTurnAlreadyClaimed
		}
	}

	var effects *turnEventWorker
	if progressEmitter != nil || s.turnActivity != nil {
		workerCtx, cancel := context.WithCancelCause(runCtx)
		runCtx = workerCtx
		effects = newTurnEventWorker(workerCtx, cancel, req.ProgressEmitter == nil, func(ctx context.Context, update turnEventUpdate) error {
			if !update.terminal && progressEmitter != nil {
				result, err := progressEmitter.HandleNonTerminal(ctx, update.progress)
				if err != nil {
					return err
				}
				if jobBackedDelivery && !privateRun && result.DispatchedPlanText != "" {
					if err := s.appendJobEvent(ctx, req.JobID, baldajobs.JobEventAgentProgress, "session.actor", "", map[string]any{
						"kind": "plan", "text": result.DispatchedPlanText,
					}); err != nil {
						return err
					}
				}
			}
			if s.turnActivity != nil {
				if err := s.turnActivity.Observe(ctx, update.kind, update.at); err != nil {
					zerolog.Ctx(ctx).Warn().Err(err).Msg("record turn activity")
				}
			}
			return nil
		})
		defer func() {
			if cause := context.Cause(workerCtx); cause != nil {
				runErr = cause
			}
			cancel(nil)
			<-effects.done
		}()
	}

	for ev, err := range req.Runner.Run(runCtx, req.UserID, req.AgentSessionID, userContent, agent.RunConfig{}, req.RunOptions...) {
		if err != nil {
			return fmt.Errorf("agent run: %w", err)
		}
		if ev == nil {
			continue
		}
		if finishReason := strings.TrimSpace(string(ev.FinishReason)); finishReason != "" {
			terminalFinishReason = ev.FinishReason
		}
		if errorCode := ev.ErrorCode; strings.TrimSpace(errorCode) != "" {
			terminalErrorCode = errorCode
		}
		if errorMessage := ev.ErrorMessage; strings.TrimSpace(errorMessage) != "" {
			terminalErrorMessage = errorMessage
			if !looksLikeRetryOnlyProviderError(errorMessage) {
				lastNonRetryErrorMessage = errorMessage
			}
		}
		if providerErr, ok := acperror.FromADKMetadata(ev.CustomMetadata); ok {
			terminalProviderError = providerErr
		}
		if snapshot, ok := usageview.SnapshotFromMetadata(ev.UsageMetadata); ok {
			if ev.Actions.StateDelta == nil {
				ev.Actions.StateDelta = make(map[string]any)
			}
			ev.Actions.StateDelta[usageview.UsageStateKey] = map[string]any{
				"prompt_token_count":          snapshot.PromptTokenCount,
				"cached_content_token_count":  snapshot.CachedContentTokenCount,
				"response_token_count":        snapshot.ResponseTokenCount,
				"tool_use_prompt_token_count": snapshot.ToolUsePromptTokenCount,
				"thoughts_token_count":        snapshot.ThoughtsTokenCount,
				"total_token_count":           snapshot.TotalTokenCount,
				"traffic_type":                snapshot.TrafficType,
			}
		}
		planProgress, planProgressText, hasPlanUpdate := baldaPlanProgress(ev)
		reasoningText, hasThoughtUpdate := progress.ReasoningText(ev)
		hasVisibleResponseText := false
		if ev.Content != nil {
			for _, part := range ev.Content.Parts {
				if part == nil || part.Thought {
					continue
				}
				if strings.TrimSpace(part.Text) != "" {
					hasVisibleResponseText = true
					break
				}
			}
		}
		if hasThoughtUpdate || (reasoningText != "" && !hasThoughtUpdate) {
			zerolog.Ctx(runCtx).Debug().
				Bool("has_thought_update", hasThoughtUpdate).
				Int("reasoning_text_char_count", len(reasoningText)).
				Bool("has_visible_response_text", hasVisibleResponseText).
				Msg("provider reasoning candidate")
		}
		contentRole := ""
		partCount := 0
		thoughtPartCount := 0
		textPartCount := 0
		textCharCount := 0
		functionCallPartCount := 0
		functionResponsePartCount := 0
		executableCodePartCount := 0
		codeExecutionResultPartCount := 0
		fileDataPartCount := 0
		inlineDataPartCount := 0
		var eventTextBuilder strings.Builder
		if ev.Content != nil {
			contentRole = ev.Content.Role
			partCount = len(ev.Content.Parts)
			for _, part := range ev.Content.Parts {
				if part == nil {
					continue
				}
				if part.Thought {
					thoughtPartCount++
					continue
				}
				if part.Text != "" {
					textPartCount++
					textCharCount += len(part.Text)
					eventTextBuilder.WriteString(part.Text)
				}
				if part.FunctionCall != nil {
					functionCallPartCount++
				}
				if part.FunctionResponse != nil {
					functionResponsePartCount++
					sawToolOutput = true
					if evidence, ok := trustedToolEvidenceFromFunctionResponse(part.FunctionResponse); ok && len(trustedTools) < maxTrustedToolEvidence {
						trustedTools = append(trustedTools, evidence)
					}
					if failure, ok := toolFailureFromFunctionResponse(part.FunctionResponse); ok {
						zerolog.Ctx(runCtx).Warn().
							Str("tool_name", failure.ToolName).
							Str("tool_server", failure.Server).
							Str("tool_status", failure.Status).
							Str("tool_error_code", failure.Code).
							Str("tool_error_message", failure.Message).
							Str("function_name", strings.TrimSpace(part.FunctionResponse.Name)).
							Str("tool_call_id", strings.TrimSpace(part.FunctionResponse.ID)).
							Msg("ADK tool call failed")
					}
				}
				if part.ExecutableCode != nil {
					executableCodePartCount++
				}
				if part.CodeExecutionResult != nil {
					codeExecutionResultPartCount++
					sawToolOutput = true
				}
				if part.FileData != nil {
					fileDataPartCount++
				}
				if part.InlineData != nil {
					inlineDataPartCount++
				}
			}
		}
		eventText := eventTextBuilder.String()
		if eventText != "" && ev.IsFinalResponse() {
			currentText := streamedText.String()
			if eventText != currentText {
				streamedText.WriteString(eventText)
			}
		}
		memoryEventText := visibleMemoryResponseText(ev)
		if memoryEventText != "" {
			currentText := memoryStreamedText.String()
			if memoryEventText != currentText {
				memoryStreamedText.WriteString(memoryEventText)
			}
		}
		if effects != nil {
			update := turnEventUpdate{terminal: ev.TurnComplete, at: s.currentTime().UTC(), kind: turnstatuscmd.ActivityProvider}
			switch {
			case functionResponsePartCount > 0 || codeExecutionResultPartCount > 0:
				update.kind = turnstatuscmd.ActivityToolResult
			case functionCallPartCount > 0 || executableCodePartCount > 0:
				update.kind = turnstatuscmd.ActivityToolCall
			case hasPlanUpdate || hasThoughtUpdate:
				update.kind = turnstatuscmd.ActivityProgress
			}
			if progressEmitter != nil && !ev.TurnComplete {
				update.progress = SessionProgressUpdate{
					Plan: planProgress, PlanProgressText: planProgressText, HasPlanUpdate: hasPlanUpdate,
					ReasoningText: reasoningText, HasThoughtUpdate: hasThoughtUpdate,
					HasVisibleResponseText: hasVisibleResponseText, VisibleResponseText: visibleResponseDelta(ev),
				}
			}
			if err := effects.submit(update); err != nil {
				return err
			}
			if ev.TurnComplete {
				if err := effects.finish(); err != nil {
					return err
				}
			}
		}
		zerolog.Ctx(runCtx).Debug().
			Str("event_id", ev.ID).
			Str("event_invocation_id", ev.InvocationID).
			Str("event_author", ev.Author).
			Str("event_branch", ev.Branch).
			Bool("partial", ev.Partial).
			Bool("interrupted", ev.Interrupted).
			Bool("turn_complete", ev.TurnComplete).
			Bool("has_content", ev.Content != nil).
			Str("content_role", contentRole).
			Int("part_count", partCount).
			Int("thought_part_count", thoughtPartCount).
			Int("text_part_count", textPartCount).
			Int("text_char_count", textCharCount).
			Int("function_call_part_count", functionCallPartCount).
			Int("function_response_part_count", functionResponsePartCount).
			Int("executable_code_part_count", executableCodePartCount).
			Int("code_execution_result_part_count", codeExecutionResultPartCount).
			Int("file_data_part_count", fileDataPartCount).
			Int("inline_data_part_count", inlineDataPartCount).
			Str("error_code", strings.TrimSpace(ev.ErrorCode)).
			Bool("has_error_message", strings.TrimSpace(ev.ErrorMessage) != "").
			Interface("finish_reason", ev.FinishReason).
			Int("custom_metadata_count", len(ev.CustomMetadata)).
			Int("long_running_tool_ids_count", len(ev.LongRunningToolIDs)).
			Int("state_delta_count", len(ev.Actions.StateDelta)).
			Bool("has_plan_update", hasPlanUpdate).
			Int("plan_progress_char_count", len(planProgressText)).
			Int("artifact_delta_count", len(ev.Actions.ArtifactDelta)).
			Int("requested_tool_confirmations_count", len(ev.Actions.RequestedToolConfirmations)).
			Bool("skip_summarization", ev.Actions.SkipSummarization).
			Str("transfer_to_agent", strings.TrimSpace(ev.Actions.TransferToAgent)).
			Bool("escalate", ev.Actions.Escalate).
			Bool("final_response", ev.IsFinalResponse()).
			Bool("has_thought_update", hasThoughtUpdate).
			Int("reasoning_text_char_count", len(reasoningText)).
			Bool("has_visible_response_text", hasVisibleResponseText).
			Int("streamed_text_char_count", streamedText.Len()).
			Msg("received provider event")
		if ev.TurnComplete {
			terminalStatus := terminalTurnStatus(ev)
			if terminalStatus == TerminalStatusSuccess && (terminalErrorCode != "" || terminalErrorMessage != "" || terminalProviderError != nil) {
				terminalStatus = TerminalStatusFailed
			}
			providerFailed := terminalStatus == TerminalStatusFailed
			turnInterrupted := terminalStatus == TerminalStatusInterrupted
			terminalUnsuccessful := providerFailed || turnInterrupted
			if err := s.stopHooks(ctx, req, streamedText.String(), string(terminalStatus)); err != nil {
				return err
			}
			sawTurnComplete = true
			responseText := streamedText.String()
			memoryResponseText := memoryStreamedText.String()
			providerTerminalMessage := terminalErrorTurnMessage(terminalErrorCode, terminalErrorMessage, terminalProviderError, s.currentTime())
			if privateRun {
				// Private jobs retain their existing bounded report contract.
				providerTerminalMessage = providerErrorTurnMessage(terminalProviderError, s.currentTime())
				if providerTerminalMessage == "" && strings.TrimSpace(terminalErrorMessage) != "" {
					providerTerminalMessage = genericProviderFailureMessage
				}
			}
			if turnInterrupted && providerTerminalMessage == "" {
				providerTerminalMessage = "The turn was interrupted before completion."
			}
			if providerFailed && providerTerminalMessage == "" {
				providerTerminalMessage = genericProviderFailureMessage
			}
			if terminalUnsuccessful {
				if strings.TrimSpace(responseText) == "" {
					responseText = providerTerminalMessage
					if sawToolOutput {
						responseText = interruptedProviderTurnMessage(providerTerminalMessage)
					}
				} else {
					responseText += "\n\n" + interruptedProviderTurnMessage(providerTerminalMessage)
				}
			}
			finalPresentation := deliveryfmt.StructuredPresentation{Text: responseText, DeliveryFormat: deliveryFormat}
			if providerFailed && !privateRun && req.Deliver {
				if s.structuredRegistry == nil {
					return fmt.Errorf("render provider failure: structured registry is unavailable")
				}
				failure := deliveryfmt.StructuredEnvelope[deliveryfmt.TurnFailure]{Descriptor: deliveryfmt.TurnFailureDescriptor, Body: deliveryfmt.TurnFailure{Text: responseText}}
				rendered, err := s.structuredRegistry.RenderStructured(ctx, req.Locator.ChannelType, failure.Type(), failure)
				if err != nil {
					return fmt.Errorf("render provider failure: %w", err)
				}
				finalPresentation = rendered
				deliveryFormat = rendered.DeliveryFormat
			}
			// Selection follows stop approval and the existing auto replacement policy.
			if !privateRun && req.Deliver && req.ArchiveID != "" && strings.TrimSpace(responseText) != "" {
				status := automode.DefaultStatusWithMaxTurns(s.autoMaxTurns)
				if !terminalUnsuccessful && req.TurnSource == turncmd.SourceAuto {
					if loaded, err := s.autoStatus(ctx, req.RuntimeState); err == nil {
						status = loaded
					}
				}
				notification := false
				if !terminalUnsuccessful {
					_, _, notification = autoDecisionNotification(status, req.TurnSource, responseText, s.currentTime())
				}
				if !notification {
					change := formatState
					if !successfulFormatTurn(ev, responseText) {
						change = nil
					}
					final, err := s.commitSelectedFinalWithPresentation(ctx, req, responseText, finalPresentation, change, terminalStatus)
					if err != nil {
						return err
					}
					// Semantic memory remains a separate best-effort observer.
					if s.turnCapture != nil && shouldCaptureTerminalTurn(ev, req.Text, memoryResponseText) {
						if source := completedTurnSourceID(req); source != "" {
							if err := s.turnCapture.CaptureCompletedTurn(ctx, CompletedTurn{UserText: req.Text, AssistantText: memoryResponseText, Locator: req.Locator, SessionID: req.SessionID, AgentSessionID: req.AgentSessionID, SourceTurnID: source, CompletedAt: s.currentTime().UTC(), TerminalStatus: terminalStatus, TrustedTools: append([]TrustedToolEvidence(nil), trustedTools...)}); err != nil {
								zerolog.Ctx(runCtx).Warn().Str("source_turn_id", source).Msg("failed to publish completed turn to session memory")
							}
						}
					}
					return s.resumeFinal(ctx, final)
				}
			}
			if !privateRun && formatState != nil && successfulFormatTurn(ev, responseText) {
				if err := s.formatComposer.Commit(ctx, req.RuntimeState, *formatState); err != nil {
					return err
				}
			}
			if !privateRun && s.turnCapture != nil && shouldCaptureTerminalTurn(ev, req.Text, memoryResponseText) {
				if sourceTurnID := completedTurnSourceID(req); sourceTurnID != "" {
					captureErr := s.turnCapture.CaptureCompletedTurn(ctx, CompletedTurn{
						UserText:       req.Text,
						AssistantText:  memoryResponseText,
						Locator:        req.Locator,
						SessionID:      req.SessionID,
						AgentSessionID: req.AgentSessionID,
						SourceTurnID:   sourceTurnID,
						CompletedAt:    s.currentTime().UTC(),
						TerminalStatus: terminalStatus,
						TrustedTools:   append([]TrustedToolEvidence(nil), trustedTools...),
					})
					if captureErr != nil {
						zerolog.Ctx(runCtx).Warn().
							Err(captureErr).
							Str("source_turn_id", sourceTurnID).
							Msg("failed to publish completed turn to session memory")
					}
				}
			}
			if privateRun {
				failureText := ""
				if terminalUnsuccessful {
					failureText = providerTerminalMessage
					if failureText == "" {
						failureText = privateRunFailureMessage(req.TurnSource)
					}
				}
				if failureText == "" {
					failureText = permissionOutcomeTurnMessage(permissionOutcomes.Latest())
				}
				if scheduleNoResult(req.TurnSource, terminalStatus, responseText, failureText, terminalFinishReason) {
					break
				}
				if s.privateOutput == nil {
					return fmt.Errorf("private output recorder is unavailable")
				}
				if failureText == "" && privateRunOutputEmpty(req.TurnSource, responseText) {
					failureText = terminalTurnMessage(terminalFinishReason)
				}
				failed := terminalUnsuccessful || failureText != ""
				output := responseText
				if failed && failureText != "" {
					output = failureText
				}
				if strings.TrimSpace(output) == "" {
					output = privateRunEmptyMessage(req.TurnSource)
					failed = true
				}
				if err := s.privateOutput.RecordPrivateOutput(ctx, req.JobID, output, failed); err != nil {
					return fmt.Errorf("record private output: %w", err)
				}
				if req.Deliver {
					if !jobBackedDelivery {
						return fmt.Errorf("private report dispatcher is unavailable")
					}
					if err := s.dispatchJobDelivery(ctx, req.JobID, req.DeliveryLocator, req.SessionID,
						deliveryFormat, output, "final"); err != nil {
						return err
					}
				}
				if failed {
					if req.Deliver {
						if req.TurnSource == turncmd.SourceWebhook {
							return fmt.Errorf("%w: provider execution failed", turncmd.ErrWebhookReportQueued)
						}
						return fmt.Errorf("%w: provider execution failed", turncmd.ErrScheduledReportQueued)
					}
					return fmt.Errorf("private provider execution failed")
				}
				break
			}
			responseEmitted := false
			responseSource := responseSourceNone
			handledEmptyTerminalReason := false
			switch {
			case !req.Deliver:
				responseSource = "fire_and_forget"
			case strings.TrimSpace(responseText) != "":
				autoModeStatus := automode.DefaultStatusWithMaxTurns(s.autoMaxTurns)
				if !terminalUnsuccessful && strings.EqualFold(strings.TrimSpace(req.TurnSource), turncmd.SourceAuto) {
					if loadedStatus, err := s.autoStatus(ctx, req.RuntimeState); err == nil {
						autoModeStatus = loadedStatus
					}
				}
				if notification, source, ok := autoDecisionNotification(autoModeStatus, req.TurnSource, responseText, s.currentTime()); !terminalUnsuccessful && ok {
					responseText = notification
					responseSource = source
					switch source {
					case responseSourceAutoDone:
						if err := s.updateAutoState(ctx, req.RuntimeState, map[string]any{
							automode.StateKeyMode:             automode.StateIdle,
							automode.StateKeyConsecutiveTurns: autoModeStatus.ConsecutiveTurns,
							automode.StateKeyLastTurnAt:       s.currentTime().UTC().Format(time.RFC3339),
							automode.StateKeyLastStopReason:   "model_reported_done",
						}); err != nil {
							return err
						}
					case responseSourceAutoWaitForUser:
						if err := s.updateAutoState(ctx, req.RuntimeState, map[string]any{
							automode.StateKeyMode:             automode.StateWaitingForUser,
							automode.StateKeyConsecutiveTurns: autoModeStatus.ConsecutiveTurns,
							automode.StateKeyLastTurnAt:       s.currentTime().UTC().Format(time.RFC3339),
							automode.StateKeyLastStopReason:   "model_waiting_for_user",
						}); err != nil {
							return err
						}
					}
				}
				deliveryText := responseText
				if providerFailed {
					deliveryText = finalPresentation.Text
				}
				if jobBackedDelivery {
					if err := s.dispatchJobDelivery(ctx, req.JobID, req.Locator, req.SessionID, deliveryFormat, deliveryText, "final"); err != nil {
						return err
					}
					finalAccepted = true
					if err := s.appendJobEvent(ctx, req.JobID, baldajobs.JobEventAgentResult, "session.actor", "", map[string]any{
						"text": strings.TrimSpace(responseText),
					}); err != nil {
						return err
					}
					responseEmitted = true
					if responseSource == responseSourceNone {
						responseSource = "streamed_text"
					}
				} else if sendErr := sendAgentReplyWithFormat(ctx, s.dispatcher, req.OutboundFrom, req.Locator, deliveryFormat, deliveryText); sendErr != nil {
					return fmt.Errorf("publish final response: %w", sendErr)
				} else {
					finalAccepted = true
					responseEmitted = true
					if responseSource == responseSourceNone {
						responseSource = "streamed_text"
					}
				}
			default:
				if terminalErrorMessage == "" {
					terminalErrorMessage = lastNonRetryErrorMessage
				}
				terminalMessage := providerTerminalMessage
				terminalSource := "provider_error"
				if terminalMessage == "" {
					terminalMessage = permissionOutcomeTurnMessage(permissionOutcomes.Latest())
					terminalSource = "permission_outcome"
				}
				if terminalMessage == "" {
					terminalMessage = terminalTurnMessage(terminalFinishReason)
					terminalSource = "finish_reason"
				}
				if terminalMessage != "" {
					if jobBackedDelivery {
						suffix := "terminal"
						if privateRun {
							suffix = "final"
						}
						if err := s.dispatchJobDelivery(ctx, req.JobID, req.Locator, req.SessionID, deliveryFormat, terminalMessage, suffix); err != nil {
							return err
						}
						finalAccepted = true
						if err := s.appendJobEvent(ctx, req.JobID, baldajobs.JobEventAgentResult, "session.actor", "", map[string]any{
							"text":          strings.TrimSpace(terminalMessage),
							"finish_reason": strings.TrimSpace(string(terminalFinishReason)),
						}); err != nil {
							return err
						}
						responseEmitted = true
						responseSource = terminalSource
						handledEmptyTerminalReason = true
					} else if sendErr := sendPlain(ctx, s.dispatcher, req.OutboundFrom, req.Locator, terminalMessage); sendErr != nil {
						return fmt.Errorf("publish terminal response: %w", sendErr)
					} else {
						finalAccepted = true
						responseEmitted = true
						responseSource = terminalSource
						handledEmptyTerminalReason = true
					}
				}
			}
			zerolog.Ctx(runCtx).Debug().
				Str("response_source", responseSource).
				Bool("response_emitted_on_turn_complete", responseEmitted).
				Interface("terminal_finish_reason", terminalFinishReason).
				Str("terminal_error_code", terminalErrorCode).
				Bool("terminal_has_error_message", terminalErrorMessage != "").
				Bool("handled_empty_terminal_reason", handledEmptyTerminalReason).
				Msg("processed turn complete event")
			if providerFailed {
				if !req.Deliver {
					finalAccepted = true
				}
				return errProviderTurnFailed
			}
			if turnInterrupted {
				return nil
			}
			if !privateRun {
				if err := s.maybeScheduleAutoTurn(ctx, req, responseSource, strings.TrimSpace(responseText)); err != nil {
					return err
				}
			}
			break
		}
	}
	if !sawTurnComplete {
		if err := runCtx.Err(); err != nil {
			return err
		}
		zerolog.Ctx(runCtx).Warn().
			Int("streamed_text_char_count", streamedText.Len()).
			Msg("provider event stream ended without turn complete; suppressing balda response")
		return fmt.Errorf("provider event stream ended without turn completion")
	}

	return nil
}

func privateRunFailureMessage(source string) string {
	if source == turncmd.SourceWebhook {
		return "The webhook run could not complete. Ask the operator to check Balda."
	}
	return "The scheduled run could not complete. Ask the operator to check Balda."
}

func privateRunEmptyMessage(source string) string {
	if source == turncmd.SourceWebhook {
		return "The webhook run produced no output. Ask the operator to check Balda."
	}
	return "The scheduled run produced no report. Ask the operator to check Balda."
}

func scheduleNoResult(
	source string,
	status TerminalStatus,
	responseText string,
	failureText string,
	finishReason genai.FinishReason,
) bool {
	if strings.TrimSpace(source) != turncmd.SourceSchedule || status != TerminalStatusSuccess ||
		strings.TrimSpace(responseText) != turncmd.ScheduleNoResult || strings.TrimSpace(failureText) != "" {
		return false
	}
	switch finishReason {
	case genai.FinishReasonStop, genai.FinishReasonOther, genai.FinishReasonUnspecified:
		return true
	default:
		return false
	}
}

func hasVisibleText(text string) bool {
	for _, r := range text {
		if !unicode.IsSpace(r) && !unicode.IsControl(r) && !unicode.In(r, unicode.Cf) {
			return true
		}
	}
	return false
}

func privateRunOutputEmpty(source, text string) bool {
	if strings.TrimSpace(source) == turncmd.SourceSchedule {
		return !hasVisibleText(text)
	}
	return strings.TrimSpace(text) == ""
}

func successfulFormatTurn(event *adksession.Event, responseText string) bool {
	if event == nil || !event.TurnComplete || event.Interrupted {
		return false
	}
	if strings.TrimSpace(event.ErrorCode) != "" || strings.TrimSpace(event.ErrorMessage) != "" {
		return false
	}
	return strings.TrimSpace(responseText) != ""
}

func shouldCaptureTerminalTurn(event *adksession.Event, userText, assistantText string) bool {
	if event == nil || !event.TurnComplete || strings.TrimSpace(userText) == "" {
		return false
	}
	if strings.TrimSpace(assistantText) != "" {
		return true
	}
	return event.Interrupted || strings.TrimSpace(event.ErrorCode) != "" || strings.TrimSpace(event.ErrorMessage) != ""
}

func terminalTurnStatus(event *adksession.Event) TerminalStatus {
	if event != nil && event.Interrupted {
		return TerminalStatusInterrupted
	}
	if event != nil && (strings.TrimSpace(event.ErrorCode) != "" || strings.TrimSpace(event.ErrorMessage) != "") {
		return TerminalStatusFailed
	}
	return TerminalStatusSuccess
}

func (s *TurnExecutionService) startAutoCycleIfNeeded(ctx context.Context, req ExecutionRequest) error {
	if s == nil || strings.EqualFold(strings.TrimSpace(req.TurnSource), turncmd.SourceAuto) {
		return nil
	}
	status, err := s.autoStatus(ctx, req.RuntimeState)
	if err != nil || !status.Enabled || status.State == automode.StateRunning {
		return err
	}
	now := s.currentTime().UTC().Format(time.RFC3339)
	if err := s.updateAutoState(ctx, req.RuntimeState, map[string]any{
		automode.StateKeyMode:           automode.StateRunning,
		automode.StateKeyLastTurnAt:     now,
		automode.StateKeyMaxTurns:       status.MaxTurns,
		automode.StateKeyLastStopReason: "",
	}); err != nil {
		return err
	}
	return s.notifyAutoStateChange(ctx, req, automode.Status{
		Enabled:          status.Enabled,
		State:            automode.StateRunning,
		ConsecutiveTurns: status.ConsecutiveTurns,
		MaxTurns:         status.MaxTurns,
		LastTurnAt:       now,
		LastStopReason:   "",
	})
}

func (s *TurnExecutionService) autoStatus(ctx context.Context, state TurnRuntimeState) (automode.Status, error) {
	defaultMaxTurns := automode.DefaultMaxTurns
	if s != nil {
		defaultMaxTurns = automode.NormalizeMaxTurns(s.autoMaxTurns)
	}
	status := automode.DefaultStatusWithMaxTurns(defaultMaxTurns)
	if s == nil || state == nil {
		return status, nil
	}
	if value, ok, err := state.RuntimeStateValue(ctx, automode.StateKeyEnabled); err != nil {
		return status, err
	} else if ok {
		status.Enabled = automode.ParseBool(value)
	}
	if value, ok, err := state.RuntimeStateValue(ctx, automode.StateKeyMode); err != nil {
		return status, err
	} else if ok {
		if text, ok := value.(string); ok {
			status.State = strings.TrimSpace(text)
		}
	}
	if value, ok, err := state.RuntimeStateValue(ctx, automode.StateKeyConsecutiveTurns); err != nil {
		return status, err
	} else if ok {
		status.ConsecutiveTurns = automode.ParseInt(value, 0)
	}
	if value, ok, err := state.RuntimeStateValue(ctx, automode.StateKeyMaxTurns); err != nil {
		return status, err
	} else if ok {
		status.MaxTurns = automode.ParseInt(value, defaultMaxTurns)
	}
	if value, ok, err := state.RuntimeStateValue(ctx, automode.StateKeyLastTurnAt); err != nil {
		return status, err
	} else if ok {
		if text, ok := value.(string); ok {
			status.LastTurnAt = strings.TrimSpace(text)
		}
	}
	if value, ok, err := state.RuntimeStateValue(ctx, automode.StateKeyLastStopReason); err != nil {
		return status, err
	} else if ok {
		if text, ok := value.(string); ok {
			status.LastStopReason = strings.TrimSpace(text)
		}
	}
	return automode.NormalizeWithDefault(status, defaultMaxTurns), nil
}

func autoDecisionNotification(status automode.Status, turnSource, responseText string, now time.Time) (string, string, bool) {
	if !strings.EqualFold(strings.TrimSpace(turnSource), turncmd.SourceAuto) {
		return "", "", false
	}
	status = automode.NormalizeWithDefault(status, automode.DefaultMaxTurns)
	lastTurnAt := now.UTC().Format(time.RFC3339)
	switch strings.TrimSpace(responseText) {
	case automode.DoneSentinel:
		return automode.RenderCompactStatusMarkdown(automode.Status{
			Enabled:          true,
			State:            automode.StateIdle,
			ConsecutiveTurns: status.ConsecutiveTurns,
			MaxTurns:         status.MaxTurns,
			LastTurnAt:       lastTurnAt,
			LastStopReason:   "model_reported_done",
		}), responseSourceAutoDone, true
	case automode.WaitSentinel:
		return automode.RenderCompactStatusMarkdown(automode.Status{
			Enabled:          true,
			State:            automode.StateWaitingForUser,
			ConsecutiveTurns: status.ConsecutiveTurns,
			MaxTurns:         status.MaxTurns,
			LastTurnAt:       lastTurnAt,
			LastStopReason:   "model_waiting_for_user",
		}), responseSourceAutoWaitForUser, true
	default:
		return "", "", false
	}
}

func (s *TurnExecutionService) updateAutoState(ctx context.Context, runtimeState TurnRuntimeState, state map[string]any) error {
	if s == nil || len(state) == 0 {
		return nil
	}
	if runtimeState == nil {
		return fmt.Errorf("update auto mode runtime state: %w", chatarchivecmd.ErrUnavailable)
	}
	if err := runtimeState.UpdateRuntimeState(ctx, state); err != nil {
		return fmt.Errorf("update auto mode runtime state: %w", err)
	}
	return nil
}

func (s *TurnExecutionService) notifyAutoStateChange(ctx context.Context, req ExecutionRequest, status automode.Status) error {
	status = automode.NormalizeWithDefault(status, s.autoMaxTurns)
	if status.State == automode.StateRunning {
		return nil
	}
	text := automode.RenderCompactStatusMarkdown(status)
	if req.JobID != "" {
		return s.dispatchJobDelivery(ctx, req.JobID, req.Locator, req.SessionID, req.DeliveryOptions.DeliveryFormat, text, "auto-status")
	}
	return sendAgentReplyWithFormat(ctx, s.dispatcher, req.OutboundFrom, req.Locator, req.DeliveryOptions.DeliveryFormat, text)
}

func (s *TurnExecutionService) maybeScheduleAutoTurn(ctx context.Context, req ExecutionRequest, responseSource string, visibleOutput string) error {
	if s == nil || s.dispatcher == nil || req.RuntimeState == nil {
		return nil
	}
	if responseSource == responseSourceAutoDone || responseSource == responseSourceAutoWaitForUser {
		return nil
	}
	status, err := s.autoStatus(ctx, req.RuntimeState)
	if err != nil || !status.Enabled {
		return err
	}
	if strings.EqualFold(strings.TrimSpace(req.TurnSource), turncmd.SourceAuto) {
		if lastOutput, ok, err := req.RuntimeState.RuntimeStateValue(ctx, automode.StateKeyLastOutput); err == nil && ok {
			currentOutput := strings.TrimSpace(visibleOutput)
			if currentOutput == "" {
				currentOutput = strings.TrimSpace(responseSource)
			}
			if lastText, ok := lastOutput.(string); ok && strings.TrimSpace(lastText) != "" && strings.TrimSpace(lastText) == currentOutput {
				if err := s.updateAutoState(ctx, req.RuntimeState, map[string]any{
					automode.StateKeyMode:             automode.StateNoProgress,
					automode.StateKeyConsecutiveTurns: status.ConsecutiveTurns,
					automode.StateKeyLastTurnAt:       s.currentTime().UTC().Format(time.RFC3339),
					automode.StateKeyLastStopReason:   "repeated_visible_output",
				}); err != nil {
					return err
				}
				if status.State != automode.StateNoProgress {
					return s.notifyAutoStateChange(ctx, req, automode.Status{
						Enabled:          status.Enabled,
						State:            automode.StateNoProgress,
						ConsecutiveTurns: status.ConsecutiveTurns,
						MaxTurns:         status.MaxTurns,
						LastTurnAt:       s.currentTime().UTC().Format(time.RFC3339),
						LastStopReason:   "repeated_visible_output",
					})
				}
				return nil
			}
		}
	}
	nextCount := 1
	if strings.EqualFold(strings.TrimSpace(req.TurnSource), turncmd.SourceAuto) {
		nextCount = status.ConsecutiveTurns + 1
	}
	if nextCount > status.MaxTurns {
		if err := s.updateAutoState(ctx, req.RuntimeState, map[string]any{
			automode.StateKeyMode:             automode.StateLimitReached,
			automode.StateKeyConsecutiveTurns: status.MaxTurns,
			automode.StateKeyLastTurnAt:       s.currentTime().UTC().Format(time.RFC3339),
			automode.StateKeyLastStopReason:   "max_auto_turns_reached",
		}); err != nil {
			return err
		}
		if status.State != automode.StateLimitReached {
			return s.notifyAutoStateChange(ctx, req, automode.Status{
				Enabled:          status.Enabled,
				State:            automode.StateLimitReached,
				ConsecutiveTurns: status.MaxTurns,
				MaxTurns:         status.MaxTurns,
				LastTurnAt:       s.currentTime().UTC().Format(time.RFC3339),
				LastStopReason:   "max_auto_turns_reached",
			})
		}
		return nil
	}
	lastOutput := strings.TrimSpace(visibleOutput)
	if lastOutput == "" {
		lastOutput = strings.TrimSpace(responseSource)
	}
	if err := s.updateAutoState(ctx, req.RuntimeState, map[string]any{
		automode.StateKeyMode:             automode.StateRunning,
		automode.StateKeyConsecutiveTurns: nextCount,
		automode.StateKeyLastTurnAt:       s.currentTime().UTC().Format(time.RFC3339),
		automode.StateKeyMaxTurns:         status.MaxTurns,
		automode.StateKeyLastOutput:       lastOutput,
		automode.StateKeyLastStopReason:   "",
	}); err != nil {
		return err
	}
	if status.State != automode.StateRunning {
		if err := s.notifyAutoStateChange(ctx, req, automode.Status{
			Enabled:          status.Enabled,
			State:            automode.StateRunning,
			ConsecutiveTurns: nextCount,
			MaxTurns:         status.MaxTurns,
			LastTurnAt:       s.currentTime().UTC().Format(time.RFC3339),
			LastStopReason:   "",
		}); err != nil {
			return err
		}
	}
	env, err := turncmd.SessionTurnEnvelope(turncmd.SessionTurnPayload{
		ArchiveID:       req.ArchiveID,
		Text:            automode.InternalPrompt(status.MaxTurns),
		Locator:         req.Locator,
		UserID:          req.UserID,
		RequesterUserID: req.RequesterUserID,
		AgentSessionID:  req.AgentSessionID,
		Deliver:         true,
		Source:          turncmd.SourceAuto,
		DedupeKey:       autoTurnDedupeKey(req.Locator.SessionID, req.DedupeKey, nextCount),
		DeliveryFormat:  req.DeliveryOptions.DeliveryFormat,
		ProgressPolicy:  req.DeliveryOptions.ProgressPolicy,
	})
	if err != nil {
		return err
	}
	_, err = s.dispatcher.Dispatch(ctx, env)
	return err
}

func autoTurnDedupeKey(sessionID string, parentDedupeKey string, turn int) string {
	parentSum := sha256.Sum256([]byte(strings.TrimSpace(parentDedupeKey)))
	return fmt.Sprintf("auto:%s:%d:%x", strings.TrimSpace(sessionID), turn, parentSum[:16])
}

func completedTurnSourceID(req ExecutionRequest) string {
	if dedupeKey := strings.TrimSpace(req.DedupeKey); dedupeKey != "" {
		return dedupeKey
	}
	if jobID := strings.TrimSpace(req.JobID); jobID != "" {
		return "job:" + jobID
	}
	if req.MessageID > 0 {
		sessionID := strings.TrimSpace(req.SessionID)
		if sessionID == "" {
			sessionID = strings.TrimSpace(req.Locator.SessionID)
		}
		if sessionID != "" {
			return fmt.Sprintf("message:%s:%d", sessionID, req.MessageID)
		}
	}
	return ""
}

func visibleResponseDelta(ev *adksession.Event) string {
	if ev == nil || !ev.Partial || ev.Content == nil {
		return ""
	}
	var b strings.Builder
	for _, part := range ev.Content.Parts {
		if part == nil || part.Thought {
			continue
		}
		b.WriteString(part.Text)
	}
	return b.String()
}

func visibleMemoryResponseText(ev *adksession.Event) string {
	if ev == nil || ev.Partial || !ev.IsFinalResponse() || ev.Content == nil {
		return ""
	}
	var b strings.Builder
	for _, part := range ev.Content.Parts {
		if part == nil || part.Thought || strings.TrimSpace(part.Text) == "" {
			continue
		}
		if part.FunctionCall != nil || part.FunctionResponse != nil ||
			part.ExecutableCode != nil || part.CodeExecutionResult != nil ||
			part.FileData != nil || part.InlineData != nil {
			continue
		}
		b.WriteString(part.Text)
	}
	return b.String()
}

func looksLikeRetryOnlyProviderError(message string) bool {
	trimmed := strings.ToLower(strings.TrimSpace(message))
	if trimmed == "" {
		return false
	}
	return strings.Contains(trimmed, "reconnecting") || strings.Contains(trimmed, "will retry")
}
