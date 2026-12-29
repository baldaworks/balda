package actors

import (
	"context"
	"fmt"
	"strings"

	"github.com/baldaworks/go-actorlayer"
	actortransport "github.com/baldaworks/go-actorlayer/transport"
	"github.com/google/uuid"
	baldaexecution "github.com/baldaworks/balda/core/internal/apps/balda/actorcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/memory"
)

// MemoryRememberPayload carries a fact that should be appended to memory.
type MemoryRememberPayload struct {
	Fact            string `json:"fact"`
	SourceSessionID string `json:"source_session_id,omitempty"`
}

type MemoryActorExecutor struct {
	store  *memory.Store
	events actortransport.EventPublisher
}

func NewMemoryActorExecutor(store *memory.Store, events actortransport.EventPublisher) *MemoryActorExecutor {
	return &MemoryActorExecutor{
		store:  store,
		events: events,
	}
}

// MemoryRememberEnvelope builds a command envelope for appending memory.
func MemoryRememberEnvelope(payload MemoryRememberPayload) (actorlayer.Envelope, error) {
	if strings.TrimSpace(payload.Fact) == "" {
		return actorlayer.Envelope{}, fmt.Errorf("fact is required")
	}
	data, err := actorlayer.MarshalPayload(payload)
	if err != nil {
		return actorlayer.Envelope{}, fmt.Errorf("encode memory remember payload: %w", err)
	}
	return actorlayer.Envelope{
		ID:        uuid.NewString(),
		Namespace: baldaexecution.NamespaceMemoryCommand,
		Kind:      baldaexecution.KindMemoryRemember,
		From:      actorlayer.SystemAddress("memory"),
		To:        actorlayer.ActorAddress{Target: baldaexecution.ActorTypeMemory, Key: "global"},
		Meta:      baldaexecution.WithSessionIDMeta(nil, strings.TrimSpace(payload.SourceSessionID)),
		Priority:  70,
		DedupeKey: uuid.NewString(),
		Payload:   data,
	}, nil
}

func (e *MemoryActorExecutor) Address() string {
	return actorlayer.WildcardAddress(baldaexecution.ActorTypeMemory)
}

func (e *MemoryActorExecutor) Handle(ctx context.Context, env actorlayer.Envelope) error {
	if strings.TrimSpace(env.Namespace) != baldaexecution.NamespaceMemoryCommand {
		return actorlayer.PolicyError(fmt.Errorf("unsupported memory namespace %q", env.Namespace))
	}
	switch strings.TrimSpace(env.Kind) {
	case baldaexecution.KindMemoryRemember:
		return e.remember(ctx, env)
	default:
		return actorlayer.PolicyError(fmt.Errorf("unsupported memory kind %q", env.Kind))
	}
}

func (e *MemoryActorExecutor) remember(ctx context.Context, env actorlayer.Envelope) error {
	if e.store == nil {
		return actorlayer.TransientError(fmt.Errorf("memory store is required"))
	}
	var payload MemoryRememberPayload
	if err := actorlayer.UnmarshalPayload(env.Payload, &payload); err != nil {
		return actorlayer.PermanentError(fmt.Errorf("decode memory remember payload: %w", err))
	}
	if strings.TrimSpace(payload.Fact) == "" {
		return actorlayer.PermanentError(fmt.Errorf("fact is required"))
	}
	snapshot, err := e.store.Remember(ctx, payload.Fact)
	if err != nil {
		return actorlayer.TransientError(fmt.Errorf("remember fact: %w", err))
	}
	e.publishUpdated(ctx, env, snapshot)
	return nil
}

func (e *MemoryActorExecutor) publishUpdated(ctx context.Context, env actorlayer.Envelope, snapshot memory.Snapshot) {
	if e == nil || e.events == nil {
		return
	}
	payload := map[string]any{
		"version": snapshot.Version,
		"found":   snapshot.Found,
	}
	data, err := actorlayer.MarshalPayload(payload)
	if err != nil {
		return
	}
	eventEnv := env
	eventEnv.ID = strings.TrimSpace(env.ID) + ":event:memory_updated"
	eventEnv.Namespace = baldaexecution.NamespaceTelemetry
	eventEnv.Kind = "memory_updated"
	eventEnv.DedupeKey = eventEnv.ID
	eventEnv.Payload = data
	if err := e.events.PublishEvent(ctx, baldaexecution.SubjectEventMemoryUpdated, eventEnv); err != nil {
		return
	}
}
