//go:build unit || (!integration && !e2e)

package session

import (
	"errors"
	"testing"

	baldastate "github.com/baldaworks/balda/core/internal/apps/balda/state"
)

func TestApplyingNonModelRecoveryRemainsGenericallyFenced(t *testing.T) {
	for _, kind := range []baldastate.RuntimeOperationKind{
		baldastate.RuntimeOperationKindProvider,
		baldastate.RuntimeOperationKindLifetime,
	} {
		t.Run(string(kind), func(t *testing.T) {
			manager, topic, store, locator := recoveryManager(t, baldastate.RuntimeOperationApplying, 1)
			store.operation.Kind = string(kind)
			if _, err := manager.RestoreSession(t.Context(), SessionContext{Locator: locator, UserID: recoveryUserID}); !errors.Is(err, ErrRuntimeRecoveryRequired) {
				t.Fatalf("RestoreSession() error = %v, want recovery required", err)
			}
			if store.operation.State != baldastate.RuntimeOperationApplying {
				t.Fatalf("operation = %+v, want applying", store.operation)
			}
			if _, err := topic.AcquireRuntime(); !errors.Is(err, ErrRuntimeRecoveryRequired) {
				t.Fatalf("AcquireRuntime() error = %v, want recovery required", err)
			}
		})
	}
}
