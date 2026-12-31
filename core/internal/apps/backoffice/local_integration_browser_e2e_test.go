//go:build e2e

package backoffice

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"hash/crc32"
	"net/http/httptest"
	"os"
	"os/signal"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/aliasfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/auth"
	"github.com/baldaworks/balda/core/internal/apps/balda/chatarchiveapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/chatarchivebackofficeapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/chatarchivecmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/httpfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/integrationbackofficeapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/integrationcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/integrationruntime"
	"github.com/baldaworks/balda/core/internal/apps/balda/integrations"
	"github.com/baldaworks/balda/core/internal/apps/balda/providers"
	"github.com/baldaworks/balda/core/internal/apps/balda/scheduledjobs"
	"github.com/baldaworks/balda/core/internal/apps/balda/secrets"
	"github.com/baldaworks/balda/core/internal/apps/balda/sshconnections"
	"github.com/baldaworks/balda/core/internal/apps/balda/sshtransport"
	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/webhookbackofficeapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/webhookmanagement"
	"github.com/baldaworks/balda/core/internal/apps/balda/webhookroutefx"
	"github.com/baldaworks/runtime/v2/agentconfig"
	"github.com/stretchr/testify/require"
)

// TestLocalIntegrationBrowserHost serves only on a loopback test listener.
// Use the real API and a disposable database. No messenger SDK or credentials
// are needed to exercise saved failures, retries and human access.
func TestLocalIntegrationBrowserHost(t *testing.T) {
	if os.Getenv("BALDA_LOCAL_QA") != "1" {
		t.Skip()
	}
	ctx := t.Context()
	const browserTelegram = "telegram"
	channels := auth.NewBindingChannels(nil)
	provider, cfg := newHTTPAppTestState(t)
	// Chromium needs the exact localhost UI origin for the virtual authenticator.
	if origin := os.Getenv("BACKOFFICE_QA_URL"); origin == "http://localhost:8097" {
		cfg.Server.PublicURL = origin
	}
	// Archive links and ownership must survive the disappearance of the bot.
	now := time.Now().UTC()
	archived := chatarchivecmd.Session{
		ID: "33c9805d-c079-4f04-a52b-77f0ce015d47", StableID: "qa-session", RuntimeID: "qa-session",
		Persistence: "sqlite", BootID: "qa", StartedAt: now, ObservedAt: now,
		Location: chatarchivecmd.Location{
			IntegrationID: "25a60668-00fc-4411-903a-871953bc6635", Channel: browserTelegram,
			AddressKey: "9001:0", Locator: "telegram:9001:0", Audience: "personal", Subdivision: "root",
		},
	}
	archive := provider.ChatArchive()
	intent, err := archive.Begin(ctx, chatarchivecmd.Intent{Token: "qa-create", Kind: chatarchivecmd.KindFresh, Session: archived, At: now})
	require.NoError(t, err)
	_, err = archive.Activate(ctx, intent.Token, nil)
	require.NoError(t, err)
	for _, role := range []usercmd.Role{usercmd.RoleAdministrator, usercmd.RoleOperator} {
		u := bootstrapTestUser(string(role), usercmd.CredentialStateActive, role == usercmd.RoleAdministrator, time.Now().UTC())
		u.Role = role
		createAccessTestUser(t, provider.Users(), u)
	}
	store := provider.Integrations()
	root, err := secrets.NewRoot(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{21}, 32)))
	require.NoError(t, err)
	protector, err := root.Protector(secrets.ScopeIntegrationCredential)
	require.NoError(t, err)

	var failed sync.Map
	var factories []integrationruntime.Factory
	verifiers := map[string]integrations.Verify{}
	for kind, purpose := range map[string]string{browserTelegram: "token", "slackagent": "bot_token", "mattermost": "token", "zulip": "api_key"} {
		verifiers[kind] = func(_ context.Context, _ integrationcmd.Options, keys map[string]string) (string, error) {
			if !strings.HasPrefix(keys[purpose], "private-") {
				return "", integrationcmd.ErrIdentity
			}
			return fmt.Sprintf("%s-%d", kind, crc32.ChecksumIEEE([]byte(keys[purpose]))), nil
		}
		factories = append(factories, integrationruntime.Factory{ChannelType: kind, Gateway: kind,
			Open: func(_ context.Context, r integrationcmd.Record, _ <-chan struct{}) (integrationruntime.Client, error) {
				if strings.HasPrefix(r.DisplayName, "Retry fixture") && failFirst(&failed, r.ID) {
					return integrationruntime.Client{}, integrationcmd.ErrRegistration
				}
				binding := usercmd.BindingIntegration{IntegrationID: string(r.ID), ChannelType: r.ChannelType, Key: fmt.Sprint(crc32.ChecksumIEEE([]byte(r.ID)))}
				if r.ChannelType == browserTelegram {
					if err := channels.Register(usercmd.BindingChannel{Integration: binding, Name: r.DisplayName, BotUsername: "qa_bot"}); err != nil {
						return integrationruntime.Client{}, err
					}
				}
				return integrationruntime.Client{Adapter: managementSink{}, Close: func() { channels.Unregister(binding) }}, nil
			}})
	}
	live, err := integrationruntime.New(store, factories)
	require.NoError(t, err)
	require.NoError(t, live.Prepare(ctx))
	require.NoError(t, live.Start(ctx))
	defer func() { require.NoError(t, live.Stop(ctx)) }()

	aliasService := aliasfx.NewService(provider)
	scheduleService := scheduledjobs.NewManagementWithResolver(provider.ScheduledJobs(), provider.ScheduleManagement(), provider.ScheduleRuns(), nil, nil, aliasfx.NewDestinationResolver(nil, provider, aliasService))
	invites, err := auth.NewBindingInvitations(provider.Users().(usercmd.InvitationStore))
	require.NoError(t, err)
	// Exercise the real editor endpoints without starting a provider or delivering reports.
	keys, err := newProviderProtector(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)))
	require.NoError(t, err)
	configured := map[string]agentconfig.Config{
		"alpha": {Type: agentconfig.AgentTypeCodexACP, CodexACP: &agentconfig.ACPConfig{}},
		"beta":  {Type: agentconfig.AgentTypeCodexACP, CodexACP: &agentconfig.ACPConfig{}},
	}
	catalog := providers.New(configured, provider.ProviderManagement(), keys)
	require.NoError(t, catalog.ImportDefault(ctx, "alpha"))
	port := integrationbackofficeapp.New(integrations.NewService(store, live, integrations.NewCredentials(protector), "https://example.test/base/gateway", verifiers, catalog.ProviderSelection))
	base, public := "/webhooks", "https://gateway.example.test"
	cfg.Server.WebhookURLBasePath, cfg.Server.WebhookPublicOrigin = &base, &public
	routes := webhookmanagement.New(webhookroutefx.NewStore(provider))
	rt := Runtime{
		providers:       catalog,
		webhooks:        webhookbackofficeapp.New(routes, nil, provider.WebhookAdmissions()),
		bindingChannels: channels, invitations: invites, chatArchive: chatarchivebackofficeapp.New(chatarchiveapp.NewReader(provider.ChatArchive())),
		config: cfg, provider: provider, aliases: aliasService, schedules: scheduleService,
	}
	require.NoError(t, rt.ConfigureIntegrations(port))
	sshKeys, err := root.Protector(secrets.ScopeSSHConnectionKey)
	require.NoError(t, err)
	require.NoError(t, rt.ConfigureSSHConnections(sshconnections.NewService(provider.SSHConnections(), sshKeys, &sshtransport.Client{})))
	api, err := rt.CoreHandler()
	require.NoError(t, err)
	reg, err := httpfx.NewRegistry("")
	require.NoError(t, err)
	require.NoError(t, reg.AddCore("core", api))
	h := reg.Handler()
	server := httptest.NewServer(h)
	defer server.Close()
	t.Logf("QA Core at %s/api/core/v1", server.URL)
	stop, cancel := signal.NotifyContext(ctx, os.Interrupt)
	defer cancel()
	select {
	case <-stop.Done():
	case <-time.After(35 * time.Minute):
	}
}

func failFirst(seen *sync.Map, id integrationcmd.ID) bool {
	_, loaded := seen.LoadOrStore(id, true)
	return !loaded
}
