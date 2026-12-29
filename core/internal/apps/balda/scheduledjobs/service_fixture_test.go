package scheduledjobs

import (
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/auth"
)

func newOwnerStoreForTest(t *testing.T, userID int64, chatID int64) *auth.OwnerStore {
	t.Helper()

	store, err := auth.NewOwnerStore(&fakeOwnerKVStore{})
	if err != nil {
		t.Fatalf("NewOwnerStore() error = %v", err)
	}
	if _, err := store.RegisterOwner(userID, chatID); err != nil {
		t.Fatalf("RegisterOwner() error = %v", err)
	}
	return store
}
