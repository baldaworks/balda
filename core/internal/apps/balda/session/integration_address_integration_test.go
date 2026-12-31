//go:build integration

package session

import (
	"context"
	"testing"

	baldastate "github.com/baldaworks/balda/core/internal/apps/balda/state"
	"github.com/baldaworks/balda/core/internal/apps/balda/turncmd"
)

func TestIntegrationSessionAddress(t *testing.T) {
	f := newArchiveFixture(t)
	manager := f.manager()
	manager.integrationProvider = func(context.Context, string) (string, error) { return "", nil }
	ctx := t.Context()
	seen := make(map[string]bool)
	for _, id := range []string{"02c6074d-6a2e-4ade-afd1-52ce2d229ed0", "999263c9-9b22-410b-b02c-b66159780d50"} {
		for _, topic := range []int{0, 9} {
			input := archiveInput()
			input.Locator = testTelegramLocator(10, topic)
			input.Locator.IntegrationID = id
			resolved, err := manager.ResolveLocator(ctx, input.Locator)
			if err != nil || seen[resolved.SessionID] || resolved.SessionID == input.Locator.SessionID {
				t.Fatalf("resolved %v: %v", resolved, err)
			}
			seen[resolved.SessionID] = true
			result, err := manager.EnsureSessionForTurn(ctx, input, "managed")
			if err != nil || result.Activation == nil || result.Activation.IntegrationID != id || result.Activation.SessionID != resolved.SessionID {
				t.Fatalf("activation %v: %v", result.Activation, err)
			}
			restored, err := f.manager().RestoreSession(ctx, input)
			if err != nil || restored.GetSessionID() != resolved.SessionID || restored.GetArchiveID() != result.GetArchiveID() {
				t.Fatalf("restore %s: %v", resolved.SessionID, err)
			}
			payload := turncmd.SessionTurnPayload{Locator: resolved, Activation: result.Activation}
			if _, err := turncmd.SessionTurnEnvelope(payload); err != nil {
				t.Fatal(err)
			}
			payload.Locator.IntegrationID = "different"
			if _, err := turncmd.SessionTurnEnvelope(payload); err == nil {
				t.Fatal("accepted activation from another bot")
			}
		}
	}
}

func TestIntegrationPreservesImportedSessionID(t *testing.T) {
	f := newArchiveFixture(t)
	loc := testTelegramLocator(10, 9)
	loc.IntegrationID = "02c6074d-6a2e-4ade-afd1-52ce2d229ed0"
	saved := baldastate.SessionRecord{
		SessionID: "imported-id", IntegrationID: loc.IntegrationID,
		ChannelType: loc.ChannelType, AddressKey: loc.AddressKey, AddressJSON: loc.AddressJSON,
	}
	if err := f.provider.Sessions().Upsert(t.Context(), saved); err != nil {
		t.Fatal(err)
	}
	got, err := f.manager().ResolveLocator(t.Context(), loc)
	if err != nil || got.SessionID != saved.SessionID {
		t.Fatalf("restored session ID = %s, err=%v", got.SessionID, err)
	}
}
