package execution

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/baldaworks/go-actorlayer"
	"github.com/baldaworks/go-actorlayer/dispatch"
	actorengine "github.com/baldaworks/go-actorlayer/engine"
)

type testActor struct {
	address string
	err     error
	calls   int
	run     func(context.Context, actorlayer.Envelope) error
}

func (a *testActor) Address() string { return a.address }
func (a *testActor) Handle(ctx context.Context, env actorlayer.Envelope) error {
	a.calls++
	if a.run != nil {
		return a.run(ctx, env)
	}
	return a.err
}

type testDelivery struct {
	env           actorlayer.Envelope
	numDelivered  int
	maxDeliveries int
	inProgress    func(context.Context) error
	ack           func(context.Context) error
	retry         func(context.Context, time.Duration, string) error
	deadletter    func(context.Context, string) error
}

func (m testDelivery) Envelope() actorengine.Envelope { return m.env }
func (m testDelivery) InProgress(ctx context.Context) error {
	if m.inProgress != nil {
		return m.inProgress(ctx)
	}
	return nil
}
func (m testDelivery) Attempt() int {
	if m.numDelivered <= 0 {
		return 1
	}
	return m.numDelivered
}
func (m testDelivery) MaxAttempts() int { return m.maxDeliveries }
func (m testDelivery) Ack(ctx context.Context) error {
	if m.ack != nil {
		return m.ack(ctx)
	}
	return nil
}

func (m testDelivery) Retry(ctx context.Context, delay time.Duration, reason string) error {
	if m.retry != nil {
		return m.retry(ctx, delay, reason)
	}
	return nil
}

func (m testDelivery) DeadLetter(ctx context.Context, reason string) error {
	if m.deadletter != nil {
		return m.deadletter(ctx, reason)
	}
	return nil
}

type recordingCommandBus struct {
	events   []string
	runCalls int
	mu       sync.Mutex
}

func (b *recordingCommandBus) PublishEvent(_ context.Context, subject string, _ actorlayer.Envelope) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.events = append(b.events, subject)
	return nil
}
func (b *recordingCommandBus) Run(ctx context.Context, _ actorengine.Handler) error {
	b.runCalls++
	<-ctx.Done()
	return ctx.Err()
}

func (b *recordingCommandBus) hasEvent(subject string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, event := range b.events {
		if event == subject {
			return true
		}
	}
	return false
}

func (b *recordingCommandBus) eventsSnapshot() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.events...)
}

func newTestRegistry(t *testing.T, actors ...dispatch.Actor) dispatch.Registry {
	t.Helper()
	registry := dispatch.NewMemoryRegistry()
	for _, actor := range actors {
		if err := registry.Register(actor); err != nil {
			t.Fatalf("register actors error = %v", err)
		}
	}
	return registry
}

func newRuntimeForTest(bus *recordingCommandBus, registry dispatch.Registry) *ActorHost {
	rt := &ActorHost{source: bus, events: bus, heartbeatTick: heartbeatInterval}
	engine, err := actorengine.NewDispatchRuntime(actorengine.RuntimeConfig{
		Registry:  registry,
		AddressOf: executionAddressOf,
		LaneKey:   actorLaneKeyFromEnvelope,
		Sink:      rt,
		Retry: actorengine.RetryPolicy{
			IsRetryable:    actorlayer.IsRetryableError,
			Backoff:        actorlayer.RetryDelay,
			RetryExhausted: retryExhaustedDelivery,
		},
	})
	if err != nil {
		panic(err)
	}
	rt.engine = engine
	return rt
}

func handleRuntimeDelivery(runtime *ActorHost, ctx context.Context, delivery actorengine.Delivery) error {
	executionCtx, stop, prepared := runtime.prepareDelivery(ctx, delivery)
	defer stop()
	if runtime.engine == nil {
		return nil
	}
	return runtime.engine.Handle(executionCtx, prepared)
}

func runtimeTestEnvelope(id string, to actorlayer.ActorAddress) actorlayer.Envelope {
	return actorlayer.Envelope{
		ID:        id,
		Namespace: NamespaceHumanInbound,
		Kind:      KindMessage,
		From:      actorlayer.ActorAddress{Target: "test", Key: "source"},
		To:        to,
		Meta:      WithSessionIDMeta(nil, to.Key),
		Payload: actorlayer.Payload{
			Encoding: actorlayer.EncodingJSON,
			Data:     []byte(`{"ok":true}`),
		},
	}
}
