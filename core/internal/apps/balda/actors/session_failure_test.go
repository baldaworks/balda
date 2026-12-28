//go:build unit || (!integration && !e2e)

package actors

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/deliverycmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/turncmd"
	"github.com/baldaworks/go-actorlayer"
	"github.com/rs/zerolog"
)

func TestPreparationFailureDeliveryPolicy(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name    string
		attempt int
		deliver bool
		cause   error
		want    int
		source  string
	}{
		{"retry remains", 3, true, &turncmd.PreparationError{Cause: errors.New("secret")}, 0, ""},
		{"exhausted", 4, true, &turncmd.PreparationError{Cause: errors.New("secret")}, 1, ""},
		{"permanent", 0, true, &turncmd.PreparationError{Cause: actorlayer.PermanentError(errors.New("secret"))}, 1, ""},
		{"unhandled execution failure", 4, true, errors.New("secret"), 1, ""},
		{"canceled", 4, true, &turncmd.PreparationError{Cause: context.Canceled}, 0, ""},
		{"silent invocation", 4, false, &turncmd.PreparationError{Cause: errors.New("secret")}, 0, ""},
		{"automatic unhandled failure", 4, true, errors.New("secret"), 0, turncmd.SourceAuto},
		{"schedule unhandled failure", 4, true, errors.New("secret"), 0, turncmd.SourceSchedule},
	} {
		t.Run(test.name, func(t *testing.T) {
			bus := &recordingHandlerCommandBus{}
			actor := NewSessionActor(SessionActorConfig{Dispatcher: bus})
			env := testSessionTurnEnvelope(t, nil)
			env.Attempt, env.MaxAttempts = test.attempt, 5
			var payload SessionTurnPayload
			if err := actorlayer.UnmarshalPayload(env.Payload, &payload); err != nil {
				t.Fatal(err)
			}
			payload.Deliver = test.deliver
			if test.source != "" {
				payload.Source = test.source
			}
			if err := actor.reportTerminalFailure(context.Background(), env, payload, test.cause); err != nil {
				t.Fatal(err)
			}
			if len(bus.commands) != test.want {
				t.Fatalf("delivery count = %d, want %d", len(bus.commands), test.want)
			}
			if test.want == 0 {
				return
			}
			var delivery deliverycmd.Payload
			if err := actorlayer.UnmarshalPayload(bus.commands[0].Payload, &delivery); err != nil {
				t.Fatal(err)
			}
			if delivery.Text != terminalFailureMessage || strings.Contains(delivery.Text, "secret") {
				t.Fatalf("unsafe failure message: %q", delivery.Text)
			}
			if delivery.Settlement != deliverycmd.SettlementOutbox || delivery.Locator != payload.Locator {
				t.Fatalf("wrong delivery contract: %+v", delivery)
			}
		})
	}
}

func TestPreparationFailurePublicationFailureIsNotSuccess(t *testing.T) {
	bus := &recordingHandlerCommandBus{commandErrs: []error{errors.New("queue unavailable")}}
	actor := NewSessionActor(SessionActorConfig{Dispatcher: bus})
	env := testSessionTurnEnvelope(t, nil)
	env.Attempt, env.MaxAttempts = 4, 5
	var payload SessionTurnPayload
	if err := actorlayer.UnmarshalPayload(env.Payload, &payload); err != nil {
		t.Fatal(err)
	}
	payload.Deliver = true
	err := actor.reportTerminalFailure(context.Background(), env, payload, &turncmd.PreparationError{Cause: errors.New("secret")})
	if err == nil || len(bus.commands) != 0 {
		t.Fatalf("publication failure = %v, commands = %d", err, len(bus.commands))
	}
}

func TestSessionActorReportsExhaustedPreparationFailure(t *testing.T) {
	ctx := context.Background()
	turns := NewTurnDispatcher(zerolog.Nop())
	t.Cleanup(func() { _ = turns.Shutdown(context.Background()) })
	bus := &recordingHandlerCommandBus{}
	cause := &turncmd.PreparationError{Cause: errors.New("fixture error")}
	actor := NewSessionActor(SessionActorConfig{Turns: turns, Dispatcher: bus,
		Runner: callbackSessionTurnRunner{runFn: func(context.Context, SessionTurnPayload) error { return cause }}})
	env := testSessionTurnEnvelope(t, nil)
	env.Attempt, env.MaxAttempts = 4, 5
	var payload SessionTurnPayload
	if err := actorlayer.UnmarshalPayload(env.Payload, &payload); err != nil {
		t.Fatal(err)
	}
	payload.Deliver = true
	data, err := actorlayer.MarshalPayload(payload)
	if err != nil {
		t.Fatal(err)
	}
	env.Payload = data
	if err := actor.Handle(ctx, env); !errors.Is(err, cause) {
		t.Fatalf("Handle() = %v, want original failure for deadletter settlement", err)
	}
	if len(bus.commands) != 1 {
		t.Fatalf("failure deliveries = %d, want 1", len(bus.commands))
	}
}
