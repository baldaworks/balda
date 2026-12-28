package backoffice

import (
	"strconv"
	"strings"

	"github.com/baldaworks/balda/core/internal/apps/backoffice/security"
	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/webhookroutecmd"
)

const sessionPageSize = 20
const checkedFormValue = "yes"

func webhookPublicEndpoint(config ResolvedServerConfig) (string, string) {
	basePath := config.BasePath
	if config.WebhookURLBasePath != nil {
		basePath = *config.WebhookURLBasePath
	}
	origin := config.PublicURL
	if config.WebhookPublicOrigin != nil {
		origin = *config.WebhookPublicOrigin
	}
	return origin, origin + webhookroutecmd.CanonicalPath(basePath, "")
}

func newSecurityService(store usercmd.Store, server ResolvedServerConfig) (*security.Service, error) {
	return security.NewService(store, security.Config{
		AccessTTL: server.AccessTokenTTL, RefreshTTL: server.RefreshTokenTTL,
		Origin: server.PublicURL, CeremonyTTL: server.CeremonyTTL,
	})
}

func parseFormVersion(raw string) (uint64, error) {
	version, err := strconv.ParseUint(strings.TrimSpace(raw), 10, 64)
	if err != nil || version == 0 {
		return 0, usercmd.ErrInvalid
	}
	return version, nil
}
