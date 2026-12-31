package balda

import (
	"github.com/baldaworks/balda/core/internal/apps/balda/channel"
	"github.com/baldaworks/balda/core/internal/apps/balda/channel/mattermost/mattermostfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/channel/slackagent/slackagentfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/channel/telegram/telegramfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/channel/zulip/zulipfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/integrationbackofficeapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/integrationruntime"
	"github.com/baldaworks/balda/core/internal/apps/balda/integrations"
	"github.com/baldaworks/balda/core/internal/apps/balda/providers"
	"github.com/baldaworks/balda/core/internal/apps/balda/sessionapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/state"
	"go.uber.org/fx"
)

func newManagedTransports(records integrationruntime.Records) (*integrationruntime.Manager, error) {
	return integrationruntime.New(records, nil)
}

var managedTransportModule = fx.Module("managed_transports", fx.Provide(
	newManagedTransports,
	newTransportFactories,
	integrationbackofficeapp.New,
	func(p state.Provider) integrations.ManagementStore { return p.Integrations() },
	func(m *integrationruntime.Manager) integrations.Live { return m },
	func(store integrations.ManagementStore, m integrations.Live, c *integrations.Credentials, shared ResolvedHTTPConfig, cfg BaldaConfig, catalog *providers.Service) *integrations.Service {
		gateway := shared.PublicURL(shared.BasePath + "/gateway")
		if cfg.Quickstart == "simple" {
			gateway = ""
		}
		return integrations.NewService(store, m, c, gateway, map[string]integrations.Verify{
			"telegram": telegramfx.VerifyAccount, "slackagent": slackagentfx.VerifyAccount, "mattermost": mattermostfx.VerifyAccount, "zulip": zulipfx.VerifyAccount,
		}, catalog.ProviderSelection)
	},
	func(m *integrationruntime.Manager) sessionapp.TelegramTopicChannel { return m },
	func(m *integrationruntime.Manager) slackagentfx.SessionCloser { return m },
	func(m *integrationruntime.Manager) channel.LiveDelivery { return m },
	func(p state.Provider) integrationruntime.Records { return p.Integrations() },
	func(p state.Provider) integrations.Store { return p.Integrations() },
	func(m *integrationruntime.Manager) integrations.Runtime { return m },
	integrations.NewLifecycle,
))
