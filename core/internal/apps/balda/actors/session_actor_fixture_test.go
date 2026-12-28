package actors

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	baldaexecution "github.com/baldaworks/balda/core/internal/apps/balda/execution"
	baldasession "github.com/baldaworks/balda/core/internal/apps/balda/session"
	"github.com/baldaworks/go-actorlayer"
)

type actorScheduleModeFixture struct{ oneShot bool }

type immediateTurnQueue struct{}

func (immediateTurnQueue) Enqueue(ctx context.Context, task TurnTask) (<-chan error, int, error) {
	result := make(chan error, 1)
	result <- task.Run(ctx)
	return result, 0, nil
}

func (immediateTurnQueue) CancelSession(baldasession.SessionLocator, bool) (bool, int, error) {
	return false, 0, nil
}

func (f actorScheduleModeFixture) IsOneShot(context.Context, string) (bool, error) {
	return f.oneShot, nil
}

func testSessionTurnEnvelope(t *testing.T, meta map[string]string) actorlayer.Envelope {
	t.Helper()

	locator := baldasession.SessionLocator{
		ChannelType: "telegram",
		AddressKey:  "tg-9001-77",
		AddressJSON: `{"chat_id":9001,"topic_id":77}`,
		SessionID:   "tg-9001-77",
	}
	payload, err := json.Marshal(SessionTurnPayload{
		Text:    "run this",
		Locator: locator,
		Deliver: false,
		Source:  sessionTurnSourceTelegram,
	})
	if err != nil {
		t.Fatalf("Marshal(SessionTurnPayload) error = %v", err)
	}
	return actorlayer.Envelope{
		ID:        "session-command-1",
		Namespace: baldaexecution.NamespaceHumanInbound,
		Kind:      baldaexecution.KindMessage,
		From:      actorlayer.ActorAddress{Target: "telegram", Key: "101"},
		To:        actorlayer.ActorAddress{Target: baldaexecution.ActorTypeSession, Key: locator.SessionID},
		Payload: actorlayer.Payload{
			Encoding: actorlayer.EncodingJSON,
			Data:     payload,
		},
		Meta: baldaexecution.WithSessionIDMeta(meta, locator.SessionID),
	}
}

func testSessionTurnEnvelopeWithJobID(t *testing.T, meta map[string]string, jobID string, source string) actorlayer.Envelope {
	t.Helper()
	env := testSessionTurnEnvelope(t, meta)
	var payload SessionTurnPayload
	if err := actorlayer.UnmarshalPayload(env.Payload, &payload); err != nil {
		t.Fatalf("Unmarshal(SessionTurnPayload) error = %v", err)
	}
	payload.JobID = jobID
	env.Meta = baldaexecution.WithJobIDMeta(env.Meta, jobID)
	if strings.TrimSpace(source) != "" {
		payload.Source = source
	}
	data, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("Marshal(SessionTurnPayload with JobID) error = %v", err)
	}
	env.Payload = actorlayer.Payload{
		Encoding: actorlayer.EncodingJSON,
		Data:     data,
	}
	return env
}

type fakeSessionTurnRunner struct{}

func (fakeSessionTurnRunner) RunSessionTurnPayload(context.Context, SessionTurnPayload) error {
	return nil
}

type fakeScheduledJobRecorder struct {
	successes []string
	failures  []scheduledJobFailure
	keys      []string
}

type scheduledJobFailure struct {
	jobID string
	cause error
}

func (f *fakeScheduledJobRecorder) RecordExecution(_ context.Context, jobID, key string, cause error) error {
	f.keys = append(f.keys, key)
	if cause != nil {
		f.failures = append(f.failures, scheduledJobFailure{jobID: jobID, cause: cause})
		return nil
	}
	f.successes = append(f.successes, jobID)
	return nil
}

type callbackSessionTurnRunner struct {
	runFn func(context.Context, SessionTurnPayload) error
}

func (c callbackSessionTurnRunner) RunSessionTurnPayload(ctx context.Context, payload SessionTurnPayload) error {
	if c.runFn != nil {
		return c.runFn(ctx, payload)
	}
	return nil
}
