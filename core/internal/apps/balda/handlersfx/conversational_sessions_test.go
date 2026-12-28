//go:build unit || (!integration && !e2e)

package handlersfx

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/auth"
	baldatelegram "github.com/baldaworks/balda/core/internal/apps/balda/channel/telegram"
	"github.com/baldaworks/balda/core/internal/apps/balda/ingressapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/turncmd"
)

func TestCollaboratorDMPreparationFailureRemainsRetryable(t *testing.T) {
	harness := newTestHarness(t)
	harness.handler.collaboratorStore, _ = newTestCollaboratorStore(auth.TelegramSubject(303))
	dependencyErr := errors.New("storage temporarily unavailable")
	harness.handler.sessionPreparer = ingressapp.SessionPreparerFunc(func(context.Context, ingressapp.InboundContext) (ingressapp.SessionPreparation, error) {
		return ingressapp.SessionPreparation{}, dependencyErr
	})
	service, err := harness.handler.telegramIngressService()
	if err != nil {
		t.Fatal(err)
	}
	result, err := service.Process(t.Context(), baldatelegram.NormalizeInbound(baldatelegram.MessageContext{Locator: baldatelegram.NewLocator(9303, 0), ChatID: 9303, MessageID: 10, UserID: 303, Text: "continue", IsDM: true}, "continue", time.Now()))
	settlement := result.Settlement
	if !errors.Is(err, dependencyErr) || settlement.Outcome != turncmd.InboundRetry {
		t.Fatalf("settlement = %+v, error = %v", settlement, err)
	}
	for _, envelope := range harness.dispatcher.commands {
		if envelope.Namespace == "human.inbound" {
			t.Fatal("published turn despite failed preparation")
		}
	}
}

func TestConversationalPresentationConsumesPreparedSession(t *testing.T) {
	expected := ingressapp.SessionPreparation{Ready: true, SessionID: "saved-session", UserID: "saved-user", RuntimeSnapshotID: "saved-snapshot"}
	calls := 0
	preparer := ingressapp.SessionPreparerFunc(func(_ context.Context, inbound ingressapp.InboundContext) (ingressapp.SessionPreparation, error) {
		calls++
		if inbound.UserID != "requester" {
			t.Fatalf("requester = %q", inbound.UserID)
		}
		return expected, nil
	})
	tests := []struct {
		name    string
		prepare func(context.Context, ingressapp.InboundContext) (ingressapp.SessionPreparation, error)
	}{
		{name: "telegram", prepare: (&telegramInboundHandler{sessionPreparer: preparer}).prepareTelegramSession},
		{name: "zulip", prepare: (&zulipInboundHandler{sessionPreparer: preparer}).prepareZulipSession},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			result, err := test.prepare(t.Context(), ingressapp.InboundContext{UserID: "requester"})
			if err != nil {
				t.Fatal(err)
			}
			if !result.Ready || result.SessionID != expected.SessionID || result.UserID != expected.UserID || result.RuntimeSnapshotID != expected.RuntimeSnapshotID {
				t.Fatalf("preparation = %+v", result)
			}
		})
	}
	if calls != len(tests) {
		t.Fatalf("preparation calls = %d", calls)
	}
}
