//go:build unit || (!integration && !e2e)

package actors

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/actorcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliverycmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/jobexec"
	"github.com/baldaworks/balda/core/internal/apps/balda/turncmd"
	"github.com/baldaworks/go-actorlayer"
	"github.com/rs/zerolog"
)

type observedScheduleQueue struct {
	*TurnDispatcher
	positions chan int
}

func (q *observedScheduleQueue) Enqueue(ctx context.Context, task TurnTask) (<-chan error, int, error) {
	result, position, err := q.TurnDispatcher.Enqueue(ctx, task)
	q.positions <- position
	return result, position, err
}

func TestScheduleProviderSwitchSerializesPrivateGenerations(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	queue := &observedScheduleQueue{NewTurnDispatcher(zerolog.Nop()), make(chan int, 2)}
	defer func() {
		cancel()
		_ = queue.Shutdown(context.Background())
	}()
	bus := &recordingHandlerCommandBus{}
	jobActor := NewJobActorExecutor(jobexec.New(nil, bus))
	started := make(chan SessionTurnPayload, 2)
	release := make(chan struct{})
	sessionActor := NewSessionActor(SessionActorConfig{
		Turns: queue, Runner: callbackSessionTurnRunner{runFn: func(ctx context.Context, p SessionTurnPayload) error {
			started <- p
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-release:
				return nil
			}
		}},
	})
	results := make(chan error, 2)
	recipient := deliverycmd.Locator{ChannelType: "telegram", AddressKey: "9001:0", SessionID: "tg-9001-0"}
	for i, id := range []string{"alpha", "beta"} {
		generation := int64(i)
		env, err := turncmd.ScheduledJobPayload{
			JobID: "daily", Content: "review", KeepSession: true, ProviderID: id,
			SessionGeneration: generation, ReportTo: &recipient,
		}.Envelope("manual:" + id)
		if err != nil {
			t.Fatal(err)
		}
		if err := jobActor.Handle(ctx, env); err != nil {
			t.Fatal(err)
		}
		wantSession := turncmd.RetainedScheduledExecutionSessionID("daily", generation)
		if wantSession != actorcmd.EnvelopeSessionID(env) || len(bus.commands) != i+1 || bus.commands[i].To.Key != wantSession {
			t.Fatalf("wrong generation %d in job or session envelope", i)
		}
		turn := bus.commands[i]
		go func() { results <- sessionActor.enqueueTurn(ctx, turn) }()
		select {
		case position := <-queue.positions:
			if position != i {
				t.Fatalf("provider %s queue position = %d, want %d", id, position, i)
			}
		case err := <-results:
			t.Fatalf("turn settled before enqueue: %v", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		if i == 1 {
			close(release)
		}
		select {
		case p := <-started:
			if p.ProviderID != id || p.SessionGeneration != generation || p.Locator.SessionID != wantSession ||
				p.UserID != turncmd.ScheduledExecutionUserID(wantSession) || p.ReportTo == nil || p.ReportTo.SessionID != recipient.SessionID {
				t.Fatalf("provider %s got wrong execution context: %+v", id, p)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	if bus.commands[0].To.Key == bus.commands[1].To.Key {
		t.Fatal("second provider inherited the first context")
	}
	for range 2 {
		select {
		case err := <-results:
			if err != nil {
				t.Fatal(err)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
}

func TestWebhookJobPreservesProviderThroughSessionDispatch(t *testing.T) {
	bus := &recordingHandlerCommandBus{}
	jobActor := NewJobActorExecutor(jobexec.New(nil, bus))
	locator := deliverycmd.Locator{ChannelType: turncmd.SourceWebhook, SessionID: "wh-" + strings.Repeat("1", 32)}
	env, _, err := turncmd.WebhookJobEnvelope(turncmd.SessionTurnPayload{
		Source: turncmd.SourceWebhook, Text: "review", Locator: locator, ProviderID: "beta",
	}, "orders", "one")
	if err != nil {
		t.Fatal(err)
	}
	if err := jobActor.Handle(t.Context(), env); err != nil {
		t.Fatal(err)
	}
	if len(bus.commands) != 1 {
		t.Fatalf("published %d session commands", len(bus.commands))
	}
	var payload turncmd.SessionTurnPayload
	if err := actorlayer.UnmarshalPayload(bus.commands[0].Payload, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.ProviderID != "beta" || payload.Locator != locator {
		t.Fatalf("webhook target = %q/%q", payload.ProviderID, payload.Locator.SessionID)
	}
}
