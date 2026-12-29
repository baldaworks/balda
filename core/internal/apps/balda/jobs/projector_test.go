//go:build unit || (!integration && !e2e)

package jobs

import (
	"context"
	"strings"
	"testing"

	baldaexecution "github.com/baldaworks/balda/core/internal/apps/balda/execution"
	baldastate "github.com/baldaworks/balda/core/internal/apps/balda/state"
	"github.com/baldaworks/go-actorlayer"
	"github.com/rs/zerolog"
)

type recordingProjectionStore struct {
	events []baldastate.JobEventRecord
}

func (s *recordingProjectionStore) AppendJobEvent(_ context.Context, event baldastate.JobEventRecord) error {
	s.events = append(s.events, event)
	return nil
}

func TestNewEventProjectorRequiresConsumer(t *testing.T) {
	t.Parallel()

	projector, err := NewEventProjector(eventProjectorParams{
		Store:  &recordingProjectionStore{},
		Logger: zerolog.Nop(),
	})
	if err == nil || !strings.Contains(err.Error(), "actor runtime event consumer") {
		t.Fatalf("NewEventProjector() = (%v, %v), want consumer error", projector, err)
	}
}

func TestEventProjectorProjectsCommandEventForTask(t *testing.T) {
	testEventProjectorProjectsCommandEventForTask(
		t,
		baldaexecution.SubjectEventCommandDeadLettered,
		"cmd-1:event:deadlettered",
		`{"reason":"retry exhausted"}`,
		"command.deadlettered",
	)
}

func TestEventProjectorProjectsCommandDecodeFailedEventForTask(t *testing.T) {
	testEventProjectorProjectsCommandEventForTask(
		t,
		baldaexecution.SubjectEventCommandDecodeFailed,
		"cmd-1:event:decode_failed",
		`{"reason":"decode failed: invalid json"}`,
		"command.decode_failed",
	)
}

func testEventProjectorProjectsCommandEventForTask(t *testing.T, subject string, envelopeID string, payloadJSON string, eventType string) {
	t.Helper()

	env := actorlayer.Envelope{
		ID:          envelopeID,
		CausationID: "cmd-1",
		Namespace:   baldaexecution.NamespaceTelemetry,
		Kind:        "command_event",
		From:        actorlayer.SystemAddress("transport"),
		To:          actorlayer.ActorAddress{Target: baldaexecution.ActorTypeJob, Key: "task-1"},
		Payload: actorlayer.Payload{
			Encoding: actorlayer.EncodingJSON,
			Data:     []byte(payloadJSON),
		},
		Meta: map[string]string{baldaexecution.JobIDMetaKey: "task-1"},
	}
	checkEventProjection(t, subject, env, eventType)
}

func TestEventProjectorProjectsDeliveryFailedEventForTask(t *testing.T) {
	env := actorlayer.Envelope{
		ID:          "delivery-1:event:failed",
		CausationID: "delivery-1",
		Namespace:   baldaexecution.NamespaceTelemetry,
		Kind:        "job_event",
		From:        actorlayer.SystemAddress("job-events"),
		To:          actorlayer.ActorAddress{Target: baldaexecution.ActorTypeJob, Key: "task-1"},
		Payload: actorlayer.Payload{
			Encoding: actorlayer.EncodingJSON,
			Data:     []byte(`{"reason":"telegram send failed"}`),
		},
		Meta: map[string]string{baldaexecution.JobIDMetaKey: "task-1"},
	}
	checkEventProjection(t, baldaexecution.SubjectEventDeliveryFailed, env, JobEventDeliveryFailed)
}

func checkEventProjection(t *testing.T, subject string, env actorlayer.Envelope, eventType string) {
	t.Helper()

	actor, err := env.From.String()
	if err != nil {
		t.Fatal(err)
	}
	want := baldastate.JobEventRecord{
		ID:        env.ID,
		JobID:     "task-1",
		EventType: eventType,
		Actor:     actor,
		MessageID: env.CausationID,
		Payload:   string(env.Payload.Data),
	}
	store := &recordingProjectionStore{}
	projector := &EventProjector{store: store, logger: zerolog.Nop()}
	if err := projector.Project(t.Context(), subject, env); err != nil {
		t.Fatalf("Project() error = %v", err)
	}
	if len(store.events) != 1 || store.events[0] != want {
		t.Fatalf("AppendJobEvent() received %+v, want one event %+v", store.events, want)
	}
}
