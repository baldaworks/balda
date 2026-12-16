package balda

import (
	"github.com/baldaworks/balda/internal/apps/balda/channel"
	"github.com/baldaworks/balda/internal/apps/balda/channel/slackagent/slackagentfx"
	"github.com/baldaworks/balda/internal/apps/balda/integrationruntime"
	"github.com/baldaworks/balda/internal/apps/balda/integrations"
	"github.com/baldaworks/balda/internal/apps/balda/sessionapp"
	"github.com/baldaworks/balda/internal/apps/balda/state"
	"go.uber.org/fx"
)

func newManagedTransports(records integrationruntime.Records) (*integrationruntime.Manager, error) {
	return integrationruntime.New(records, nil)
}

var managedTransportModule = fx.Module("managed_transports", fx.Provide(
	newManagedTransports,
	newTransportFactories,
	func(m *integrationruntime.Manager) sessionapp.TelegramTopicChannel { return m },
	func(m *integrationruntime.Manager) slackagentfx.SessionCloser { return m },
	func(m *integrationruntime.Manager) channel.LiveDelivery { return m },
	func(p state.Provider) integrationruntime.Records { return p.Integrations() },
	func(p state.Provider) integrations.Store { return p.Integrations() },
	func(m *integrationruntime.Manager) integrations.Runtime { return m },
	integrations.NewLifecycle,
))
