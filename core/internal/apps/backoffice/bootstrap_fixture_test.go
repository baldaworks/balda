package backoffice

import (
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
)

func bootstrapTestUser(id string, state usercmd.CredentialState, primary bool, now time.Time) usercmd.User {
	return usercmd.User{
		ID: id, DisplayName: id, Username: id, NormalizedUsername: id,
		Status: usercmd.StatusActive, Role: usercmd.RoleAdministrator,
		Credential: usercmd.Credential{State: state, MustChange: state == usercmd.CredentialStateTemporary, Version: 1},
		Primary:    primary, Version: 1, CreatedAt: now, UpdatedAt: now,
	}
}
