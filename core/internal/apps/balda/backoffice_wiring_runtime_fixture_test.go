//go:build integration || e2e

package balda

import (
	"testing"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"

	"github.com/baldaworks/balda/core/internal/apps/balda/state"
	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
)

// These HTTP fixtures need a ready administrator. Login and password policy
// have separate coverage in Backoffice and userpassword.
func seedBackofficeAdmin(t *testing.T, provider state.Provider) string {
	t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte("correct horse battery staple"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	user := usercmd.User{
		ID: uuid.NewString(), DisplayName: usercmd.PrimaryUsername, Username: usercmd.PrimaryUsername,
		NormalizedUsername: usercmd.PrimaryUsername, Status: usercmd.StatusActive, Role: usercmd.RoleAdministrator,
		Credential: usercmd.Credential{State: usercmd.CredentialStateActive, Version: 1},
		Primary:    true, Version: 1, CreatedAt: now, UpdatedAt: now,
	}
	audit := usercmd.AuditEvent{
		ID: uuid.NewString(), Action: usercmd.AuditActionCredentialChanged, Outcome: usercmd.AuditOutcomeSucceeded,
		TargetType: usercmd.AuditTargetUser, TargetID: user.ID, Source: "test", OccurredAt: now,
	}
	secret := usercmd.CredentialSecret{UserID: user.ID, PasswordHash: string(hash)}
	if err := provider.Users().CreateUser(t.Context(), user, secret, audit); err != nil {
		t.Fatal(err)
	}
	return user.ID
}
