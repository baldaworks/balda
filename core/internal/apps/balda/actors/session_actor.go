package actors

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	baldaexecution "github.com/baldaworks/balda/core/internal/apps/balda/actorcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/appports"
	"github.com/baldaworks/balda/core/internal/apps/balda/automodecmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliveryfmt"
	"github.com/baldaworks/balda/core/internal/apps/balda/questioncmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/questions"
	baldasession "github.com/baldaworks/balda/core/internal/apps/balda/session"
	baldastate "github.com/baldaworks/balda/core/internal/apps/balda/state"
	"github.com/baldaworks/balda/core/internal/apps/balda/turncmd"
	"github.com/baldaworks/go-actorlayer"
	actortransport "github.com/baldaworks/go-actorlayer/transport"
	"github.com/rs/zerolog"
)

const (
	sessionTurnSourceTelegram = turncmd.SourceTelegram
	sessionTurnSourceWebhook  = turncmd.SourceWebhook
	sessionTurnSourceSchedule = turncmd.SourceSchedule
)

type SessionTurnPayload = turncmd.SessionTurnPayload
type SessionTurnRunner = appports.SessionTurnRunner
type ScheduledJobRecorder = appports.ScheduledJobRecorder

type SessionJobLifecycle interface {
	Get(ctx context.Context, jobID string) (baldastate.JobRecord, bool, error)
	MarkStatus(ctx context.Context, jobID string, status string, actor string, messageID string, reason string, payload any) error
	RecordPrivateOutput(ctx context.Context, jobID, output string, failed bool) error
	RebindScheduledSession(ctx context.Context, jobID, oldSessionID, newSessionID string) (bool, error)
}

type sessionJobLifecycle = SessionJobLifecycle

func SessionTurnEnvelope(payload SessionTurnPayload) (actorlayer.Envelope, error) {
	return turncmd.SessionTurnEnvelope(payload)
}

type SessionRuntimeStateUpdater interface {
	UpdateRuntimeState(ctx context.Context, locator baldasession.SessionLocator, state map[string]any) error
}

type SessionActorConfig struct {
	Turns      appports.TurnQueue
	Runner     appports.SessionTurnRunner
	Tasks      SessionJobLifecycle
	Scheduler  appports.ScheduledJobRecorder
	Dispatcher actortransport.Dispatcher
	Registry   deliveryfmt.StructuredMessageRegistry
	Questions  *questions.Service
	Sessions   SessionRuntimeStateUpdater
	Modes      appports.ScheduleModeResolver
	Logger     zerolog.Logger
}

type SessionActorExecutor struct {
	turns      appports.TurnQueue
	runner     appports.SessionTurnRunner
	tasks      SessionJobLifecycle
	scheduler  appports.ScheduledJobRecorder
	dispatcher actortransport.Dispatcher
	registry   deliveryfmt.StructuredMessageRegistry
	questions  *questions.Service
	sessions   SessionRuntimeStateUpdater
	modes      appports.ScheduleModeResolver
	logger     zerolog.Logger
}

type sessionActorExecutor = SessionActorExecutor

func NewSessionActor(cfg SessionActorConfig) *SessionActorExecutor {
	return &SessionActorExecutor{
		turns:      cfg.Turns,
		runner:     cfg.Runner,
		tasks:      cfg.Tasks,
		scheduler:  cfg.Scheduler,
		dispatcher: cfg.Dispatcher,
		registry:   cfg.Registry,
		questions:  cfg.Questions,
		sessions:   cfg.Sessions,
		modes:      cfg.Modes,
		logger:     cfg.Logger.With().Str("component", "balda.actors.session").Logger(),
	}
}

func (e *SessionActorExecutor) Address() string {
	return actorlayer.WildcardAddress(baldaexecution.ActorTypeSession)
}

func (e *SessionActorExecutor) Handle(ctx context.Context, env actorlayer.Envelope) error {
	switch strings.TrimSpace(env.Namespace) {
	case baldaexecution.NamespaceHumanInbound, baldaexecution.NamespaceWebhookInbound, baldaexecution.NamespaceScheduleInbound, baldaexecution.NamespaceGoalkeeperCommand, baldaexecution.NamespaceJobControl:
		return e.enqueueTurn(ctx, env)
	case baldaexecution.NamespaceAutoModeCommand:
		return e.updateAutoModeState(ctx, env)
	default:
		return actorlayer.PolicyError(fmt.Errorf("unsupported session namespace %q", env.Namespace))
	}
}

func (e *SessionActorExecutor) updateAutoModeState(ctx context.Context, env actorlayer.Envelope) error {
	if e == nil || e.sessions == nil {
		return actorlayer.TransientError(fmt.Errorf("session runtime state updater is required"))
	}
	var payload automodecmd.Payload
	if err := actorlayer.UnmarshalPayload(env.Payload, &payload); err != nil {
		return actorlayer.PermanentError(fmt.Errorf("decode auto mode payload: %w", err))
	}
	if payload.ArchiveID != "" {
		fenced, ok := e.sessions.(interface {
			UpdateRuntimeStateForArchive(ctx context.Context, locator baldasession.SessionLocator, epoch string, values map[string]any) (bool, error)
		})
		if !ok {
			return actorlayer.TransientError(fmt.Errorf("archive runtime state updater is required"))
		}
		if _, err := fenced.UpdateRuntimeStateForArchive(ctx, payload.Locator, payload.ArchiveID, payload.State); err != nil {
			return actorlayer.TransientError(err)
		}
		return nil
	}
	if err := e.sessions.UpdateRuntimeState(ctx, payload.Locator, payload.State); err != nil {
		return actorlayer.TransientError(fmt.Errorf("update auto mode runtime state: %w", err))
	}
	return nil
}

func (e *SessionActorExecutor) enqueueTurn(ctx context.Context, env actorlayer.Envelope) error {
	var payload SessionTurnPayload
	if err := actorlayer.UnmarshalPayload(env.Payload, &payload); err != nil {
		return actorlayer.PermanentError(fmt.Errorf("decode session turn payload: %w", err))
	}
	if strings.TrimSpace(payload.Locator.SessionID) == "" {
		payload.Locator.SessionID = strings.TrimSpace(env.To.Key)
	}
	if strings.TrimSpace(payload.DedupeKey) == "" {
		if strings.TrimSpace(env.DedupeKey) != "" {
			payload.DedupeKey = strings.TrimSpace(env.DedupeKey)
		} else if strings.TrimSpace(env.ID) != "" {
			payload.DedupeKey = strings.TrimSpace(env.ID)
		}
	}
	envelopeJobID := strings.TrimSpace(baldaexecution.EnvelopeJobID(env))
	payloadJobID := strings.TrimSpace(payload.JobID)
	switch {
	case envelopeJobID != "" && payloadJobID == "":
		return actorlayer.PolicyError(fmt.Errorf("session payload job id is required when envelope job scope is set"))
	case envelopeJobID != "" && payloadJobID != envelopeJobID:
		return actorlayer.PolicyError(fmt.Errorf("session job id mismatch: envelope=%q payload=%q", envelopeJobID, payloadJobID))
	}
	if err := e.emitActivationMessages(ctx, env, payload.Locator, payload.Activation); err != nil {
		return err
	}
	settlement := newSessionSettlementCoordinator(e.tasks, e.scheduler)
	if settlement.taskAlreadyDone(ctx, env, payload) {
		return nil
	}
	if payload.Source == turncmd.SourceWebhook {
		handled, err := e.replayWebhookOutput(ctx, env, payload, settlement)
		if handled {
			return err
		}
	}
	if handled, err := e.handleScheduledQuestionTimeout(ctx, env, payload); handled {
		return settlement.settle(ctx, env, payload, err)
	}
	if payload.Source == turncmd.SourceSchedule {
		if payload.ScheduleOneShot == nil {
			if e.modes == nil {
				return actorlayer.TransientError(fmt.Errorf("scheduled mode resolver is unavailable"))
			}
			oneShot, err := e.modes.IsOneShot(ctx, payload.ScheduledJobID)
			if err != nil {
				return actorlayer.TransientError(err)
			}
			payload.ScheduleOneShot = &oneShot
		}
		if !*payload.ScheduleOneShot {
			var err error
			payload, err = turncmd.PrivateScheduledTurn(payload)
			if err != nil {
				return actorlayer.PolicyError(err)
			}
			if e.tasks != nil {
				job, found, err := e.tasks.Get(ctx, payload.JobID)
				if err != nil {
					return actorlayer.TransientError(err)
				}
				if found && job.SessionID != payload.Locator.SessionID {
					updated, err := e.tasks.RebindScheduledSession(ctx, payload.JobID, job.SessionID, payload.Locator.SessionID)
					if err != nil {
						return actorlayer.TransientError(fmt.Errorf("rebind queued scheduled job: %w", err))
					}
					if !updated {
						return actorlayer.TransientError(fmt.Errorf("queued scheduled job scope changed concurrently"))
					}
				}
			}
			if env.To.Key != payload.Locator.SessionID {
				if e.dispatcher == nil {
					return actorlayer.TransientError(fmt.Errorf("private schedule dispatcher is unavailable"))
				}
				payload.DedupeKey += ":private"
				redirect, err := turncmd.SessionTurnEnvelope(payload)
				if err != nil {
					return actorlayer.PermanentError(err)
				}
				redirect.ID = redirect.DedupeKey
				redirect.CorrelationID = env.CorrelationID
				redirect.CausationID = env.ID
				if _, err := e.dispatcher.Dispatch(ctx, redirect); err != nil {
					return actorlayer.TransientError(err)
				}
				return nil
			}
		}
	}
	if e.turns == nil {
		return actorlayer.TransientError(fmt.Errorf("turn dispatcher is required"))
	}
	if env.Meta != nil && strings.TrimSpace(env.Meta["queue_mode"]) == baldaexecution.QueueModeInterrupt {
		_, _, err := e.turns.CancelSession(payload.Locator, true)
		if err != nil {
			return actorlayer.TransientError(fmt.Errorf("interrupt session turn: %w", err))
		}
	}
	if e.runner == nil {
		return actorlayer.TransientError(fmt.Errorf("session turn runner is required"))
	}

	// Retained schedules have a single FIFO even as the private context changes.
	// Keep the generation-specific locator for runtime lookup and settlement.
	queueID := payload.Locator.SessionID
	if payload.Source == turncmd.SourceSchedule && !*payload.ScheduleOneShot && payload.ScheduleKeepSession {
		queueID = turncmd.PersistentScheduledExecutionSessionID(payload.ScheduledJobID)
	}
	payloadCopy := payload
	result, _, err := e.turns.Enqueue(ctx, appports.TurnTask{
		SessionID:   queueID,
		SessionTurn: &payloadCopy,
		Run: func(runCtx context.Context) error {
			return e.runner.RunSessionTurnPayload(runCtx, payloadCopy)
		},
	})
	if err != nil {
		if errors.Is(err, ErrTurnQueueFull) {
			return actorlayer.TransientError(err)
		}
		return actorlayer.TransientError(fmt.Errorf("enqueue session actor turn: %w", err))
	}

	select {
	case err := <-result:
		if payload.Source == turncmd.SourceWebhook && errors.Is(err, context.Canceled) {
			return actorlayer.TransientError(err)
		}
		if payload.Source == turncmd.SourceWebhook && err != nil {
			handled, replayErr := e.replayWebhookOutput(ctx, env, payload, settlement)
			if handled {
				return replayErr
			}
			var preparation *turncmd.PreparationError
			if (errors.Is(err, turncmd.ErrWebhookTurnClaimUnavailable) ||
				errors.Is(err, turncmd.ErrWebhookTurnAlreadyClaimed) || errors.As(err, &preparation)) &&
				!actorlayer.RetryExhausted(env.Attempt+1, env.MaxAttempts) {
				return actorlayer.TransientError(err)
			}
		}
		if reportErr := e.reportTerminalFailure(ctx, env, payload, err); reportErr != nil {
			return actorlayer.TransientError(reportErr)
		}
		return settlement.settle(ctx, env, payload, err)
	case <-ctx.Done():
		return actorlayer.TransientError(ctx.Err())
	}
}

func (e *SessionActorExecutor) handleScheduledQuestionTimeout(ctx context.Context, env actorlayer.Envelope, payload SessionTurnPayload) (bool, error) {
	if e == nil || e.questions == nil || e.dispatcher == nil {
		return false, nil
	}
	if !strings.EqualFold(strings.TrimSpace(payload.Source), sessionTurnSourceSchedule) && !strings.EqualFold(strings.TrimSpace(env.Namespace), baldaexecution.NamespaceScheduleInbound) {
		return false, nil
	}
	questionID, ok := questioncmd.ParseTimeoutScheduledContent(payload.Text)
	if !ok {
		return false, nil
	}
	record, settled, err := e.questions.Timeout(ctx, questionID, time.Now().UTC())
	if err != nil || !settled {
		return true, err
	}
	var interaction questioncmd.InteractionContext
	if err := json.Unmarshal([]byte(record.InteractionJSON), &interaction); err != nil {
		return true, fmt.Errorf("decode timed out question interaction: %w", err)
	}
	var resume questioncmd.ResumeTarget
	if err := json.Unmarshal([]byte(record.ResumeJSON), &resume); err != nil {
		return true, fmt.Errorf("decode timed out question resume: %w", err)
	}
	timeoutEnv, err := questioncmd.TimedOutEnvelope(resume, interaction, record.QuestionID, record.AnsweredAt)
	if err != nil {
		return true, err
	}
	_, err = e.dispatcher.Dispatch(ctx, timeoutEnv)
	return true, err
}
