//go:build integration

package actors

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/deliverycmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliveryfmt"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliveryworkflow"
	baldastate "github.com/baldaworks/balda/core/internal/apps/balda/state"
	"github.com/baldaworks/balda/core/internal/apps/balda/statetest"
	"github.com/baldaworks/balda/core/internal/apps/balda/turncmd"
	"github.com/baldaworks/go-actorlayer"
	"github.com/rs/zerolog"
)

func TestWebhookPreparationFailurePersistsBoundedOutputAndFinalDelivery(t *testing.T) {
	ctx := t.Context()
	provider, eventBus, dispatcher, tasks, allocator := newTaskActorRuntimeServices(t, ctx)
	_ = provider
	_ = eventBus
	_ = dispatcher
	_ = allocator
	const jobID = "webhook-route-123"
	if _, err := tasks.Create(ctx, baldastate.JobRecord{
		ID: jobID, SessionID: "wh-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		Objective: "private input", Status: baldastate.JobStatusRunning,
	}, "test", nil); err != nil {
		t.Fatal(err)
	}
	bus := &recordingHandlerCommandBus{}
	actor := NewSessionActor(SessionActorConfig{Dispatcher: bus, Tasks: tasks})
	report := deliverycmd.Locator{SessionID: "tg-report", ChannelType: "telegram",
		AddressKey: "10:42", AddressJSON: `{"chat_id":10,"topic_id":42}`}
	payload := SessionTurnPayload{JobID: jobID, Source: turncmd.SourceWebhook, Deliver: true,
		ReportTo: &report}
	env := testSessionTurnEnvelopeWithJobID(t, nil, jobID, turncmd.SourceWebhook)
	for range 2 {
		if err := actor.reportTerminalFailure(ctx, env, payload,
			&turncmd.PreparationError{Cause: errors.New("private provider diagnostic")}); err != nil {
			t.Fatal(err)
		}
	}
	job, found, err := tasks.Get(ctx, jobID)
	if err != nil || !found || job.Result != webhookFailureMessage {
		t.Fatalf("job output = %+v, found=%t err=%v", job, found, err)
	}
	if len(bus.commands) != 2 || bus.commands[0].ID != bus.commands[1].ID {
		t.Fatalf("final deliveries = %d, identities differ", len(bus.commands))
	}
	var delivery deliverycmd.Payload
	if err := actorlayer.UnmarshalPayload(bus.commands[0].Payload, &delivery); err != nil {
		t.Fatal(err)
	}
	if delivery.Text != webhookFailureMessage || delivery.Locator != report ||
		delivery.DeliveryFormat != deliveryfmt.DeliveryFormatNone ||
		delivery.Settlement != deliverycmd.SettlementOutbox {
		t.Fatalf("webhook failure delivery = %+v", delivery)
	}
}

func TestWebhookRecordedOutputReplaysDeliveryWithoutProvider(t *testing.T) {
	ctx := t.Context()
	provider, eventBus, dispatcher, tasks, allocator := newTaskActorRuntimeServices(t, ctx)
	_ = provider
	_ = eventBus
	_ = dispatcher
	_ = allocator
	const jobID = "webhook-route-replay"
	const sessionID = "wh-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	if _, err := tasks.Create(ctx, baldastate.JobRecord{
		ID: jobID, SessionID: sessionID, Objective: "input", Status: baldastate.JobStatusRunning,
	}, "test", nil); err != nil {
		t.Fatal(err)
	}
	if err := tasks.RecordPrivateOutput(ctx, jobID, "saved answer", false); err != nil {
		t.Fatal(err)
	}
	report := deliverycmd.Locator{SessionID: "tg-report", ChannelType: "telegram",
		AddressKey: "10:42", AddressJSON: `{"chat_id":10,"topic_id":42}`}
	payload := SessionTurnPayload{JobID: jobID, Source: turncmd.SourceWebhook, Text: "input",
		Locator: deliverycmd.Locator{SessionID: sessionID, ChannelType: "webhook",
			AddressKey: sessionID, AddressJSON: "{}"}, ReportTo: &report, Deliver: true}
	env, err := turncmd.SessionTurnEnvelope(payload)
	if err != nil {
		t.Fatal(err)
	}
	bus := &recordingHandlerCommandBus{commandErrs: []error{errors.New("delivery unavailable")}}
	actor := NewSessionActor(SessionActorConfig{Tasks: tasks, Dispatcher: bus})
	if err := actor.Handle(ctx, env); err == nil {
		t.Fatal("failed final publication settled the session command")
	}
	job, _, err := tasks.Get(ctx, jobID)
	if err != nil || job.Status != baldastate.JobStatusRunning {
		t.Fatalf("job after failed final publication = %+v, err=%v", job, err)
	}
	if err := actor.Handle(ctx, env); err != nil {
		t.Fatal(err)
	}
	job, _, err = tasks.Get(ctx, jobID)
	if err != nil || job.Status != baldastate.JobStatusCompleted || job.Result != "saved answer" {
		t.Fatalf("replayed job = %+v, err=%v", job, err)
	}
	if len(bus.commands) != 1 {
		t.Fatalf("final deliveries = %d, want one", len(bus.commands))
	}
}

func TestWebhookCanceledTurnRemainsRetryableWithoutTerminalJob(t *testing.T) {
	ctx := t.Context()
	provider, eventBus, dispatcher, tasks, allocator := newTaskActorRuntimeServices(t, ctx)
	_ = provider
	_ = eventBus
	_ = dispatcher
	_ = allocator
	const jobID = "webhook-route-canceled"
	const sessionID = "wh-bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	if _, err := tasks.Create(ctx, baldastate.JobRecord{
		ID: jobID, SessionID: sessionID, Objective: "input", Status: baldastate.JobStatusRunning,
	}, "test", nil); err != nil {
		t.Fatal(err)
	}
	payload := SessionTurnPayload{JobID: jobID, Source: turncmd.SourceWebhook, Text: "input",
		Locator: deliverycmd.Locator{SessionID: sessionID, ChannelType: "webhook",
			AddressKey: sessionID, AddressJSON: "{}"}}
	env, err := turncmd.SessionTurnEnvelope(payload)
	if err != nil {
		t.Fatal(err)
	}
	turns := NewTurnDispatcher(zerolog.Nop())
	t.Cleanup(func() { _ = turns.Shutdown(context.Background()) })
	actor := NewSessionActor(SessionActorConfig{Tasks: tasks, Turns: turns,
		Runner: callbackSessionTurnRunner{runFn: func(context.Context, SessionTurnPayload) error {
			return context.Canceled
		}}})
	if err := actor.Handle(ctx, env); err == nil {
		t.Fatal("canceled private turn settled without replay")
	}
	job, _, err := tasks.Get(ctx, jobID)
	if err != nil || job.Status != baldastate.JobStatusRunning || job.Result != "" {
		t.Fatalf("canceled private job = %+v, err=%v", job, err)
	}
}

func TestPreparationFailureDeliverySurvivesRestartWithoutDuplicate(t *testing.T) {
	ctx := context.Background()
	bus := &recordingHandlerCommandBus{}
	env := testSessionTurnEnvelope(t, nil)
	env.Attempt, env.MaxAttempts = 4, 5
	var payload SessionTurnPayload
	if err := actorlayer.UnmarshalPayload(env.Payload, &payload); err != nil {
		t.Fatal(err)
	}
	payload.Deliver = true
	reportTo := deliverycmd.Locator{SessionID: "report-session", ChannelType: "mattermost", AddressKey: "channel:thread", AddressJSON: `{"channel_id":"channel","root_id":"thread"}`}
	payload.ReportTo = &reportTo
	for range 2 {
		actor := NewSessionActor(SessionActorConfig{Dispatcher: bus})
		if err := actor.reportTerminalFailure(ctx, env, payload, &turncmd.PreparationError{Cause: errors.New("private diagnostic")}); err != nil {
			t.Fatal(err)
		}
	}
	if len(bus.commands) != 2 || bus.commands[0].ID != bus.commands[1].ID || bus.commands[0].Payload.String() != bus.commands[1].Payload.String() {
		t.Fatal("redelivery changed the durable delivery identity or payload")
	}
	var delivery deliverycmd.Payload
	if err := actorlayer.UnmarshalPayload(bus.commands[0].Payload, &delivery); err != nil {
		t.Fatal(err)
	}
	if delivery.Locator != payload.Locator {
		t.Fatal("conversational failure did not use the exact originating locator")
	}
	path := statetest.SeedSQLite(t, filepath.Join(t.TempDir(), "delivery.db"))
	store, err := baldastate.NewSQLiteProvider(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	transport := &preparationDeliveryTransport{err: deliverycmd.RetryableError(errors.New("transport unavailable"))}
	service := deliveryworkflow.New(transport, store.Jobs(), nil, nil, nil, zerolog.Nop())
	if err := service.Handle(ctx, bus.commands[0], delivery); err == nil {
		t.Fatal("unavailable transport returned success")
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = baldastate.NewSQLiteProvider(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	transport.err = nil
	service = deliveryworkflow.New(transport, store.Jobs(), nil, nil, nil, zerolog.Nop())
	for _, command := range bus.commands {
		if err := service.Handle(ctx, command, delivery); err != nil {
			t.Fatal(err)
		}
	}
	if transport.sent != 1 {
		t.Fatalf("sent = %d, want 1 after restart and duplicate", transport.sent)
	}
}

type preparationDeliveryTransport struct {
	err  error
	sent int
}

func (d *preparationDeliveryTransport) Dispatch(context.Context, deliveryworkflow.Delivery) (deliverycmd.Result, error) {
	if d.err != nil {
		return deliverycmd.Result{}, d.err
	}
	d.sent++
	return deliverycmd.Result{ProviderMessageID: "fixture-message"}, nil
}
