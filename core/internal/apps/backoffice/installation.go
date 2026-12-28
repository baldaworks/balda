package backoffice

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/userpassword"
	"github.com/google/uuid"
)

// InstallationStore exposes no password reset or existing-account operations.
type InstallationStore interface {
	Issue(ctx context.Context, digest string, expires time.Time) error
	Claim(ctx context.Context, digest string, user usercmd.User, hash func() (string, error), audit usercmd.AuditEvent) error
}

// IssueSetupCode is for the local maintenance command only.
func IssueSetupCode(ctx context.Context, store InstallationStore) ([]byte, error) {
	code, err := userpassword.Generate()
	if err != nil {
		return nil, err
	}
	if err := store.Issue(ctx, setupDigest(code), time.Now().Add(10*time.Minute)); err != nil {
		clear(code)
		return nil, err
	}
	return code, nil
}

func setupDigest(code []byte) string {
	sum := sha256.Sum256(code)
	return hex.EncodeToString(sum[:])
}

// ClaimInstallation can only create the canonical primary user.
func ClaimInstallation(ctx context.Context, store InstallationStore, code, password []byte) error {
	now := time.Now().UTC()
	user := primaryAdministrator(uuid.NewString(), now)
	hash := func() (string, error) { return userpassword.Hash(password) }
	audit := bootstrapAudit(user.ID, "first-run administrator", now, uuid.NewString())
	return store.Claim(ctx, setupDigest(code), user, hash, audit)
}
