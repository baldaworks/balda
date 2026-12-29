//go:build unit || (!integration && !e2e)

package chatapp

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/actorcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/agentcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/attachment"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliverycmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/questioncmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/runtimecatalogcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/sessioncmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/turncmd"
	"github.com/baldaworks/go-actorlayer"
	actortransport "github.com/baldaworks/go-actorlayer/transport"
	"github.com/rs/zerolog"
)

type stubAuthorizer struct {
	result Authorization
	err    error
	calls  int
}

func (s *stubAuthorizer) Authorize(context.Context, InboundContext) (Authorization, error) {
	s.calls++
	return s.result, s.err
}

type stubSessionPreparer struct {
	result       SessionPreparation
	err          error
	calls        int
	acknowledged []sessioncmd.Activation
}

func (s *stubSessionPreparer) Prepare(context.Context, InboundContext) (SessionPreparation, error) {
	s.calls++
	return s.result, s.err
}

func (s *stubSessionPreparer) AcknowledgeActivation(_ string, activation sessioncmd.Activation) bool {
	s.acknowledged = append(s.acknowledged, activation)
	return true
}

type recordingDispatcher struct {
	mu        sync.Mutex
	receipt   *actortransport.DispatchReceipt
	err       error
	envelopes []actorlayer.Envelope
}

func (d *recordingDispatcher) Dispatch(_ context.Context, envelope actorlayer.Envelope) (*actortransport.DispatchReceipt, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.envelopes = append(d.envelopes, envelope)
	return d.receipt, d.err
}

type stubQuestionResolver struct {
	result QuestionResolution
	err    error
	calls  int
}

type stubSkillPinner struct {
	runtimeSnapshotID string
	text              string
	selection         runtimecatalogcmd.SkillSelection
}

func (p *stubSkillPinner) PinExplicit(_ context.Context, runtimeSnapshotID, text string) (string, *runtimecatalogcmd.SkillSelection, error) {
	p.runtimeSnapshotID = runtimeSnapshotID
	p.text = text
	return "request without selector", &p.selection, nil
}

func (s *stubQuestionResolver) ResolveQuestionReply(context.Context, questioncmd.InboundReply) (QuestionResolution, error) {
	s.calls++
	return s.result, s.err
}

func testRequest(id string, text string) Request {
	return Request{
		ID:   turncmd.InboundID(id),
		Text: text,
		Locator: deliverycmd.Locator{
			ChannelType: "telegram",
			AddressKey:  "9001:0",
			SessionID:   "s-123",
		},
		UserID:     "user-1",
		ReceivedAt: time.Now().UTC(),
		Direct:     true,
		Source:     "telegram",
	}
}

func TestService_HandleChat_NormalFlow(t *testing.T) {
	t.Parallel()

	dispatcher := &recordingDispatcher{
		receipt: &actortransport.DispatchReceipt{MsgID: "msg-1"},
	}
	sessions := &stubSessionPreparer{
		result: SessionPreparation{
			Ready:          true,
			UserID:         "user-1",
			AgentSessionID: "agent-s-1",
		},
	}

	service, err := NewService(ServiceParams{
		Sessions:   sessions,
		Dispatcher: dispatcher,
		Logger:     zerolog.Nop(),
	})
	if err != nil {
		t.Fatalf("NewService error: %v", err)
	}

	req := testRequest("in-1", "hello balda")
	res, err := service.HandleChat(context.Background(), req)
	if err != nil {
		t.Fatalf("HandleChat error: %v", err)
	}
	if !res.Activated {
		t.Fatal("expected Activated = true")
	}
	if res.Settlement.Outcome != turncmd.InboundAccepted {
		t.Fatalf("outcome = %q, want %q", res.Settlement.Outcome, turncmd.InboundAccepted)
	}
	if len(dispatcher.envelopes) != 1 {
		t.Fatalf("dispatched envelopes = %d, want 1", len(dispatcher.envelopes))
	}
}

func TestServiceHandleChatPublishesAndAcknowledgesActivationAfterDurableAdmission(t *testing.T) {
	t.Parallel()

	activation := testActivation("s-123")
	sessions := &stubSessionPreparer{result: SessionPreparation{Ready: true, SessionID: "s-123", Activation: activation}}
	dispatcher := &recordingDispatcher{err: actorlayer.TransientError(errors.New("queue unavailable"))}
	service, err := NewService(ServiceParams{Sessions: sessions, Dispatcher: dispatcher})
	if err != nil {
		t.Fatal(err)
	}

	if result, err := service.HandleChat(t.Context(), testRequest("activation-retry", "hello")); err == nil || result.Settlement.Outcome != turncmd.InboundRetry {
		t.Fatalf("first admission = %+v, %v", result, err)
	}
	if len(sessions.acknowledged) != 0 {
		t.Fatalf("failed dispatch acknowledged activation: %+v", sessions.acknowledged)
	}
	dispatcher.err = nil
	if result, err := service.HandleChat(t.Context(), testRequest("activation-retry", "hello")); err == nil || result.Settlement.Outcome != turncmd.InboundRetry {
		t.Fatalf("missing-receipt admission = %+v, %v", result, err)
	}
	if len(sessions.acknowledged) != 0 {
		t.Fatalf("missing receipt acknowledged activation: %+v", sessions.acknowledged)
	}
	dispatcher.receipt = &actortransport.DispatchReceipt{MsgID: "accepted"}
	if result, err := service.HandleChat(t.Context(), testRequest("activation-retry", "hello")); err != nil || result.Settlement.Outcome != turncmd.InboundAccepted {
		t.Fatalf("retry admission = %+v, %v", result, err)
	}
	if len(sessions.acknowledged) != 1 || sessions.acknowledged[0].SessionID != "s-123" {
		t.Fatalf("acknowledgments = %+v", sessions.acknowledged)
	}
	if len(dispatcher.envelopes) != 3 {
		t.Fatalf("dispatch attempts = %d, want 3", len(dispatcher.envelopes))
	}
	for _, envelope := range dispatcher.envelopes {
		var payload turncmd.SessionTurnPayload
		if err := actorlayer.UnmarshalPayload(envelope.Payload, &payload); err != nil {
			t.Fatal(err)
		}
		if payload.Activation == nil || payload.Activation.SessionID != "s-123" {
			t.Fatalf("durable activation = %+v", payload.Activation)
		}
	}
}

func TestServiceHandleChatRejectsActivationLocatorMismatchBeforeDispatch(t *testing.T) {
	t.Parallel()

	sessions := &stubSessionPreparer{result: SessionPreparation{Ready: true, SessionID: "s-123", Activation: testActivation("other")}}
	dispatcher := &recordingDispatcher{receipt: &actortransport.DispatchReceipt{MsgID: "unexpected"}}
	service, err := NewService(ServiceParams{Sessions: sessions, Dispatcher: dispatcher})
	if err != nil {
		t.Fatal(err)
	}
	result, err := service.HandleChat(t.Context(), testRequest("activation-mismatch", "hello"))
	if err == nil || result.Settlement.Outcome != turncmd.InboundTerminal {
		t.Fatalf("result = %+v, error = %v", result, err)
	}
	if len(dispatcher.envelopes) != 0 || len(sessions.acknowledged) != 0 {
		t.Fatalf("dispatches/acks = %d/%d, want zero", len(dispatcher.envelopes), len(sessions.acknowledged))
	}
}

func testActivation(sessionID string) *sessioncmd.Activation {
	return &sessioncmd.Activation{
		Kind: sessioncmd.ActivationCreated, SessionID: sessionID,
		Runtime: sessioncmd.RuntimeSummary{PublicRuntimeMetadata: sessioncmd.PublicRuntimeMetadata{MCPServers: []string{"balda"}}},
	}
}

func TestServiceHandleChatPinsExplicitSkillBeforeDurablePublication(t *testing.T) {
	t.Parallel()

	dispatcher := &recordingDispatcher{receipt: &actortransport.DispatchReceipt{MsgID: "msg-1"}}
	selection := runtimecatalogcmd.SkillSelection{
		Snapshot: "snapshot-1",
		Ref: runtimecatalogcmd.SkillRef{
			Source:   runtimecatalogcmd.SourceID{Kind: runtimecatalogcmd.SourceKindPlugin, Name: "demo"},
			Revision: "revision-1",
			Name:     "review",
		},
	}
	pinner := &stubSkillPinner{selection: selection}
	service, err := NewService(ServiceParams{
		Sessions: &stubSessionPreparer{result: SessionPreparation{
			Ready: true, UserID: "user-1", RuntimeSnapshotID: "snapshot-1",
		}},
		Dispatcher: dispatcher,
		Skills:     pinner,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.HandleChat(context.Background(), testRequest("in-skill", "$skill:plugin/demo/review inspect")); err != nil {
		t.Fatalf("HandleChat() error = %v", err)
	}
	if pinner.runtimeSnapshotID != "snapshot-1" || pinner.text != "$skill:plugin/demo/review inspect" {
		t.Fatalf("pinner snapshot/text = %q/%q, want prepared snapshot and inbound text", pinner.runtimeSnapshotID, pinner.text)
	}
	if len(dispatcher.envelopes) != 1 {
		t.Fatalf("envelopes = %d, want 1", len(dispatcher.envelopes))
	}
	var payload turncmd.SessionTurnPayload
	if err := actorlayer.UnmarshalPayload(dispatcher.envelopes[0].Payload, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Text != "request without selector" || payload.Skill == nil || *payload.Skill != selection {
		t.Fatalf("durable payload = %+v, want pinned selection and stripped text", payload)
	}
}

func TestService_HandleChat_EmptyInboundTerminates(t *testing.T) {
	t.Parallel()

	dispatcher := &recordingDispatcher{}
	sessions := &stubSessionPreparer{}
	service, err := NewService(ServiceParams{
		Sessions:   sessions,
		Dispatcher: dispatcher,
	})
	if err != nil {
		t.Fatalf("NewService error: %v", err)
	}

	req := testRequest("in-empty", "   ")
	res, err := service.HandleChat(context.Background(), req)
	if err != nil {
		t.Fatalf("HandleChat error: %v", err)
	}
	if res.Activated {
		t.Fatal("expected Activated = false for empty inbound")
	}
	if res.Settlement.Outcome != turncmd.InboundTerminal {
		t.Fatalf("outcome = %q, want %q", res.Settlement.Outcome, turncmd.InboundTerminal)
	}
	if res.Settlement.Reason != ReasonEmptyInbound {
		t.Fatalf("reason = %q, want %q", res.Settlement.Reason, ReasonEmptyInbound)
	}
	if sessions.calls != 0 {
		t.Fatalf("sessions called = %d, want 0", sessions.calls)
	}
}

func TestService_HandleChat_AuthorizationRejectionTerminates(t *testing.T) {
	t.Parallel()

	authorizer := &stubAuthorizer{
		result: Authorization{Allowed: false, Reason: ReasonUnauthorized},
	}
	sessions := &stubSessionPreparer{}
	dispatcher := &recordingDispatcher{}

	service, err := NewService(ServiceParams{
		Sessions:   sessions,
		Dispatcher: dispatcher,
		Authorizer: authorizer,
	})
	if err != nil {
		t.Fatalf("NewService error: %v", err)
	}

	res, err := service.HandleChat(context.Background(), testRequest("in-denied", "denied message"))
	if err != nil {
		t.Fatalf("HandleChat error: %v", err)
	}
	if res.Activated {
		t.Fatal("expected Activated = false")
	}
	if res.Settlement.Outcome != turncmd.InboundTerminal {
		t.Fatalf("outcome = %q, want %q", res.Settlement.Outcome, turncmd.InboundTerminal)
	}
	if sessions.calls != 0 {
		t.Fatalf("sessions called = %d, want 0", sessions.calls)
	}
}

func TestService_HandleChat_SessionPreparationFailure(t *testing.T) {
	t.Parallel()

	transientErr := actorlayer.TransientError(errors.New("db timeout"))
	sessions := &stubSessionPreparer{
		err: transientErr,
	}
	dispatcher := &recordingDispatcher{}

	service, err := NewService(ServiceParams{
		Sessions:   sessions,
		Dispatcher: dispatcher,
	})
	if err != nil {
		t.Fatalf("NewService error: %v", err)
	}

	res, err := service.HandleChat(context.Background(), testRequest("in-sess-fail", "message"))
	if err == nil {
		t.Fatal("expected error from failed session preparation")
	}
	if res.Settlement.Outcome != turncmd.InboundRetry {
		t.Fatalf("outcome = %q, want %q", res.Settlement.Outcome, turncmd.InboundRetry)
	}
	if res.Activated {
		t.Fatal("expected Activated = false")
	}
}

func TestServiceProviderUnavailableSettlesWithBoundedPlainDelivery(t *testing.T) {
	t.Parallel()

	dispatcher := &recordingDispatcher{receipt: &actortransport.DispatchReceipt{MsgID: "notice-1"}}
	archive := &archiveRecorder{}
	sessions := &stubSessionPreparer{err: errors.Join(agentcmd.ErrProviderUnavailable, errors.New("secret managed provider failure"))}
	service, err := NewService(ServiceParams{Archive: archive, Sessions: sessions, Dispatcher: dispatcher, Logger: zerolog.Nop()})
	if err != nil {
		t.Fatal(err)
	}

	result, err := service.HandleChat(t.Context(), testRequest("in-providerless", "hello"))
	if err != nil {
		t.Fatalf("HandleChat() error = %v", err)
	}
	if result.Activated || result.Settlement.Outcome != turncmd.InboundTerminal || result.Settlement.Reason != ReasonProviderUnavailable {
		t.Fatalf("result = %+v, want terminal provider unavailable", result)
	}
	if archive.id != "" {
		t.Fatalf("archive recorded session %q before provider rejection", archive.id)
	}
	if len(dispatcher.envelopes) != 1 {
		t.Fatalf("envelopes = %d, want one delivery", len(dispatcher.envelopes))
	}
	var delivery deliverycmd.Payload
	if err := actorlayer.UnmarshalPayload(dispatcher.envelopes[0].Payload, &delivery); err != nil {
		t.Fatal(err)
	}
	if delivery.Mode != deliverycmd.ModePlain || delivery.Text != agentcmd.ProviderUnavailableMessage || strings.Contains(delivery.Text, "secret") {
		t.Fatalf("delivery = %+v, want bounded plain unavailable response", delivery)
	}
	if dispatcher.envelopes[0].DedupeKey != "in-providerless:provider-unavailable" {
		t.Fatalf("dedupe key = %q", dispatcher.envelopes[0].DedupeKey)
	}
}

func TestService_HandleChat_DispatchError(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		dispatchErr error
		wantOutcome turncmd.InboundOutcome
	}{
		{
			name:        "transient error retries",
			dispatchErr: actorlayer.TransientError(errors.New("network")),
			wantOutcome: turncmd.InboundRetry,
		},
		{
			name:        "policy error terminates",
			dispatchErr: actorlayer.PolicyError(errors.New("forbidden")),
			wantOutcome: turncmd.InboundTerminal,
		},
		{
			name:        "command queue full retries",
			dispatchErr: actorcmd.ErrCommandQueueFull,
			wantOutcome: turncmd.InboundRetry,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			sessions := &stubSessionPreparer{
				result: SessionPreparation{Ready: true, UserID: "user-1"},
			}
			dispatcher := &recordingDispatcher{err: tc.dispatchErr}

			service, err := NewService(ServiceParams{
				Sessions:   sessions,
				Dispatcher: dispatcher,
			})
			if err != nil {
				t.Fatalf("NewService error: %v", err)
			}

			res, err := service.HandleChat(context.Background(), testRequest("in-disp", "test"))
			if err == nil {
				t.Fatal("expected error from dispatch failure")
			}
			if res.Settlement.Outcome != tc.wantOutcome {
				t.Fatalf("outcome = %q, want %q", res.Settlement.Outcome, tc.wantOutcome)
			}
			if res.Activated {
				t.Fatal("expected Activated = false")
			}
		})
	}
}

func TestService_HandleChat_QuestionReply_SettledActivates(t *testing.T) {
	t.Parallel()

	continuationEnv := actorlayer.Envelope{
		ID:        "env-cont-1",
		DedupeKey: "question:question-1:answered",
		Namespace: "session",
		Kind:      "continuation",
	}
	questionResolver := &stubQuestionResolver{
		result: QuestionResolution{
			Matched:      true,
			Settled:      true,
			Continuation: continuationEnv,
		},
	}
	dispatcher := &recordingDispatcher{
		receipt: &actortransport.DispatchReceipt{MsgID: "msg-q"},
	}
	sessions := &stubSessionPreparer{}

	service, err := NewService(ServiceParams{
		Sessions:   sessions,
		Dispatcher: dispatcher,
		Questions:  questionResolver,
	})
	if err != nil {
		t.Fatalf("NewService error: %v", err)
	}

	req := testRequest("in-q1", "1")
	req.QuestionReply = &questioncmd.InboundReply{
		ReplyToMessageID: "1001",
		Text:             "1",
	}

	res, err := service.HandleChat(context.Background(), req)
	if err != nil {
		t.Fatalf("HandleChat error: %v", err)
	}
	if !res.Activated {
		t.Fatal("expected Activated = true for settled question reply")
	}
	if res.Settlement.Outcome != turncmd.InboundTerminal {
		t.Fatalf("outcome = %q, want %q", res.Settlement.Outcome, turncmd.InboundTerminal)
	}
	if len(dispatcher.envelopes) != 1 {
		t.Fatalf("dispatched = %d, want 1", len(dispatcher.envelopes))
	}
	if dispatcher.envelopes[0].DedupeKey != continuationEnv.DedupeKey {
		t.Fatalf("dedupeKey = %q, want %q", dispatcher.envelopes[0].DedupeKey, continuationEnv.DedupeKey)
	}
	// Session preparer must not be called when handled via question
	if sessions.calls != 0 {
		t.Fatalf("sessions called = %d, want 0", sessions.calls)
	}
}

func TestServiceDurableQuestionHandoffStaysAcceptedWhenAdmissionFails(t *testing.T) {
	for _, dispatchErr := range []error{nil, errors.New("queue unavailable")} {
		service, err := NewService(ServiceParams{Sessions: &stubSessionPreparer{}, Dispatcher: &recordingDispatcher{err: dispatchErr}, Questions: &stubQuestionResolver{result: QuestionResolution{Matched: true, Settled: true, RecoveryPending: true, Continuation: actorlayer.Envelope{ID: "answer"}}}})
		if err != nil {
			t.Fatal(err)
		}
		req := testRequest("saved-answer", "yes")
		req.QuestionReply = &questioncmd.InboundReply{MessageID: "answer"}
		result, err := service.HandleChat(t.Context(), req)
		if err != nil || !result.Activated || result.Settlement.Reason != ReasonAccepted {
			t.Fatalf("persisted question rejected: %+v %v", result, err)
		}
	}
}

func TestService_HandleChat_QuestionReply_UnsettledTerminatesWithoutActivation(t *testing.T) {
	t.Parallel()

	questionResolver := &stubQuestionResolver{
		result: QuestionResolution{
			Matched: true,
			Settled: false, // e.g. already answered or expired
		},
	}
	dispatcher := &recordingDispatcher{}
	sessions := &stubSessionPreparer{}

	service, err := NewService(ServiceParams{
		Sessions:   sessions,
		Dispatcher: dispatcher,
		Questions:  questionResolver,
	})
	if err != nil {
		t.Fatalf("NewService error: %v", err)
	}

	req := testRequest("in-q2", "1")
	req.QuestionReply = &questioncmd.InboundReply{ReplyToMessageID: "1002"}

	res, err := service.HandleChat(context.Background(), req)
	if err != nil {
		t.Fatalf("HandleChat error: %v", err)
	}
	if res.Activated {
		t.Fatal("expected Activated = false for unsettled question reply")
	}
	if res.Settlement.Outcome != turncmd.InboundTerminal {
		t.Fatalf("outcome = %q, want %q", res.Settlement.Outcome, turncmd.InboundTerminal)
	}
	if len(dispatcher.envelopes) != 0 {
		t.Fatalf("dispatched = %d, want 0", len(dispatcher.envelopes))
	}
}

func TestService_HandleChat_QuestionReply_UnmatchedFallsThrough(t *testing.T) {
	t.Parallel()

	questionResolver := &stubQuestionResolver{
		result: QuestionResolution{
			Matched: false,
		},
	}
	dispatcher := &recordingDispatcher{
		receipt: &actortransport.DispatchReceipt{MsgID: "msg-norm"},
	}
	sessions := &stubSessionPreparer{
		result: SessionPreparation{Ready: true, UserID: "user-1"},
	}

	service, err := NewService(ServiceParams{
		Sessions:   sessions,
		Dispatcher: dispatcher,
		Questions:  questionResolver,
	})
	if err != nil {
		t.Fatalf("NewService error: %v", err)
	}

	req := testRequest("in-q3", "regular text after unrecognised reply")
	req.QuestionReply = &questioncmd.InboundReply{ReplyToMessageID: "non-existent"}

	res, err := service.HandleChat(context.Background(), req)
	if err != nil {
		t.Fatalf("HandleChat error: %v", err)
	}
	if !res.Activated {
		t.Fatal("expected Activated = true via fallback")
	}
	if res.Settlement.Outcome != turncmd.InboundAccepted {
		t.Fatalf("outcome = %q, want %q", res.Settlement.Outcome, turncmd.InboundAccepted)
	}
	if sessions.calls != 1 {
		t.Fatalf("sessions called = %d, want 1", sessions.calls)
	}
	if len(dispatcher.envelopes) != 1 {
		t.Fatalf("dispatched = %d, want 1", len(dispatcher.envelopes))
	}
}

func TestService_HandleChat_AttachmentsOnly(t *testing.T) {
	t.Parallel()

	dispatcher := &recordingDispatcher{
		receipt: &actortransport.DispatchReceipt{MsgID: "msg-att"},
	}
	sessions := &stubSessionPreparer{
		result: SessionPreparation{Ready: true, UserID: "user-1"},
	}

	service, err := NewService(ServiceParams{
		Sessions:   sessions,
		Dispatcher: dispatcher,
	})
	if err != nil {
		t.Fatalf("NewService error: %v", err)
	}

	req := testRequest("in-att", "")
	req.Attachments = []attachment.Descriptor{
		{
			Kind:     attachment.KindDocument,
			FileID:   "file-1",
			FileName: "file.txt",
			MIMEType: "text/plain",
		},
	}

	res, err := service.HandleChat(context.Background(), req)
	if err != nil {
		t.Fatalf("HandleChat error: %v", err)
	}
	if !res.Activated {
		t.Fatal("expected Activated = true for attachment-only message")
	}
	if res.Settlement.Outcome != turncmd.InboundAccepted {
		t.Fatalf("outcome = %q, want %q", res.Settlement.Outcome, turncmd.InboundAccepted)
	}
}

func TestIntegrationInboundScope(t *testing.T) {
	dispatcher := &recordingDispatcher{receipt: &actortransport.DispatchReceipt{MsgID: "accepted"}}
	service, err := NewService(ServiceParams{
		Sessions: SessionPreparerFunc(func(_ context.Context, msg InboundContext) (SessionPreparation, error) {
			return SessionPreparation{Ready: true, SessionID: "saved-" + msg.IntegrationID}, nil
		}),
		Dispatcher: dispatcher,
	})
	if err != nil {
		t.Fatal(err)
	}
	for i, id := range []string{"first", "second", "first"} {
		req := testRequest("message-1", "hello")
		req.Locator.IntegrationID = id
		result, err := service.HandleChat(t.Context(), req)
		if err != nil || !result.Activated {
			t.Fatalf("admit %s: %+v, err=%v", id, result, err)
		}
		env := dispatcher.envelopes[i]
		var payload turncmd.SessionTurnPayload
		if err := actorlayer.UnmarshalPayload(env.Payload, &payload); err != nil {
			t.Fatal(err)
		}
		if env.To.Key != "saved-"+id || payload.Locator.IntegrationID != id || payload.Locator.SessionID != env.To.Key {
			t.Fatalf("wrong destination %v for %s", payload.Locator, id)
		}
	}
	events := dispatcher.envelopes
	if events[0].DedupeKey == events[1].DedupeKey || events[0].DedupeKey != events[2].DedupeKey {
		t.Fatal("identical message IDs must only deduplicate within one connection")
	}
}
