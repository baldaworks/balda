package backoffice

import (
	"time"

	"github.com/baldaworks/balda/internal/apps/backoffice/security"
	"github.com/baldaworks/balda/internal/apps/balda/plugincmd"
)

func pluginAuthority(p security.Principal) plugincmd.Authority {
	return plugincmd.Authority{ServiceAccountDigest: p.ServiceAccountDigest, UserID: p.User.ID, UserVersion: p.User.Version, CredentialVersion: p.User.Credential.Version, MFAVersion: p.MFAVersion, SessionID: p.FamilyID, SessionVersion: p.Version, At: time.Now().UTC()}
}
