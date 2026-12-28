//go:build unit || (!integration && !e2e)

package actors

import (
	"encoding/json"
	"strings"
	"testing"

	baldaexecution "github.com/baldaworks/balda/core/internal/apps/balda/execution"
	"github.com/baldaworks/balda/core/internal/apps/balda/jobexec"
	"github.com/baldaworks/balda/core/internal/apps/balda/session"
	"github.com/baldaworks/go-actorlayer"
)

func TestTaskActorRejectsWebhookSessionTurnWithoutEnvelopeJobID(t *testing.T) {
	t.Parallel()

	exec := NewJobActorExecutor(jobexec.New(nil, nil))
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

	err = exec.Handle(t.Context(), env)
	if err == nil {
		t.Fatal("Handle() error = nil, want policy error")
	}
	if got, want := actorlayer.ClassifyError(err), actorlayer.ErrorKindPolicy; got != want {
		t.Fatalf("Handle() error kind = %q, want %q (err=%v)", got, want, err)
	}
	if !strings.Contains(err.Error(), "job id is required") {
		t.Fatalf("Handle() error = %v, want missing job ID", err)
	}
}

func TestTaskActorRejectsNonWebhookSessionTurnTask(t *testing.T) {
	t.Parallel()

	exec := NewJobActorExecutor(nil)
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

	err = exec.Handle(t.Context(), actorlayer.Envelope{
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
