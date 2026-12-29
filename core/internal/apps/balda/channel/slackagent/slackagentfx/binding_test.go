//go:build unit || (!integration && !e2e)

package slackagentfx

import (
	"fmt"
	"strings"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/channel/slackagent"
	baldasession "github.com/baldaworks/balda/core/internal/apps/balda/session"
)

func TestSlackInvitationRemovedBeforeHistoricalHydrationAndDispatch(t *testing.T) {
	envelope := contextualMentionEnvelope(t, "1.1", "2.0")
	manager := existingSessionManager(t, envelope.Locator, envelope.Subject, baldasession.KindChat)
	dispatcher := &dispatcherRecorder{}
	historyFiles := &historicalContextHydratorStub{}
	payload := "bind_" + strings.Repeat("x", 32)
	history := &threadHistoryStub{snapshot: slackagent.ThreadSnapshot{RootTS: "1.1", CutoffTS: "2.0", Available: true, Messages: []slackagent.ThreadMessage{{TS: "1.1", Text: payload}, {TS: "1.2", Text: "Useful prior discussion"}}}}
	processor := newTestInboundProcessorWithHistoricalFiles(t, manager, dispatcher, &sessionLifecycleStub{}, history, historyFiles)
	if _, err := processor.ProcessInbound(t.Context(), envelope); err != nil {
		t.Fatal(err)
	}
	if len(historyFiles.snapshot.Messages) != 1 || historyFiles.snapshot.Messages[0].Text != "Useful prior discussion" {
		t.Fatalf("credentials reached history hydration %+v", historyFiles.snapshot)
	}
	if len(dispatcher.commands) != 1 || strings.Contains(fmt.Sprintf("%+v", dispatcher.commands), payload) {
		t.Fatal("missing safe durable turn")
	}
}
