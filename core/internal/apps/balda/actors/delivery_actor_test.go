//go:build unit || (!integration && !e2e)

package actors

import (
	"testing"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/deliveryworkflow"
	baldastate "github.com/baldaworks/balda/core/internal/apps/balda/state"
)

func TestDeliveryReadyForAttemptNeverRetriesSendingDelivery(t *testing.T) {
	record := baldastate.DeliveryRecord{
		Status:    baldastate.DeliveryStatusSending,
		UpdatedAt: time.Now().Add(-60 * time.Second),
	}
	if deliveryworkflow.ReadyForAttempt(record) {
		t.Fatal("ReadyForAttempt(sending) = true, want false because send outcome is ambiguous")
	}
}
