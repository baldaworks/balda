//go:build integration

package execution

import (
	"context"
	"fmt"
	"testing"

	baldastate "github.com/baldaworks/balda/core/internal/apps/balda/state"
	"github.com/baldaworks/balda/core/internal/apps/balda/statetest"
	"github.com/baldaworks/go-actorlayer"
)

type deadLetterRecorderFunc func(context.Context, string, string, string, string) error

func (f deadLetterRecorderFunc) DeadLetter(ctx context.Context, jobID string, actor string, messageID string, reason string) error {
	return f(ctx, jobID, actor, messageID, reason)
}

func TestRuntime_RetryExhaustionMarksTaskDeadlettered(t *testing.T) {
	ctx := context.Background()
	provider, err := baldastate.NewSQLiteProvider(ctx, statetest.TempSQLite(t))
	if err != nil {
		t.Fatalf("NewSQLiteProvider() error = %v", err)
	}
	t.Cleanup(func() { _ = provider.Close() })
	_, err = provider.Jobs().CreateJob(ctx, baldastate.JobRecord{
		ID:        "task-retry",
		SessionID: "s-1",
		Objective: "retry",
		Status:    baldastate.JobStatusRunning,
	})
	if err != nil {
		t.Fatalf("CreateJob() error = %v", err)
	}
	actor := &testActor{address: actorlayer.WildcardAddress(ActorTypeSession), err: actorlayer.TransientError(fmt.Errorf("temporary"))}
	registry := newTestRegistry(t, actor)
	runtime := newRuntimeForTest(&recordingCommandBus{}, registry)
	runtime.jobs = deadLetterRecorderFunc(func(ctx context.Context, jobID string, actor string, messageID string, reason string) error {
		return provider.Jobs().UpdateJobStatus(ctx, jobID, baldastate.JobStatusDeadLettered, reason)
	})
	env := runtimeTestEnvelope("retry-exhausted", actorlayer.ActorAddress{Target: ActorTypeSession, Key: "s-1"})
	env.Meta = WithJobIDMeta(env.Meta, "task-retry")
	var deadletterCalled bool
	err = handleRuntimeDelivery(runtime, ctx, testDelivery{
		env:           env,
		numDelivered:  5,
		maxDeliveries: 5,
		deadletter: func(context.Context, string) error {
			deadletterCalled = true
			return nil
		},
	})
	if err != nil {
		t.Fatalf("handleDelivery() error = %v", err)
	}
	if !deadletterCalled {
		t.Fatal("DeadLetter() was not called")
	}
	task, ok, err := provider.Jobs().GetJob(ctx, "task-retry")
	if err != nil {
		t.Fatalf("Get task: %v", err)
	}
	if !ok || task.Status != baldastate.JobStatusDeadLettered {
		t.Fatalf("task = %+v found=%v, want deadlettered", task, ok)
	}
}
