//go:build unit || (!integration && !e2e)

package ingressapp

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/agentcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/attachment"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliverycmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliveryfmt"
	baldasession "github.com/baldaworks/balda/core/internal/apps/balda/session"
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
	receipt   *actortransport.DispatchReceipt
	err       error
	envelopes []actorlayer.Envelope
}

func (d *recordingDispatcher) Dispatch(_ context.Context, envelope actorlayer.Envelope) (*actortransport.DispatchReceipt, error) {
	d.envelopes = append(d.envelopes, envelope)
	return d.receipt, d.err
}

func TestProcessSettlementBeforeDurableAcceptance(t *testing.T) {
	t.Parallel()

	transientErr := actorlayer.TransientError(errors.New("temporarily unavailable"))
	permanentErr := actorlayer.PolicyError(errors.New("policy denied"))
	tests := []struct {
		name               string
		inbound            turncmd.NormalizedInbound
		authorization      Authorization
		authorizationErr   error
		preparation        SessionPreparation
		preparationErr     error
		dispatchErr        error
		receipt            *actortransport.DispatchReceipt
		wantOutcome        turncmd.InboundOutcome
		wantAuthorizeCalls int
		wantPrepareCalls   int
		wantDispatchCalls  int
	}{
		{
			name:        "invalid inbound terminates",
			inbound:     turncmd.NormalizedInbound{},
			wantOutcome: turncmd.InboundTerminal,
		},
		{
			name:               "empty inbound terminates",
			inbound:            emptyInbound("empty"),
			wantOutcome:        turncmd.InboundTerminal,
			wantAuthorizeCalls: 0,
		},
		{
			name:               "authorization rejection terminates",
			inbound:            validInbound("denied"),
			authorization:      Authorization{Allowed: false},
			wantOutcome:        turncmd.InboundTerminal,
			wantAuthorizeCalls: 1,
		},
		{
			name:               "authorization infrastructure failure retries",
			inbound:            validInbound("auth-retry"),
			authorizationErr:   transientErr,
			wantOutcome:        turncmd.InboundRetry,
			wantAuthorizeCalls: 1,
		},
		{
			name:               "authorization policy error terminates",
			inbound:            validInbound("auth-terminal"),
			authorizationErr:   permanentErr,
			wantOutcome:        turncmd.InboundTerminal,
			wantAuthorizeCalls: 1,
		},
		{
			name:               "session rejection terminates",
			inbound:            validInbound("session-terminal"),
			authorization:      Authorization{Allowed: true},
			preparation:        SessionPreparation{Ready: false},
			wantOutcome:        turncmd.InboundTerminal,
			wantAuthorizeCalls: 1,
			wantPrepareCalls:   1,
		},
		{
			name:               "session infrastructure failure retries",
			inbound:            validInbound("session-retry"),
			authorization:      Authorization{Allowed: true},
			preparationErr:     transientErr,
			wantOutcome:        turncmd.InboundRetry,
			wantAuthorizeCalls: 1,
			wantPrepareCalls:   1,
		},
		{
			name:               "dispatch failure retries",
			inbound:            validInbound("dispatch-retry"),
			authorization:      Authorization{Allowed: true},
			preparation:        SessionPreparation{Ready: true},
			dispatchErr:        transientErr,
			wantOutcome:        turncmd.InboundRetry,
			wantAuthorizeCalls: 1,
			wantPrepareCalls:   1,
			wantDispatchCalls:  1,
		},
		{
			name:               "dispatch policy failure terminates",
			inbound:            validInbound("dispatch-terminal"),
			authorization:      Authorization{Allowed: true},
			preparation:        SessionPreparation{Ready: true},
			dispatchErr:        permanentErr,
			wantOutcome:        turncmd.InboundTerminal,
			wantAuthorizeCalls: 1,
			wantPrepareCalls:   1,
			wantDispatchCalls:  1,
		},
		{
			name:               "missing receipt retries",
			inbound:            validInbound("missing-receipt"),
			authorization:      Authorization{Allowed: true},
			preparation:        SessionPreparation{Ready: true},
			wantOutcome:        turncmd.InboundRetry,
			wantAuthorizeCalls: 1,
			wantPrepareCalls:   1,
			wantDispatchCalls:  1,
		},
		{
			name:               "receipt accepts inbound",
			inbound:            validInbound("accepted"),
			authorization:      Authorization{Allowed: true},
			preparation:        SessionPreparation{Ready: true},
			receipt:            &actortransport.DispatchReceipt{MsgID: "accepted"},
			wantOutcome:        turncmd.InboundAccepted,
			wantAuthorizeCalls: 1,
			wantPrepareCalls:   1,
			wantDispatchCalls:  1,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			authorizer := &stubAuthorizer{result: test.authorization, err: test.authorizationErr}
			sessions := &stubSessionPreparer{result: test.preparation, err: test.preparationErr}
			dispatcher := &recordingDispatcher{receipt: test.receipt, err: test.dispatchErr}
			service, err := New(authorizer, sessions, dispatcher)
			if err != nil {
				t.Fatalf("New() error = %v", err)
			}
			result, _ := service.Process(context.Background(), test.inbound)
			if result.Settlement.Outcome != test.wantOutcome {
				t.Fatalf("settlement outcome = %q, want %q", result.Settlement.Outcome, test.wantOutcome)
			}
			if authorizer.calls != test.wantAuthorizeCalls {
				t.Errorf("authorize calls = %d, want %d", authorizer.calls, test.wantAuthorizeCalls)
			}
			if sessions.calls != test.wantPrepareCalls {
				t.Errorf("prepare calls = %d, want %d", sessions.calls, test.wantPrepareCalls)
			}
			if len(dispatcher.envelopes) != test.wantDispatchCalls {
				t.Errorf("dispatch calls = %d, want %d", len(dispatcher.envelopes), test.wantDispatchCalls)
			}
		})
	}
}

func TestProcessPublishesOneSessionActorEnvelopeWithStableIdentity(t *testing.T) {
	t.Parallel()

	const stableID = "provider:group-17"
	authorizer := &stubAuthorizer{result: Authorization{Allowed: true}}
	sessions := &stubSessionPreparer{result: SessionPreparation{
		Ready:           true,
		UserID:          "runtime-user",
		RequesterUserID: "transport-user",
		AgentSessionID:  "agent-session",
		TopicID:         77,
	}}
	dispatcher := &recordingDispatcher{receipt: &actortransport.DispatchReceipt{MsgID: stableID}}
	service, err := New(authorizer, sessions, dispatcher)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	inbound := validInbound(" " + stableID + " ")
	inbound.Attachments = []attachment.Descriptor{
		{Kind: attachment.KindDocument, FileID: "first"},
		{Kind: attachment.KindDocument, FileID: "second"},
	}

	result, err := service.Process(context.Background(), inbound)
	if err != nil {
		t.Fatalf("Process() error = %v", err)
	}
	if result.Settlement.Outcome != turncmd.InboundAccepted || result.InboundID != turncmd.InboundID(stableID) || result.DedupeKey != stableID {
		t.Fatalf("result = %+v, want accepted stable identity", result)
	}
	if len(dispatcher.envelopes) != 1 {
		t.Fatalf("dispatch calls = %d, want 1", len(dispatcher.envelopes))
	}
	envelope := dispatcher.envelopes[0]
	if envelope.To.Target != "session" || envelope.To.Key != inbound.Locator.SessionID {
		t.Fatalf("destination = %+v, want SessionActor %q", envelope.To, inbound.Locator.SessionID)
	}
	if envelope.DedupeKey != stableID {
		t.Fatalf("envelope dedupe key = %q, want stable inbound identity", envelope.DedupeKey)
	}
	var payload turncmd.SessionTurnPayload
	if err := actorlayer.UnmarshalPayload(envelope.Payload, &payload); err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	if payload.UserID != "runtime-user" || payload.RequesterUserID != "transport-user" || payload.AgentSessionID != "agent-session" {
		t.Fatalf("prepared identity = %+v", payload)
	}
	if payload.DeliveryFormat != deliveryfmt.DeliveryFormatRichMarkdown {
		t.Fatalf("delivery format = %q, want %q", payload.DeliveryFormat, deliveryfmt.DeliveryFormatRichMarkdown)
	}
	if len(payload.Attachments) != 2 || payload.Attachments[0].FileID != "first" || payload.Attachments[1].FileID != "second" {
		t.Fatalf("attachments = %+v, want stable order", payload.Attachments)
	}
}

func TestProcessCarriesStableActivationUntilDurableAdmission(t *testing.T) {
	t.Parallel()

	activation := testActivation("tg-9001-77")
	sessions := &stubSessionPreparer{result: SessionPreparation{Ready: true, SessionID: "tg-9001-77", Activation: activation}}
	dispatcher := &recordingDispatcher{err: actorlayer.TransientError(errors.New("queue unavailable"))}
	service, err := New(&stubAuthorizer{result: Authorization{Allowed: true}}, sessions, dispatcher)
	if err != nil {
		t.Fatal(err)
	}
	if result, err := service.Process(t.Context(), validInbound("activation-retry")); err == nil || result.Settlement.Outcome != turncmd.InboundRetry {
		t.Fatalf("first admission = %+v, %v", result, err)
	}
	if len(sessions.acknowledged) != 0 {
		t.Fatalf("failed dispatch acknowledged activation: %+v", sessions.acknowledged)
	}
	dispatcher.err = nil
	if result, err := service.Process(t.Context(), validInbound("activation-retry")); err == nil || result.Settlement.Outcome != turncmd.InboundRetry {
		t.Fatalf("missing-receipt admission = %+v, %v", result, err)
	}
	if len(sessions.acknowledged) != 0 {
		t.Fatalf("missing receipt acknowledged activation: %+v", sessions.acknowledged)
	}
	dispatcher.receipt = &actortransport.DispatchReceipt{MsgID: "accepted"}
	if result, err := service.Process(t.Context(), validInbound("activation-retry")); err != nil || result.Settlement.Outcome != turncmd.InboundAccepted {
		t.Fatalf("retry admission = %+v, %v", result, err)
	}
	if len(sessions.acknowledged) != 1 || sessions.acknowledged[0].SessionID != "tg-9001-77" {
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
		if payload.Activation == nil || payload.Activation.SessionID != "tg-9001-77" {
			t.Fatalf("durable activation = %+v", payload.Activation)
		}
	}
}

func TestProcessRejectsActivationLocatorMismatchBeforeDispatch(t *testing.T) {
	t.Parallel()

	sessions := &stubSessionPreparer{result: SessionPreparation{Ready: true, SessionID: "tg-9001-77", Activation: testActivation("other")}}
	dispatcher := &recordingDispatcher{receipt: &actortransport.DispatchReceipt{MsgID: "unexpected"}}
	service, err := New(&stubAuthorizer{result: Authorization{Allowed: true}}, sessions, dispatcher)
	if err != nil {
		t.Fatal(err)
	}
	result, err := service.Process(t.Context(), validInbound("activation-mismatch"))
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

func TestProcessProviderUnavailableSettlesWithBoundedPlainDelivery(t *testing.T) {
	t.Parallel()

	dispatcher := &recordingDispatcher{receipt: &actortransport.DispatchReceipt{MsgID: "notice-1"}}
	service, err := New(
		&stubAuthorizer{result: Authorization{Allowed: true}},
		&stubSessionPreparer{err: errors.Join(agentcmd.ErrProviderUnavailable, errors.New("secret provider detail"))},
		dispatcher,
	)
	if err != nil {
		t.Fatal(err)
	}
	result, err := service.Process(t.Context(), validInbound("providerless"))
	if err != nil {
		t.Fatalf("Process() error = %v", err)
	}
	if result.Settlement.Outcome != turncmd.InboundTerminal || result.Settlement.Reason != ReasonProviderUnavailable {
		t.Fatalf("result = %+v, want terminal provider unavailable", result)
	}
	if len(dispatcher.envelopes) != 1 {
		t.Fatalf("envelopes = %d, want one bounded delivery", len(dispatcher.envelopes))
	}
	var delivery deliverycmd.Payload
	if err := actorlayer.UnmarshalPayload(dispatcher.envelopes[0].Payload, &delivery); err != nil {
		t.Fatal(err)
	}
	if delivery.Mode != deliverycmd.ModePlain || delivery.Text != agentcmd.ProviderUnavailableMessage || strings.Contains(delivery.Text, "secret") {
		t.Fatalf("delivery = %+v, want bounded plain unavailable response", delivery)
	}
	if dispatcher.envelopes[0].DedupeKey != "providerless:provider-unavailable" {
		t.Fatalf("dedupe key = %q", dispatcher.envelopes[0].DedupeKey)
	}
}

func TestProcessDuplicateReceiptStillAcceptsStableIdentity(t *testing.T) {
	t.Parallel()

	dispatcher := &recordingDispatcher{receipt: &actortransport.DispatchReceipt{MsgID: "duplicate", Duplicate: true}}
	service, err := New(
		&stubAuthorizer{result: Authorization{Allowed: true}},
		&stubSessionPreparer{result: SessionPreparation{Ready: true}},
		dispatcher,
	)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	result, err := service.Process(context.Background(), validInbound("provider:duplicate"))
	if err != nil {
		t.Fatalf("Process() error = %v", err)
	}
	if result.Settlement.Outcome != turncmd.InboundAccepted || result.Receipt == nil || !result.Receipt.Duplicate {
		t.Fatalf("result = %+v, want accepted duplicate receipt", result)
	}
	if len(dispatcher.envelopes) != 1 || dispatcher.envelopes[0].DedupeKey != "provider:duplicate" {
		t.Fatalf("dispatched envelopes = %+v, want one stable identity", dispatcher.envelopes)
	}
}

func TestProcessLogsSafeSettlementDiagnostics(t *testing.T) {
	t.Parallel()

	const (
		bodySecret       = "BODY-SENTINEL-93f5"
		credentialSecret = "https://hooks.example.invalid/CREDENTIAL-SENTINEL"
		providerSecret   = "PROVIDER-ERROR-SENTINEL"
	)
	tests := []struct {
		name          string
		authorization Authorization
		authorizeErr  error
		preparation   SessionPreparation
		receipt       *actortransport.DispatchReceipt
		wantOutcome   turncmd.InboundOutcome
		wantStage     string
		wantClass     string
	}{
		{
			name:          "accepted",
			authorization: Authorization{Allowed: true},
			preparation:   SessionPreparation{Ready: true},
			receipt:       &actortransport.DispatchReceipt{MsgID: "accepted"},
			wantOutcome:   turncmd.InboundAccepted,
			wantStage:     ReasonAccepted,
			wantClass:     "none",
		},
		{
			name:         "pre-acceptance retry",
			authorizeErr: actorlayer.TransientError(errors.New(providerSecret)),
			wantOutcome:  turncmd.InboundRetry,
			wantStage:    ReasonUnauthorized,
			wantClass:    string(actorlayer.ErrorKindTransient),
		},
		{
			name:          "terminal rejection",
			authorization: Authorization{Allowed: false, Reason: providerSecret},
			wantOutcome:   turncmd.InboundTerminal,
			wantStage:     ReasonUnauthorized,
			wantClass:     "none",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			var logs bytes.Buffer
			service, err := NewWithLogger(
				&stubAuthorizer{result: test.authorization, err: test.authorizeErr},
				&stubSessionPreparer{result: test.preparation},
				&recordingDispatcher{receipt: test.receipt},
				zerolog.New(&logs),
			)
			if err != nil {
				t.Fatalf("NewWithLogger() error = %v", err)
			}
			inbound := validInbound("provider:safe-diagnostics")
			inbound.Text = bodySecret
			inbound.Locator.AddressJSON = credentialSecret
			inbound.Attachments = []attachment.Descriptor{{
				Kind: attachment.KindDocument,
				Blob: &attachment.BlobRef{URL: credentialSecret},
			}}

			result, _ := service.Process(context.Background(), inbound)
			if result.Settlement.Outcome != test.wantOutcome {
				t.Fatalf("settlement outcome = %q, want %q", result.Settlement.Outcome, test.wantOutcome)
			}
			got := logs.String()
			for _, secret := range []string{bodySecret, credentialSecret, providerSecret} {
				if strings.Contains(got, secret) {
					t.Fatalf("settlement diagnostics contain sentinel %q: %s", secret, got)
				}
			}
			for _, field := range []string{
				`"transport":"telegram"`,
				`"settlement_outcome":"` + string(test.wantOutcome) + `"`,
				`"settlement_stage":"` + test.wantStage + `"`,
				`"error_class":"` + test.wantClass + `"`,
			} {
				if !strings.Contains(got, field) {
					t.Fatalf("settlement diagnostics missing %s: %s", field, got)
				}
			}
		})
	}
}

func validInbound(id string) turncmd.NormalizedInbound {
	return turncmd.NormalizedInbound{
		ID:             turncmd.InboundID(id),
		Text:           "hello",
		Locator:        baldasession.SessionLocator{SessionID: "tg-9001-77", ChannelType: deliveryfmt.TransportTelegram, AddressKey: "9001:77"},
		UserID:         "transport-user",
		DeliveryFormat: deliveryfmt.DeliveryFormatRichMarkdown,
		Source:         turncmd.SourceTelegram,
	}
}

func emptyInbound(id string) turncmd.NormalizedInbound {
	inbound := validInbound(id)
	inbound.Text = ""
	return inbound
}
