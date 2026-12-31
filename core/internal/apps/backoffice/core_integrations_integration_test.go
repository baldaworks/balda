//go:build integration

package backoffice

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"github.com/baldaworks/balda/core/internal/apps/balda/aliasfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/httpfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/integrationbackofficeapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/integrationcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/integrationruntime"
	"github.com/baldaworks/balda/core/internal/apps/balda/integrations"
	"github.com/baldaworks/balda/core/internal/apps/balda/scheduledjobs"
	"github.com/baldaworks/balda/core/internal/apps/balda/secrets"
	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
	"github.com/stretchr/testify/require"
)

type integrationTestToken string

func (t integrationTestToken) Bearer(context.Context, coreapi.OperationName) (coreapi.Bearer, error) {
	return coreapi.Bearer{Token: string(t)}, nil
}

func TestCoreIntegrationManagement(t *testing.T) {
	ctx := t.Context()
	provider, cfg := newHTTPAppTestState(t)
	service, err := newSecurityService(provider.Users(), cfg.Server)
	require.NoError(t, err)
	tokens := map[usercmd.Role]string{}
	for _, role := range []usercmd.Role{usercmd.RoleAdministrator, usercmd.RoleOperator} {
		u := bootstrapTestUser(string(role), usercmd.CredentialStateActive, role == usercmd.RoleAdministrator, time.Now().UTC())
		u.Role = role
		createAccessTestUser(t, provider.Users(), u)
		login, err := service.Login(ctx, u.Username, []byte(validPassword))
		require.NoError(t, err)
		tokens[role] = login.AccessToken
	}
	store := provider.Integrations()
	root, err := secrets.NewRoot(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{21}, 32)))
	require.NoError(t, err)
	protector, err := root.Protector(secrets.ScopeIntegrationCredential)
	require.NoError(t, err)
	var probes int
	var reject atomic.Bool
	reject.Store(true)
	var factories []integrationruntime.Factory
	verifiers := map[string]integrations.Verify{}
	for kind, purpose := range map[string]string{"telegram": "token", "slackagent": "bot_token", "mattermost": "token", "zulip": "api_key"} {
		verifiers[kind] = func(_ context.Context, _ integrationcmd.Options, keys map[string]string) (string, error) {
			probes++
			if !strings.HasPrefix(keys[purpose], "private-") {
				return "", fmt.Errorf("provider echoed %s", keys[purpose])
			}
			return kind + strings.TrimPrefix(keys[purpose], "private-"), nil
		}
		factories = append(factories, integrationruntime.Factory{ChannelType: kind, Gateway: kind,
			Open: func(_ context.Context, r integrationcmd.Record, _ <-chan struct{}) (integrationruntime.Client, error) {
				if r.ChannelType == "telegram" && reject.Load() {
					return integrationruntime.Client{}, integrationcmd.ErrRegistration
				}
				return integrationruntime.Client{Adapter: managementSink{}}, nil
			}})
	}
	live, err := integrationruntime.New(store, factories)
	require.NoError(t, err)
	require.NoError(t, live.Prepare(ctx))
	require.NoError(t, live.Start(ctx))
	defer func() { require.NoError(t, live.Stop(ctx)) }()
	assigned := false
	selection := func(_ context.Context, id string) (bool, bool, error) { return assigned, id == "default", nil }
	port := integrationbackofficeapp.New(integrations.NewService(store, live, integrations.NewCredentials(protector), "https://example.test/base/gateway", verifiers, selection))
	aliasService := aliasfx.NewService(provider)
	scheduleService := scheduledjobs.NewManagementWithResolver(provider.ScheduledJobs(), provider.ScheduleManagement(), provider.ScheduleRuns(), nil, nil, aliasfx.NewDestinationResolver(nil, provider, aliasService))
	rt := Runtime{config: cfg, provider: provider, aliases: aliasService, schedules: scheduleService}
	require.NoError(t, rt.ConfigureIntegrations(port))
	api, err := rt.CoreHandler()
	require.NoError(t, err)
	reg, err := httpfx.NewRegistry("")
	require.NoError(t, err)
	require.NoError(t, reg.AddCore("core", api))
	h := reg.Handler()
	admin := tokens[usercmd.RoleAdministrator]
	machine, err := rt.CreateServiceAccount(ctx, "management", usercmd.RoleAdministrator)
	require.NoError(t, err)
	request := func(method, path, body, token string, status int) string {
		t.Helper()
		req := httptest.NewRequest(method, "/api/core/v1/"+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		require.NotContains(t, w.Body.String(), "private-")
		require.NotContains(t, w.Body.String(), "rejected-key")
		require.Equal(t, status, w.Code, "%s %s: %s", method, path, w.Body.String())
		return w.Body.String()
	}
	const list = "integrations"
	const body = `{"channel_type":"telegram","display_name":"Alpha","settings":{"mode":"webhook","direct":false,"groups":false},"enabled":true,"token":"private-1"}`
	require.Contains(t, request("POST", list, strings.Replace(body, "true", "false", 1), machine, 422), "default_required")
	request("POST", list+"/check", body, admin, 422)
	assigned = true
	request("POST", list, strings.Replace(body, "{", `{"provider_id":"missing",`, 1), admin, 422)
	require.Zero(t, probes)
	normal := h
	for _, mode := range []string{"simple", "advanced", ""} {
		local := cfg
		local.Quickstart = mode
		runtime := Runtime{config: local, provider: provider}
		gateway := "https://example.test/base/gateway"
		if mode == "simple" {
			gateway = ""
		}
		service := integrations.NewService(store, live, integrations.NewCredentials(protector), gateway, verifiers, selection)
		require.NoError(t, runtime.ConfigureIntegrations(integrationbackofficeapp.New(service)))
		handler, err := runtime.CoreHandler()
		require.NoError(t, err)
		h = http.StripPrefix("/api/core/v1", handler)
		caps := request("GET", "transport-capabilities", "", admin, 200)
		require.Contains(t, caps, `"telegram_polling":true`)
		if mode == "simple" {
			require.Contains(t, caps, `"callbacks":false`)
			require.Contains(t, caps, `"webhooks":false`)
			require.Contains(t, request("POST", list, body, admin, 422), "callbacks_disabled")
			request("POST", list+"/check", body, admin, 422)
			request("POST", "webhooks", "{}", machine, 403)
			require.Zero(t, probes)
			request("POST", list+"/check", strings.Replace(body, "webhook", "polling", 1), admin, 204)
			require.Equal(t, 1, probes)
			probes = 0
		} else {
			require.Contains(t, caps, `"callbacks":true`)
			require.Contains(t, caps, `"webhooks":true`)
		}
	}
	h = normal
	request("GET", list, "", "", 401)
	request("POST", list, body, tokens[usercmd.RoleOperator], 403)
	request("POST", list+"/check", body, admin, 204)
	require.Equal(t, 1, probes)
	require.Contains(t, request("POST", list, strings.ReplaceAll(body, `"token":"private-1"`, `"token":""`), machine, 422), `"field":"token"`)
	require.Equal(t, 1, probes)
	request("POST", list, strings.ReplaceAll(body, "private-1", "rejected-key"), machine, 422)
	require.Contains(t, request("GET", list, "", admin, 200), `"total":0`)
	var bot coreapi.Integration
	require.NoError(t, json.Unmarshal([]byte(request("POST", list, strings.Replace(body, "{", `{"provider_id":"default",`, 1), machine, 200)), &bot))
	require.NotEmpty(t, bot.ID)
	require.Equal(t, "1", bot.Version)
	require.Equal(t, "https://example.test/base/gateway/telegram/"+bot.ID, bot.Endpoints[0].URL)
	require.False(t, bot.Settings.Direct.Or(true))
	require.False(t, bot.Settings.Groups.Or(true))
	path := list + "/" + bot.ID
	require.Eventually(t, func() bool {
		status, _ := live.Status(integrationcmd.ID(bot.ID))
		return status.Phase == integrationcmd.Failed
	}, time.Second, time.Millisecond)
	require.Contains(t, request("GET", path, "", admin, 200), `"failure_code":"registration"`)
	reject.Store(false)
	request("POST", path+"/retry", `{"expected_version":"1"}`, admin, 200)
	require.Eventually(t, func() bool {
		status, _ := live.Status(integrationcmd.ID(bot.ID))
		return status.Phase == integrationcmd.Connected
	}, time.Second, time.Millisecond)
	require.Contains(t, request("POST", list, body, admin, 409), "duplicate_account")
	edit := strings.ReplaceAll(strings.ReplaceAll(body, "Alpha", "Beta"), `"token":"private-1"`, `"expected_version":"1","token":""`)
	request("PUT", path, strings.ReplaceAll(edit, `"token":""`, `"token":"rejected-key"`), machine, 422)
	require.Contains(t, request("GET", path, "", admin, 200), "Alpha")
	require.Contains(t, request("PUT", path, edit, admin, 200), `"provider_id":"default"`)
	require.Contains(t, request("PUT", path, edit, machine, 409), "version_conflict")
	require.Contains(t, request("GET", "overview", "", admin, 200), "Beta")
	require.Contains(t, request("PUT", path+"/selection", `{"enabled":false,"expected_version":"2"}`, machine, 200), "Disabled")
	require.Contains(t, request("GET", list+"?status=Disabled&channel_type=telegram", "", machine, 200), `"total":1`)
	request("PUT", path+"/selection", `{"enabled":true,"expected_version":"3"}`, machine, 200)
	server := httptest.NewServer(h)
	defer server.Close()
	client, err := coreapi.NewClient(server.URL+"/api/core/v1", integrationTestToken(machine))
	require.NoError(t, err)
	for _, raw := range []string{
		`{"channel_type":"slackagent","settings":{},"bot_token":"private-1","signing_secret":"private-signing"}`,
		`{"channel_type":"mattermost","settings":{"server_url":"https://mm.example","bot_user_id":"userid","bot_username":"bot","commands_enabled":true},"commands_token":"private-commands","token":"private-1"}`,
		`{"channel_type":"zulip","settings":{"server_url":"https://zulip.example","bot_email":"bot@example.test"},"api_key":"private-1","webhook_token":"private-hook"}`,
		`{"channel_type":"telegram","settings":{"mode":"polling"},"token":"private-1"}`,
	} {
		for n := 1; n <= 2; n++ {
			var in coreapi.IntegrationInput
			require.NoError(t, json.Unmarshal([]byte(strings.ReplaceAll(strings.Replace(raw, "{", `{"display_name":"Demo","enabled":true,`, 1), "private-1", fmt.Sprintf("private-%d", n))), &in))
			in.Enabled = true
			in.DisplayName = fmt.Sprintf("Demo %s %d", in.ChannelType, n)
			if in.ChannelType == "telegram" && n == 1 {
				continue
			}
			res, err := client.CreateIntegration(ctx, &in)
			require.NoError(t, err)
			require.IsType(t, &coreapi.Integration{}, res)
			created := res.(*coreapi.Integration)
			require.Eventually(t, func() bool {
				current, _ := live.Status(integrationcmd.ID(created.ID))
				return current.Phase == integrationcmd.Connected
			}, time.Second, time.Millisecond)
			if in.ChannelType == "mattermost" {
				rec := res.(*coreapi.Integration)
				before := probes
				in.Settings.ServerURL.SetTo("https://different.example")
				in.ExpectedVersion.SetTo(rec.Version)
				in.Token.Reset()
				response, err := client.UpdateIntegration(ctx, &in, coreapi.UpdateIntegrationParams{ID: rec.ID})
				require.NoError(t, err)
				require.IsType(t, &coreapi.UpdateIntegrationUnprocessableEntity{}, response)
				require.Equal(t, before, probes)
			}
		}
	}
	require.Contains(t, request("GET", list+"?channel_type=telegram&status=Connected", "", machine, 200), `"total":2`)
	require.Contains(t, request("GET", list+"?q=DEMO&sort=display_name&direction=desc&page=2&per_page=2", "", admin, 200), "Demo slackagent 2")
	require.Contains(t, request("GET", list+"?per_page=1&page=8", "", machine, 200), `"page":8`)
	request("GET", list+"?sort=arbitrary", "", machine, 422)
	require.Contains(t, request("POST", "aliases", `{"name":"alerts","locator_ref":"telegram:10:0"}`, admin, 422), "ambiguous_destination")
	require.Contains(t, request("POST", "aliases", `{"name":"alerts","locator_ref":"telegram:10:0","integration_id":"`+bot.ID+`"}`, admin, 201), bot.ID)
	const schedule = `{"id":"daily","cron":"0 9 * * *","report_to":"telegram:10:0","content":"check","keep_session":false}`
	require.Contains(t, request("POST", "schedules", schedule, machine, 422), "ambiguous_destination")
	selected := strings.Replace(schedule, "{", `{"integration_id":"`+bot.ID+`",`, 1)
	require.Contains(t, request("POST", "schedules", selected, admin, 201), bot.ID)
	require.Contains(t, request("GET", "schedules/daily", "", machine, 200), bot.ID)
	request("DELETE", path, `{"expected_version":"4","confirm":false}`, admin, 422)
	request("DELETE", path, `{"expected_version":"4","confirm":true}`, machine, 204)
	request("GET", path, "", admin, 404)
	require.NotContains(t, request("GET", "overview", "", admin, 200), "Beta")
	require.Contains(t, request("GET", list+"?per_page=1&page=8", "", machine, 200), `"page":7`)
	frames, err := store.Credentials(ctx)
	require.NoError(t, err)
	for _, frame := range frames {
		require.NotEqual(t, bot.ID, string(frame.ID))
		require.NotContains(t, string(frame.Ciphertext), "private-")
	}
}
