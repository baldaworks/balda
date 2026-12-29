//go:build integration || e2e

package backoffice

import (
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
)

func createAccessTestUser(t *testing.T, store usercmd.Store, user usercmd.User) usercmd.User {
	t.Helper()
	hash := validPasswordHash(t)
	audit := usercmd.AuditEvent{
		ID: "create-" + user.ID, Action: usercmd.AuditActionCredentialChanged, Outcome: usercmd.AuditOutcomeSucceeded,
		TargetType: usercmd.AuditTargetUser, TargetID: user.ID, Source: "access-test", OccurredAt: user.CreatedAt,
	}
	if err := store.CreateUser(t.Context(), user, usercmd.CredentialSecret{UserID: user.ID, PasswordHash: hash}, audit); err != nil {
		t.Fatal(err)
	}
	return user
}
