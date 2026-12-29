//go:build unit || (!integration && !e2e)

package session

import (
	"errors"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/sessioncmd"
	baldastate "github.com/baldaworks/balda/core/internal/apps/balda/state"
)

func TestRecoverApplyingColdFreshLifetimeRejectsMismatchedReceiptBeforeMutation(t *testing.T) {
	requested := "requested"
	other := "other"
	raw, err := encodeConfigurationSummary(sessioncmd.ConfigurationSummary{RequestedModel: &requested})
	if err != nil {
		t.Fatal(err)
	}
	manager := &Manager{}
	err = manager.recoverApplyingColdFreshLifetime(t.Context(), baldastate.RuntimeOperationRecord{
		TargetConfigurationSummaryJSON: raw,
		TargetRequestedModel:           &other,
	})
	if !errors.Is(err, ErrRuntimeRecoveryRequired) {
		t.Fatalf("recoverApplyingColdFreshLifetime() = %v", err)
	}
}
