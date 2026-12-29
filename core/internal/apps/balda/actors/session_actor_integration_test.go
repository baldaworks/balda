//go:build integration

package actors

import (
	"context"
	"errors"
	"strings"
	"testing"

	baldaexecution "github.com/baldaworks/balda/core/internal/apps/balda/execution"
	baldasession "github.com/baldaworks/balda/core/internal/apps/balda/session"
	baldastate "github.com/baldaworks/balda/core/internal/apps/balda/state"
	"github.com/baldaworks/balda/core/internal/apps/balda/turncmd"
	"github.com/baldaworks/go-actorlayer"
)

func TestWebhookClaimWriteFailureKeepsUnstartedTurnRetryable(t *testing.T) {
	ctx := t.Context()
	provider, bus, dispatcher, tasks, allocator := newTaskActorRuntimeServices(t, ctx)
	_ = provider
	_ = bus
	_ = allocator
	const jobID = "webhook-route-retry"
	if created, err := tasks.Create(ctx, baldastate.JobRecord{
		ID: jobID, SessionID: "wh-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Objective: "input",
		Status: baldastate.JobStatusRunning, PrivateRunKind: baldastate.PrivateRunKindWebhook,
	}, "job.actor", nil); err != nil || !created {
		t.Fatalf("create webhook job = %t, %v", created, err)
	}
	payload := SessionTurnPayload{JobID: jobID, Source: turncmd.SourceWebhook,
		Locator: baldasession.SessionLocator{SessionID: "wh-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			ChannelType: "webhook", AddressKey: "wh-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", AddressJSON: "{}"},
		Text: "input", DedupeKey: jobID + ":session"}
	env, err := turncmd.SessionTurnEnvelope(payload)
	if err != nil {
		t.Fatal(err)
	}
	actor := NewSessionActor(SessionActorConfig{Turns: immediateTurnQueue{}, Tasks: tasks,
		Dispatcher: dispatcher, Runner: callbackSessionTurnRunner{runFn: func(context.Context, SessionTurnPayload) error {
			return turncmd.ErrWebhookTurnClaimUnavailable
		}}})
	if err := actor.Handle(ctx, env); err == nil || !actorlayer.IsRetryableError(err) {
		t.Fatalf("unstarted turn error = %v, want retryable", err)
	}
	actor.runner = callbackSessionTurnRunner{runFn: func(context.Context, SessionTurnPayload) error {
		return &turncmd.PreparationError{Cause: errors.New("restore private session failed")}
	}}
	if err := actor.Handle(ctx, env); err == nil || !actorlayer.IsRetryableError(err) {
		t.Fatalf("private session preparation error = %v, want retryable", err)
	}
	job, found, err := tasks.Get(ctx, jobID)
	if err != nil || !found || job.Status != baldastate.JobStatusRunning || job.Result != "" {
		t.Fatalf("unstarted turn changed job: %+v, found=%t err=%v", job, found, err)
	}
}

func TestWebhookInterruptedClaimRecordsIndeterminateFailure(t *testing.T) {
	ctx := t.Context()
	provider, bus, dispatcher, tasks, allocator := newTaskActorRuntimeServices(t, ctx)
	_ = provider
	_ = bus
	_ = allocator
	const jobID = "webhook-route-interrupted"
	if created, err := tasks.Create(ctx, baldastate.JobRecord{
		ID: jobID, SessionID: "wh-bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", Objective: "input",
		Status: baldastate.JobStatusRunning, PrivateRunKind: baldastate.PrivateRunKindWebhook,
	}, "job.actor", nil); err != nil || !created {
		t.Fatalf("create webhook job = %t, %v", created, err)
	}
	payload := SessionTurnPayload{JobID: jobID, Source: turncmd.SourceWebhook,
		Locator: baldasession.SessionLocator{SessionID: "wh-bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
			ChannelType: "webhook", AddressKey: "wh-bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", AddressJSON: "{}"},
		Text: "input", DedupeKey: jobID + ":session"}
	env, err := turncmd.SessionTurnEnvelope(payload)
	if err != nil {
		t.Fatal(err)
	}
	env.MaxAttempts = 3
	actor := NewSessionActor(SessionActorConfig{Turns: immediateTurnQueue{}, Tasks: tasks,
		Dispatcher: dispatcher, Runner: callbackSessionTurnRunner{runFn: func(context.Context, SessionTurnPayload) error {
			return turncmd.ErrWebhookTurnAlreadyClaimed
		}}})
	if err := actor.Handle(ctx, env); err == nil || !actorlayer.IsRetryableError(err) {
		t.Fatalf("possibly active turn error = %v, want retryable", err)
	}
	job, found, err := tasks.Get(ctx, jobID)
	if err != nil || !found || job.Status != baldastate.JobStatusRunning || job.Result != "" {
		t.Fatalf("possibly active turn changed job: %+v, found=%t err=%v", job, found, err)
	}
	env.Attempt = 2
	if err := actor.Handle(ctx, env); err != nil {
		t.Fatalf("ambiguous turn was not settled: %v", err)
	}
	job, found, err = tasks.Get(ctx, jobID)
	if err != nil || !found || job.Status != baldastate.JobStatusFailed ||
		job.Result != webhookFailureMessage || !strings.Contains(job.Error, "outcome unknown") {
		t.Fatalf("ambiguous turn outcome = %+v, found=%t err=%v", job, found, err)
	}
}

func TestSessionActorRedirectsOldRecurringTurnBeforeChatQueue(t *testing.T) {
	ctx := t.Context()
	_, bus, dispatcher, tasks, _ := newTaskActorRuntimeServices(t, ctx)
	recipient := baldasession.SessionLocator{SessionID: "tg-9001-0", ChannelType: "telegram",
		AddressKey: "9001:0", AddressJSON: `{"chat_id":9001,"topic_id":0}`}
	jobID := "scheduled-daily-old"
	if created, err := tasks.Create(ctx, baldastate.JobRecord{ID: jobID, SessionID: recipient.SessionID,
		Objective: "review", Status: baldastate.JobStatusRunning, AssignedActor: "session:" + recipient.SessionID},
		"job.actor", map[string]any{"source": "old-wire"}); err != nil || !created {
		t.Fatalf("create pre-upgrade job = %t, %v", created, err)
	}
	env, err := turncmd.SessionTurnEnvelope(turncmd.SessionTurnPayload{
		JobID: jobID, ScheduledJobID: "daily", Source: turncmd.SourceSchedule,
		Locator: recipient, UserID: "tg-101", Text: "review", Deliver: false,
	})
	if err != nil {
		t.Fatal(err)
	}
	actor := NewSessionActor(SessionActorConfig{Dispatcher: dispatcher, Tasks: tasks, Modes: actorScheduleModeFixture{}})
	if err := actor.enqueueTurn(t.Context(), env); err != nil {
		t.Fatal(err)
	}
	if len(bus.commands) != 1 {
		t.Fatalf("redirected commands = %d", len(bus.commands))
	}
	privateID := turncmd.ScheduledExecutionSessionID(jobID)
	if bus.commands[0].To.Key != privateID {
		t.Fatalf("redirect destination = %+v", bus.commands[0].To)
	}
	var redirected turncmd.SessionTurnPayload
	if err := actorlayer.UnmarshalPayload(bus.commands[0].Payload, &redirected); err != nil {
		t.Fatal(err)
	}
	if redirected.Locator.SessionID != privateID || redirected.ReportTo != nil || redirected.Deliver ||
		redirected.ScheduleOneShot == nil || *redirected.ScheduleOneShot {
		t.Fatalf("redirected turn = %+v", redirected)
	}
	job, found, err := tasks.Get(ctx, jobID)
	if err != nil || !found || job.SessionID != privateID || job.AssignedActor != "session:"+privateID {
		t.Fatalf("pre-upgrade job still scoped to chat: %+v, %t, %v", job, found, err)
	}
	canceled, err := tasks.CancelBySession(ctx, recipient.SessionID, "control.actor", "chat canceled")
	if err != nil || len(canceled) != 0 {
		t.Fatalf("chat cancel affected schedule: %v, %v", canceled, err)
	}
}

func TestSessionActorSettleSessionTurnResultMarksTaskFailedWithoutRetry(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	provider, bus, dispatcher, tasks, allocator := newTaskActorRuntimeServices(t, ctx)
	_ = provider
	_ = bus
	_ = dispatcher
	_ = allocator
	created, err := tasks.Create(ctx, baldastate.JobRecord{
		ID:        "task-session-failed",
		SessionID: "tg-9001-77",
		Objective: "run session task",
		Status:    baldastate.JobStatusRunning,
	}, "test", nil)
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if !created {
		t.Fatal("Create() created = false, want true")
	}

	exec := &sessionActorExecutor{tasks: tasks}
	runErr := errors.New("runner failed")
	env := testSessionTurnEnvelopeWithJobID(t, nil, "task-session-failed", sessionTurnSourceWebhook)
	env.Namespace = baldaexecution.NamespaceWebhookInbound
	payload := SessionTurnPayload{JobID: "task-session-failed", Source: sessionTurnSourceWebhook}
	settlement := newSessionSettlementCoordinator(exec.tasks, exec.scheduler)

	if err := settlement.settle(ctx, env, payload, runErr); err != nil {
		t.Fatalf("settle() error = %v, want nil after recording task failure", err)
	}

	task, ok, err := tasks.Get(ctx, baldaexecution.EnvelopeJobID(env))
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if !ok {
		t.Fatalf("Get() found = false for task %q", baldaexecution.EnvelopeJobID(env))
	}
	if task.Status != baldastate.JobStatusFailed {
		t.Fatalf("task status = %q, want %q", task.Status, baldastate.JobStatusFailed)
	}
}

func TestSessionActorSettleSessionTurnResultMarksTaskCanceledWithoutRetry(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	provider, bus, dispatcher, tasks, allocator := newTaskActorRuntimeServices(t, ctx)
	_ = provider
	_ = bus
	_ = dispatcher
	_ = allocator
	created, err := tasks.Create(ctx, baldastate.JobRecord{
		ID:        "task-session-canceled",
		SessionID: "tg-9001-77",
		Objective: "run session task",
		Status:    baldastate.JobStatusRunning,
	}, "test", nil)
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if !created {
		t.Fatal("Create() created = false, want true")
	}

	exec := &sessionActorExecutor{tasks: tasks}
	env := testSessionTurnEnvelopeWithJobID(t, nil, "task-session-canceled", sessionTurnSourceWebhook)
	env.Namespace = baldaexecution.NamespaceWebhookInbound
	payload := SessionTurnPayload{JobID: "task-session-canceled", Source: sessionTurnSourceWebhook}
	settlement := newSessionSettlementCoordinator(exec.tasks, exec.scheduler)

	if err := settlement.settle(ctx, env, payload, context.Canceled); err != nil {
		t.Fatalf("settle() error = %v, want nil after recording task cancellation", err)
	}

	task, ok, err := tasks.Get(ctx, baldaexecution.EnvelopeJobID(env))
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if !ok {
		t.Fatalf("Get() found = false for task %q", baldaexecution.EnvelopeJobID(env))
	}
	if task.Status != baldastate.JobStatusCanceled {
		t.Fatalf("task status = %q, want %q", task.Status, baldastate.JobStatusCanceled)
	}
}

func TestSessionActorEnqueueTurnSkipsDeadLetteredTask(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	provider, bus, dispatcher, tasks, allocator := newTaskActorRuntimeServices(t, ctx)
	_ = provider
	_ = bus
	_ = dispatcher
	_ = allocator
	if _, err := tasks.Create(ctx, baldastate.JobRecord{
		ID:        "task-session-deadlettered",
		SessionID: "tg-9001-77",
		Objective: "run session task",
		Status:    baldastate.JobStatusDeadLettered,
	}, "test", nil); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	turns := &fakeTurnDispatcher{}
	exec := &sessionActorExecutor{
		turns:  turns,
		runner: fakeSessionTurnRunner{},
		tasks:  tasks,
	}
	env := testSessionTurnEnvelopeWithJobID(t, nil, "task-session-deadlettered", sessionTurnSourceWebhook)
	env.Namespace = baldaexecution.NamespaceWebhookInbound

	if err := exec.enqueueTurn(ctx, env); err != nil {
		t.Fatalf("enqueueTurn() error = %v, want nil noop for deadlettered task", err)
	}
	if len(turns.enqueueCalls) != 0 {
		t.Fatalf("Enqueue calls = %d, want 0 for deadlettered task", len(turns.enqueueCalls))
	}
}
