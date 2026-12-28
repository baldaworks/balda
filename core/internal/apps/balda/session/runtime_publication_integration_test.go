//go:build integration

package session

import (
	"testing"

	baldastate "github.com/baldaworks/balda/core/internal/apps/balda/state"
	"github.com/baldaworks/balda/core/internal/apps/balda/statetest"
)

func TestPublishRuntimeUsesGuardedSQLiteCommit(t *testing.T) {
	provider, err := baldastate.NewSQLiteProvider(t.Context(), statetest.TempSQLite(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = provider.Close() })
	if err := provider.Sessions().Upsert(t.Context(), baldastate.SessionRecord{
		SessionID: "session", UserID: "user", ChannelType: baldastate.ChannelTypeTelegram,
		AddressKey: "session:0", AddressJSON: `{}`, AgentName: "agent",
		RuntimeSnapshotID: "snapshot", ProviderBindingJSON: publicationBinding,
		ArchiveID: publicationArchiveID, RuntimeGeneration: 1, EffectiveModel: publicationOriginalModel,
		RuntimeOutcome: publicationOutcome, Status: baldastate.SessionStatusActive,
	}); err != nil {
		t.Fatal(err)
	}
	incumbent, candidate := publicationSlots(t, nil)
	topic := &TopicSession{sessionID: "session", runtime: incumbent}
	manager := publicationManager(topic, provider.RuntimeOperations())

	terminal, published, err := manager.publishRuntime(t.Context(), incumbent, candidate, publicationIntent(), baldastate.RuntimeOperationOutcomeContextPreserved)
	if err != nil || !published || terminal.State != baldastate.RuntimeOperationTerminal {
		t.Fatalf("publishRuntime() = %+v, %v, %v", terminal, published, err)
	}
	committed, found, err := provider.Sessions().GetBySessionID(t.Context(), "session")
	if err != nil || !found {
		t.Fatalf("GetBySessionID() = %+v, %v, %v", committed, found, err)
	}
	if committed.RuntimeGeneration != 2 || committed.ArchiveID != publicationArchiveID ||
		committed.EffectiveModel != "model-2" || committed.RuntimeOutcome != publicationOutcome {
		t.Fatalf("committed runtime = %+v", committed)
	}
}
