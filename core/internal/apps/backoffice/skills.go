package backoffice

import (
	"time"

	"github.com/baldaworks/balda/core/internal/apps/backoffice/security"
	"github.com/baldaworks/balda/core/internal/apps/balda/skillcmd"
)

func skillAuthority(p security.Principal) skillcmd.Authority {
	if p.ServiceAccountDigest != "" {
		return skillcmd.NewServiceAccountAuthority(p.User.ID, p.ServiceAccountDigest, time.Now().UTC())
	}
	return skillcmd.NewBrowserAuthority(p.User.ID, p.User.Version, p.User.Credential.Version, p.MFAVersion, p.FamilyID, p.Version, time.Now().UTC())
}
