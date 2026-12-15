package balda

import (
	"github.com/baldaworks/balda/internal/apps/balda/integrations"
	"github.com/baldaworks/balda/internal/apps/balda/secrets"
)

func newIntegrationCredentials(root *secrets.Root) (*integrations.Credentials, error) {
	protector, err := root.Protector(secrets.ScopeIntegrationCredential)
	if err != nil {
		return nil, err
	}
	return integrations.NewCredentials(protector), nil
}
