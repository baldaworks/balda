package balda

import (
	"github.com/baldaworks/balda/internal/apps/balda/secrets"
	"github.com/baldaworks/balda/internal/apps/balda/sshconnections"
	"github.com/baldaworks/balda/internal/apps/balda/sshtransport"
	"github.com/baldaworks/balda/internal/apps/balda/state"
)

func newSSHConnections(provider state.Provider, root *secrets.Root) (*sshconnections.Service, error) {
	protector, err := root.Protector(secrets.ScopeSSHConnectionKey)
	if err != nil {
		return nil, err
	}
	return sshconnections.NewService(provider.SSHConnections(), protector, sshtransport.Client{}), nil
}
