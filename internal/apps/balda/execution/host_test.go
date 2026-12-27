//go:build unit || (!integration && !e2e)

package execution

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/baldaworks/go-actorlayer"
	actorengine "github.com/baldaworks/go-actorlayer/engine"
)

func TestRuntime_HandleCommandDispatchesActor(t *testing.T) {
	bus := &recordingCommandBus{}
	actor := &testActor{address: actorlayer.WildcardAddress(ActorTypeSession)}
	registry := newTestRegistry(t, actor)
	runtime := newRuntimeForTest(bus, registry)
	if err := handleRuntimeDelivery(runtime, context.Background(), testDelivery{env: runtimeTestEnvelope("ok", actorlayer.ActorAddress{Target: ActorTypeSession, Key: "s-1"})}); err != nil {
		t.Fatalf("handleDelivery() error = %v", err)
	}
	if actor.calls != 1 {
		t.Fatalf("actor calls = %d, want 1", actor.calls)
	}
}

func TestRuntime_HandleCommandDispatchesActorWithNormalizedAddress(t *testing.T) {
	bus := &recordingCommandBus{}
	actor := &testActor{address: "  SESSION:S-1  "}
	registry := newTestRegistry(t, actor)
	runtime := newRuntimeForTest(bus, registry)
	if err := handleRuntimeDelivery(runtime, context.Background(), testDelivery{env: runtimeTestEnvelope("normalized", actorlayer.ActorAddress{Target: ActorTypeSession, Key: "s-1"})}); err != nil {
		t.Fatalf("handleDelivery() error = %v", err)
	}
	if actor.calls != 1 {
		t.Fatalf("actor calls = %d, want 1", actor.calls)
	}
}

func TestRuntimeAddressOf(t *testing.T) {
	tests := []struct {
		name     string
		env      actorlayer.Envelope
		haveAddr string
		wantErr  string
	}{
		{
			name:    "empty address",
			env:     runtimeTestEnvelope("empty-address", actorlayer.ActorAddress{}),
			wantErr: "actor target is required",
		},
		{
			name:     "known actor",
			env:      runtimeTestEnvelope("known", actorlayer.ActorAddress{Target: ActorTypeSession, Key: "s-1"}),
			haveAddr: "session:s-1",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotAddr, err := executionAddressOf(tt.env)
			if tt.wantErr != "" {
				if err == nil {
					t.Fatalf("executionAddressOf() error = nil, want contains %q", tt.wantErr)
				}
				if got, want := err.Error(), tt.wantErr; !strings.Contains(got, want) {
					t.Fatalf("executionAddressOf() error = %q, want contains %q", got, want)
				}
				return
			}
			if err != nil {
				t.Fatalf("executionAddressOf() error = %v, want nil", err)
			}
			if gotAddr != tt.haveAddr {
				t.Fatalf("executionAddressOf() address = %q, want %q", gotAddr, tt.haveAddr)
			}
		})
	}
}

func TestActorLaneKeyFromEnvelopeUsesQualifiedDeliveryKey(t *testing.T) {
	env := actorlayer.Envelope{
		Namespace: NamespaceAgentResult,
		Meta:      WithJobIDMeta(nil, "task-1"),
		To:        actorlayer.ActorAddress{Target: ActorTypeDelivery, Key: "telegram:9001:77"},
	}

	if got := actorLaneKeyFromEnvelope(env); got != "delivery:telegram:9001:77" {
		t.Fatalf("actorLaneKeyFromEnvelope() = %q, want %q", got, "delivery:telegram:9001:77")
	}
}

func TestActorLaneKeyFromEnvelopeDoesNotSerializeSessionCommandsAheadOfMailbox(t *testing.T) {
	t.Parallel()

	first := runtimeTestEnvelope("command-1", actorlayer.ActorAddress{Target: ActorTypeSession, Key: "session-1"})
	second := runtimeTestEnvelope("command-2", actorlayer.ActorAddress{Target: ActorTypeSession, Key: "session-1"})

	firstLane := actorLaneKeyFromEnvelope(first)
	secondLane := actorLaneKeyFromEnvelope(second)
	if firstLane == secondLane {
		t.Fatalf("session command lanes are both %q; TurnDispatcher must own per-session serialization", firstLane)
	}
	if firstLane != "session-command:command-1" {
		t.Fatalf("first session command lane = %q, want %q", firstLane, "session-command:command-1")
	}
}

func TestRuntime_UnknownActorDeadLettersMessage(t *testing.T) {
	registry := newTestRegistry(t)
	runtime := newRuntimeForTest(&recordingCommandBus{}, registry)
	var deadletterReason string
	var retried bool
	err := handleRuntimeDelivery(runtime, context.Background(), testDelivery{
		env: runtimeTestEnvelope("unknown", actorlayer.ActorAddress{Target: ActorTypeSession, Key: "s-1"}),
		deadletter: func(_ context.Context, reason string) error {
			deadletterReason = reason
			return nil
		},
		retry: func(context.Context, time.Duration, string) error {
			retried = true
			return nil
		},
	})
	if err != nil {
		t.Fatalf("handleDelivery() error = %v", err)
	}
	if deadletterReason == "" {
		t.Fatal("DeadLetter() was not called")
	}
	if got := deadletterReason; !strings.Contains(got, actorengine.ErrActorNotFound.Error()) {
		t.Fatalf("deadletter reason = %q, want to contain %q", got, actorengine.ErrActorNotFound.Error())
	}
	if retried {
		t.Fatal("Retry() was called for unknown actor")
	}
}

func TestRuntime_ActorErrorRequestsRetry(t *testing.T) {
	actor := &testActor{address: actorlayer.WildcardAddress(ActorTypeSession), err: actorlayer.TransientError(fmt.Errorf("temporary"))}
	registry := newTestRegistry(t, actor)
	runtime := newRuntimeForTest(&recordingCommandBus{}, registry)
	var called bool
	err := handleRuntimeDelivery(runtime, context.Background(), testDelivery{
		env: runtimeTestEnvelope("retry", actorlayer.ActorAddress{Target: ActorTypeSession, Key: "s-1"}),
		retry: func(_ context.Context, _ time.Duration, _ string) error {
			called = true
			return nil
		},
	})
	if err != nil {
		t.Fatalf("handleDelivery() error = %v", err)
	}
	if !called {
		t.Fatal("Retry() was not called")
	}
}

func TestRuntime_LongRunningCommandSendsInProgressHeartbeat(t *testing.T) {
	bus := &recordingCommandBus{}
	started := make(chan struct{})
	release := make(chan struct{})
	actor := &testActor{
		address: actorlayer.WildcardAddress(ActorTypeSession),
		run: func(ctx context.Context, _ actorlayer.Envelope) error {
			close(started)
			select {
			case <-release:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		},
	}
	registry := newTestRegistry(t, actor)
	runtime := newRuntimeForTest(bus, registry)
	runtime.heartbeatTick = 2 * time.Millisecond
	var inProgressCalls atomic.Int32
	done := make(chan error, 1)
	go func() {
		done <- handleRuntimeDelivery(runtime, context.Background(), testDelivery{
			env: runtimeTestEnvelope("long-running", actorlayer.ActorAddress{Target: ActorTypeSession, Key: "s-1"}),
			inProgress: func(context.Context) error {
				inProgressCalls.Add(1)
				return nil
			},
		})
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for long-running actor start")
	}
	deadline := time.After(time.Second)
	for inProgressCalls.Load() == 0 || !bus.hasEvent(SubjectEventCommandInProgress) {
		select {
		case <-deadline:
			t.Fatalf("in-progress heartbeat not observed: calls=%d events=%v", inProgressCalls.Load(), bus.eventsSnapshot())
		case <-time.After(5 * time.Millisecond):
		}
	}
	close(release)
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("handleDelivery() error = %v, want nil", err)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for long-running command completion")
	}
}
