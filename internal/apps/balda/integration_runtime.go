package balda

import (
	"github.com/baldaworks/balda/internal/apps/balda/channel"
	"github.com/baldaworks/balda/internal/apps/balda/integrationruntime"
	"github.com/baldaworks/balda/internal/apps/balda/integrations"
	"github.com/baldaworks/balda/internal/apps/balda/state"
	"go.uber.org/fx"
)

type managedTransportsParams struct {
	fx.In
	Records   integrationruntime.Records
	Factories []integrationruntime.Factory `group:"balda_integration_factories"`
}

func newManagedTransports(p managedTransportsParams) (*integrationruntime.Manager, error) {
	return integrationruntime.New(p.Records, p.Factories)
}

var managedTransportModule = fx.Module("managed_transports", fx.Provide(
	newManagedTransports,
	func(m *integrationruntime.Manager) channel.LiveDelivery { return m },
	func(p state.Provider) integrationruntime.Records { return p.Integrations() },
	func(p state.Provider) integrations.Store { return p.Integrations() },
	func(m *integrationruntime.Manager) integrations.Runtime { return m },
	integrations.NewLifecycle,
))
