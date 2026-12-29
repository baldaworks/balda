package balda

import (
	"time"

	baldaagent "github.com/baldaworks/balda/core/internal/apps/balda/agent"
	"github.com/baldaworks/balda/core/internal/apps/balda/secrets"
	"github.com/baldaworks/balda/core/internal/apps/balda/sshconnections"
	"github.com/baldaworks/balda/core/internal/apps/balda/sshtransport"
	"github.com/baldaworks/balda/core/internal/apps/balda/state"
)

func provideSSHRuntime(timeout time.Duration) func(*sshconnections.Service) baldaagent.SSHRuntime {
	return func(access *sshconnections.Service) baldaagent.SSHRuntime {
		return baldaagent.SSHRuntime{Access: access, StartupTimeout: timeout}
	}
}

func newSSHConnections(provider state.Provider, root *secrets.Root) (*sshconnections.Service, error) {
	protector, err := root.Protector(secrets.ScopeSSHConnectionKey)
	if err != nil {
		return nil, err
	}
	return sshconnections.NewService(provider.SSHConnections(), protector, sshtransport.Client{}), nil
}
