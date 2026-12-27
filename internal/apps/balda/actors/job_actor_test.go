package actors

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	baldaexecution "github.com/baldaworks/balda/internal/apps/balda/execution"
	"github.com/baldaworks/balda/internal/apps/balda/jobexec"
	baldajobs "github.com/baldaworks/balda/internal/apps/balda/jobs"
	"github.com/baldaworks/balda/internal/apps/balda/session"
	baldastate "github.com/baldaworks/balda/internal/apps/balda/state"
	"github.com/baldaworks/balda/internal/apps/balda/statetest"
	"github.com/baldaworks/go-actorlayer"
	actortransport "github.com/baldaworks/go-actorlayer/transport"
)

func TestTaskActorDispatchesWebhookSessionTurn(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	bus, dispatcher, tasks := newTaskActorDispatchServices(t, ctx)
	exec := NewJobActorExecutor(jobexec.New(tasks, dispatcher))
	locator := session.SessionLocator{SessionID: "tg-101-202", AddressKey: "101"}
	env, taskID, err := WebhookJobEnvelope(SessionTurnPayload{
		Text:    "handle webhook",
		Locator: locator,
		UserID:  "101",
		Source:  sessionTurnSourceWebhook,
	}, "github", "delivery-1")
	if err != nil {
		t.Fatalf("WebhookJobEnvelope() error = %v", err)
	}
	if !strings.HasPrefix(taskID, "webhook-github-") {
		t.Fatalf("task id = %q, want webhook-github-*", taskID)
	}
	if err := exec.Handle(ctx, env); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	published := lastPublishedCommandTo(t, bus, baldaexecution.ActorTypeSession, locator.SessionID)
	if baldaexecution.EnvelopeJobID(published) != taskID {
		t.Fatalf("published task id = %q, want %q", baldaexecution.EnvelopeJobID(published), taskID)
	}
	if got, want := published.Namespace, baldaexecution.NamespaceWebhookInbound; got != want {
		t.Fatalf("published namespace = %q, want %q", got, want)
	}
	if got, want := published.Kind, baldaexecution.KindWebhookEvent; got != want {
		t.Fatalf("published kind = %q, want %q", got, want)
	}
	task, ok, err := tasks.Get(ctx, taskID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if !ok {
		t.Fatalf("task %q not found", taskID)
	}
	if task.Status != baldastate.JobStatusRunning {
		t.Fatalf("task status = %q, want %q", task.Status, baldastate.JobStatusRunning)
	}
}

func TestJobActorReplaysWebhookAfterJobRecordCreation(t *testing.T) {
	ctx := context.Background()
	bus, dispatcher, tasks := newTaskActorDispatchServices(t, ctx)
	bus.commandErrs = []error{errors.New("command transport unavailable")}
	locator := session.SessionLocator{ChannelType: "webhook", AddressKey: "wh-test", AddressJSON: `{}`, SessionID: "wh-test"}
	env, jobID, err := WebhookJobEnvelope(SessionTurnPayload{
		Text: "handle event", Locator: locator, Source: sessionTurnSourceWebhook,
		DedupeKey: "webhook:events:req-1",
	}, "events", "req-1")
	if err != nil {
		t.Fatal(err)
	}
	if err := NewJobActorExecutor(jobexec.New(tasks, dispatcher)).Handle(ctx, env); err == nil {
		t.Fatal("failed SessionActor publication was accepted")
	}
	stored, found, err := tasks.Get(ctx, jobID)
	if err != nil || !found || stored.Status != baldastate.JobStatusCreated {
		t.Fatalf("job after failed publication = %+v, found=%t, err=%v", stored, found, err)
	}
	if err := NewJobActorExecutor(jobexec.New(tasks, dispatcher)).Handle(ctx, env); err != nil {
		t.Fatalf("restarted JobActor did not republish: %v", err)
	}
	first := lastPublishedCommandTo(t, bus, baldaexecution.ActorTypeSession, locator.SessionID)
	if first.ID == "" || first.DedupeKey == "" || baldaexecution.EnvelopeJobID(first) != jobID {
		t.Fatalf("replayed turn identity = %+v", first)
	}
	before := len(bus.commands)
	if err := NewJobActorExecutor(jobexec.New(tasks, dispatcher)).Handle(ctx, env); err != nil {
		t.Fatalf("running JobActor redelivery: %v", err)
	}
	if len(bus.commands) != before {
		t.Fatalf("running JobActor redelivery republished: commands=%d, want %d", len(bus.commands), before)
	}
	stored, found, err = tasks.Get(ctx, jobID)
	if err != nil || !found || stored.Status != baldastate.JobStatusRunning {
		t.Fatalf("job after replay = %+v, found=%t, err=%v", stored, found, err)
	}
}

func TestTaskActorRejectsWebhookSessionTurnWithoutEnvelopeJobID(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	_, dispatcher, tasks := newTaskActorDispatchServices(t, ctx)
	exec := NewJobActorExecutor(jobexec.New(tasks, dispatcher))
	locator := session.SessionLocator{SessionID: "tg-101-202", AddressKey: "101"}
	env, _, err := WebhookJobEnvelope(SessionTurnPayload{
		Text:    "handle webhook",
		Locator: locator,
		UserID:  "101",
		Source:  sessionTurnSourceWebhook,
	}, "github", "delivery-1")
	if err != nil {
		t.Fatalf("WebhookJobEnvelope() error = %v", err)
	}
	env.Meta = nil

	err = exec.Handle(ctx, env)
	if err == nil {
		t.Fatal("Handle() error = nil, want policy error")
	}
	if got, want := actorlayer.ClassifyError(err), actorlayer.ErrorKindPolicy; got != want {
		t.Fatalf("Handle() error kind = %q, want %q (err=%v)", got, want, err)
	}
}

func TestTaskActorRejectsNonWebhookSessionTurnTask(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	_, dispatcher, tasks := newTaskActorDispatchServices(t, ctx)
	exec := NewJobActorExecutor(jobexec.New(tasks, dispatcher))
	locator := session.SessionLocator{SessionID: "tg-101-202", AddressKey: "101"}
	data, err := json.Marshal(jobEnvelopePayload{
		Kind: jobPayloadKindWebhookSessionTurn,
		SessionTurn: &SessionTurnPayload{
			Text:    "repeat the review",
			Locator: locator,
			UserID:  "101",
			Source:  sessionTurnSourceTelegram,
		},
	})
	if err != nil {
		t.Fatalf("Marshal(jobEnvelopePayload) error = %v", err)
	}

	err = exec.Handle(ctx, actorlayer.Envelope{
		ID:        "task-1",
		Namespace: baldaexecution.NamespaceHumanInbound,
		Kind:      baldaexecution.KindMessage,
		To:        actorlayer.ActorAddress{Target: baldaexecution.ActorTypeJob, Key: "turn-1"},
		Meta:      baldaexecution.WithSessionIDMeta(nil, locator.SessionID),
		Payload: actorlayer.Payload{
			Encoding: actorlayer.EncodingJSON,
			Data:     data,
		},
	})
	if err == nil {
		t.Fatal("Handle() error = nil, want policy error")
	}
	if got, want := actorlayer.ClassifyError(err), actorlayer.ErrorKindPolicy; got != want {
		t.Fatalf("Handle() error kind = %q, want %q (err=%v)", got, want, err)
	}
}

func TestScheduledJobEnvelopeDispatchesSessionTurn(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	bus, dispatcher, tasks := newTaskActorDispatchServices(t, ctx)
	exec := NewJobActorExecutor(jobexec.New(tasks, dispatcher))
	locator := session.SessionLocator{SessionID: "tg-101-202", ChannelType: "telegram", AddressKey: "101:202", AddressJSON: `{"chat_id":101,"topic_id":202}`}
	env, err := ScheduledJobEnvelope("daily", "summarize", locator, nil, "101", 0, "tick-1")
	if err != nil {
		t.Fatalf("ScheduledJobEnvelope() error = %v", err)
	}
	if err := exec.Handle(ctx, env); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	published := lastPublishedCommandTo(t, bus, baldaexecution.ActorTypeSession, baldaexecution.EnvelopeSessionID(env))
	if published.Namespace != baldaexecution.NamespaceScheduleInbound {
		t.Fatalf("published namespace = %q, want %q", published.Namespace, baldaexecution.NamespaceScheduleInbound)
	}
}

func TestScheduledJobReplayPublishesSessionTurnAfterJobWasCreated(t *testing.T) {
	ctx := t.Context()
	bus, dispatcher, tasks := newTaskActorDispatchServices(t, ctx)
	exec := NewJobActorExecutor(jobexec.New(tasks, dispatcher))
	locator := session.SessionLocator{SessionID: "tg-101-202", ChannelType: "telegram", AddressKey: "101:202", AddressJSON: `{"chat_id":101,"topic_id":202}`}
	env, err := ScheduledJobEnvelope("daily", "summarize", locator, nil, "101", 0, "daily@slot")
	if err != nil {
		t.Fatal(err)
	}
	bus.commandErrs = []error{errors.New("session publish interrupted")}
	if err := exec.Handle(ctx, env); err == nil {
		t.Fatal("first scheduled dispatch succeeded despite publish failure")
	}
	if err := exec.Handle(ctx, env); err != nil {
		t.Fatalf("replay = %v", err)
	}
	published := lastPublishedCommandTo(t, bus, baldaexecution.ActorTypeSession, baldaexecution.EnvelopeSessionID(env))
	if published.DedupeKey != env.DedupeKey+":session" {
		t.Fatalf("replay key = %q", published.DedupeKey)
	}
	jobID := baldaexecution.EnvelopeJobID(env)
	job, found, err := tasks.Get(ctx, jobID)
	if err != nil || !found || job.Status != baldastate.JobStatusRunning {
		t.Fatalf("replayed job = %+v, %v", job, err)
	}
}

func TestJobActorReplaysOldOneShotWireInOrdinarySession(t *testing.T) {
	bus := &recordingHandlerCommandBus{}
	executor := NewJobActorExecutor(jobexec.NewWithScheduleModes(nil, bus, actorScheduleModeFixture{oneShot: true}))
	locator := session.SessionLocator{SessionID: "tg-9001-0", ChannelType: "telegram",
		AddressKey: "9001:0", AddressJSON: `{"chat_id":9001,"topic_id":0}`}
	data, err := actorlayer.MarshalPayload(jobEnvelopePayload{Kind: jobPayloadKindScheduledJob,
		ScheduledJob: &scheduledJobPayload{JobID: "wait-old", Content: "wake", Locator: locator, UserID: "tg-101"}})
	if err != nil {
		t.Fatal(err)
	}
	env := actorlayer.Envelope{ID: "old-wire", Meta: baldaexecution.WithJobIDMeta(nil, "scheduled-wait-old"), Payload: data}
	if err := executor.Handle(t.Context(), env); err != nil {
		t.Fatal(err)
	}
	turn := lastPublishedCommandTo(t, bus, baldaexecution.ActorTypeSession, locator.SessionID)
	var payload SessionTurnPayload
	if err := actorlayer.UnmarshalPayload(turn.Payload, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Locator.SessionID != locator.SessionID || payload.ReportTo != nil || payload.Deliver ||
		payload.ScheduleOneShot == nil || !*payload.ScheduleOneShot {
		t.Fatalf("old one-shot replay = %+v", payload)
	}
}

func lastPublishedCommandTo(t *testing.T, bus *recordingHandlerCommandBus, target string, key string) actorlayer.Envelope {
	t.Helper()
	for i := len(bus.commands) - 1; i >= 0; i-- {
		env := bus.commands[i]
		if env.To.Target == target && env.To.Key == key {
			return env
		}
	}
	data, _ := json.MarshalIndent(bus.commands, "", "  ")
	t.Fatalf("no published command to %s:%s; published=%s", target, key, string(data))
	return actorlayer.Envelope{}
}

type testJobServices struct {
	*baldajobs.JobLifecycleService
	*baldajobs.JobEventsService
	*baldajobs.DeliveryService
}

func newTaskActorRuntimeServices(t *testing.T, ctx context.Context) (baldastate.Provider, *recordingHandlerCommandBus, actortransport.Dispatcher, *testJobServices, any) {
	t.Helper()
	provider, err := baldastate.NewSQLiteProvider(ctx, statetest.TempSQLite(t))
	if err != nil {
		t.Fatalf("NewSQLiteProvider() error = %v", err)
	}
	t.Cleanup(func() {
		_ = provider.Close()
	})
	bus := &recordingHandlerCommandBus{}
	dispatcher := actortransport.Dispatcher(bus)
	lifecycle, err := baldajobs.NewJobLifecycleServiceForTests(provider.Jobs(), bus)
	if err != nil {
		t.Fatalf("NewJobLifecycleServiceForTests() error = %v", err)
	}
	events, err := baldajobs.NewJobEventsServiceForTests(provider.Jobs(), bus)
	if err != nil {
		t.Fatalf("NewJobEventsServiceForTests() error = %v", err)
	}
	delivery, err := baldajobs.NewDeliveryServiceForTests(provider.Jobs())
	if err != nil {
		t.Fatalf("NewDeliveryServiceForTests() error = %v", err)
	}
	return provider, bus, dispatcher, &testJobServices{
		JobLifecycleService: lifecycle,
		JobEventsService:    events,
		DeliveryService:     delivery,
	}, nil
}

func newTaskActorDispatchServices(t *testing.T, ctx context.Context) (*recordingHandlerCommandBus, actortransport.Dispatcher, *testJobServices) {
	t.Helper()
	_, bus, dispatcher, tasks, _ := newTaskActorRuntimeServices(t, ctx)
	return bus, dispatcher, tasks
}
