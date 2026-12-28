//go:build unit || (!integration && !e2e)

package actors

import (
	"context"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/actorcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/permissioncmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/questioncmd"
	"github.com/baldaworks/go-actorlayer"
)

type testPermissionSink struct {
	reviewID string
	optionID string
	source   string
	canceled bool
}

func (s *testPermissionSink) Resolve(reviewID string, decision permissioncmd.Decision) {
	s.reviewID = reviewID
	s.optionID = decision.OptionID
	s.source = decision.Source
	s.canceled = decision.Canceled
}

func TestPermissionActorResolvesSelectedOption(t *testing.T) {
	payload, err := actorlayer.MarshalPayload(questioncmd.AnsweredContinuation{
		Resume: questioncmd.ResumeTarget{To: "permission:review-1"},
		Answer: questioncmd.Answer{SelectedOption: "allow-once"},
	})
	if err != nil {
		t.Fatalf("MarshalPayload() error = %v", err)
	}
	sink := &testPermissionSink{}
	actor := NewPermissionActor(sink)
	err = actor.Handle(context.Background(), actorlayer.Envelope{
		Namespace: actorcmd.NamespacePermissionCommand,
		Kind:      actorcmd.KindQuestionAnswered,
		To:        actorlayer.ActorAddress{Target: actorcmd.ActorTypePermission, Key: "review-1"},
		Payload:   payload,
	})
	if err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if sink.reviewID != "review-1" || sink.optionID != "allow-once" || sink.source != "user" {
		t.Fatalf("resolution = %q %q", sink.reviewID, sink.optionID)
	}
}

func TestPermissionActorResolvesTimeoutAsCancellation(t *testing.T) {
	payload, err := actorlayer.MarshalPayload(questioncmd.TimedOutContinuation{
		Resume: questioncmd.ResumeTarget{To: "permission:review-1"},
	})
	if err != nil {
		t.Fatalf("MarshalPayload() error = %v", err)
	}
	sink := &testPermissionSink{}
	actor := NewPermissionActor(sink)
	err = actor.Handle(context.Background(), actorlayer.Envelope{
		Namespace: actorcmd.NamespacePermissionCommand,
		Kind:      actorcmd.KindQuestionTimedOut,
		To:        actorlayer.ActorAddress{Target: actorcmd.ActorTypePermission, Key: "review-1"},
		Payload:   payload,
	})
	if err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if sink.reviewID != "review-1" || sink.optionID != "" || sink.source != "timeout" || !sink.canceled {
		t.Fatalf("resolution = %q %q", sink.reviewID, sink.optionID)
	}
}
