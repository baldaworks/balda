package backoffice

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"github.com/baldaworks/balda/internal/apps/backoffice/security"
	"github.com/baldaworks/balda/internal/apps/balda/aliascmd"
	"github.com/baldaworks/balda/internal/apps/balda/aliases"
	"github.com/baldaworks/balda/internal/apps/balda/auth"
	"github.com/baldaworks/balda/internal/apps/balda/deliverycmd"
	"github.com/baldaworks/balda/internal/apps/balda/hookbackofficeapp"
	"github.com/baldaworks/balda/internal/apps/balda/hooks"
	"github.com/baldaworks/balda/internal/apps/balda/httpfx"
	"github.com/baldaworks/balda/internal/apps/balda/mcpcmd"
	"github.com/baldaworks/balda/internal/apps/balda/providers"
	"github.com/baldaworks/balda/internal/apps/balda/runtimecatalogcmd"
	"github.com/baldaworks/balda/internal/apps/balda/schedulecmd"
	"github.com/baldaworks/balda/internal/apps/balda/scheduledjobs"
	"github.com/baldaworks/balda/internal/apps/balda/skillcmd"
	"github.com/baldaworks/balda/internal/apps/balda/state"
	"github.com/baldaworks/balda/internal/apps/balda/usercmd"
	"github.com/baldaworks/balda/internal/apps/balda/webhookbackofficeapp"
	"github.com/baldaworks/balda/internal/apps/balda/webhookmanagement"
	"github.com/baldaworks/balda/internal/apps/balda/webhookroutefx"
	"github.com/baldaworks/runtime/v2/agentconfig"
	"github.com/stretchr/testify/require"
)

func TestCoreScheduleRoutes(t *testing.T) {
	provider, cfg := newHTTPAppTestState(t)
	service, err := newSecurityService(provider.Users(), cfg.Server)
	require.NoError(t, err)
	tokens := map[string]string{}
	for _, role := range []usercmd.Role{usercmd.RoleAdministrator, usercmd.RoleOperator} {
		u := bootstrapTestUser(string(role), usercmd.CredentialStateActive, role == usercmd.RoleAdministrator, time.Now().UTC())
		u.Role = role
		createAccessTestUser(t, provider.Users(), u)
		cred, err := service.Login(t.Context(), u.Username, []byte(validPassword))
		require.NoError(t, err)
		tokens[string(role)] = cred.AccessToken
	}
	cfg.Balda.Telegram = TelegramConfig{Enabled: true, FormattingMode: "markdown"}
	cfg.Agent = AgentConfig{ProviderID: "workspace-provider", Model: "workspace-model", GlobalInstruction: "Synthetic instruction."}
	const cron = "0 0 * * *"
	fixture := &schedulesHTTPFixture{items: []schedulecmd.Item{
		{Definition: schedulecmd.Definition{ID: "charlie", Cron: cron}, Enabled: true},
		{Definition: schedulecmd.Definition{ID: "off", Cron: cron}},
		{Definition: schedulecmd.Definition{ID: "alpha", Cron: cron, Alias: "daily-alerts", Content: "private instructions"}, Enabled: true},
		{
			Definition: schedulecmd.Definition{ID: "bravo", Cron: cron, Locator: "telegram:9001:0"},
			Enabled:    true,
			LastRunAt:  time.Date(2026, 12, 3, 8, 0, 0, 0, time.UTC),
		},
		{Definition: schedulecmd.Definition{ID: "deleted", Cron: cron}, Enabled: true, Deleted: true},
	}}
	runtime := Runtime{config: cfg, provider: provider, schedules: fixture}
	api, err := runtime.CoreHandler()
	require.NoError(t, err)
	registry, err := httpfx.NewRegistry("")
	require.NoError(t, err)
	require.NoError(t, registry.AddCore("core", api))
	handler := registry.Handler()
	request := func(path, token string, status int) string {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp := httptest.NewRecorder()
		handler.ServeHTTP(resp, req)
		require.Equal(t, status, resp.Code, path)
		return strings.TrimSpace(resp.Body.String())
	}
	const path = "/api/core/v1/schedules"
	machine, err := runtime.CreateServiceAccount(t.Context(), "schedule-reader", usercmd.RoleAdministrator)
	require.NoError(t, err)
	request(path, machine, 200)
	authority := schedulecmd.Authority{ServiceAccountDigest: serviceTokenDigest(machine)}
	require.NoError(t, provider.ScheduleManagement().CheckAuthority(t.Context(), authority))
	_, err = runtime.CreateServiceAccount(t.Context(), "schedule-reader", usercmd.RoleAdministrator)
	require.Error(t, err)
	operator, err := runtime.CreateServiceAccount(t.Context(), "operator-reader", usercmd.RoleOperator)
	require.NoError(t, err)
	request(path, operator, 403)
	require.NoError(t, runtime.RevokeServiceAccount(t.Context(), "schedule-reader"))
	request(path, machine, 401)
	require.ErrorIs(t, provider.ScheduleManagement().CheckAuthority(t.Context(), authority), schedulecmd.ErrForbidden)

	admin := tokens[string(usercmd.RoleAdministrator)]
	request(path, "", 401)
	request(path, "invalid", 401)
	operatorBrowser := tokens[string(usercmd.RoleOperator)]
	request(path, operatorBrowser, 403)
	const prefix = "/api/core/v1"
	viewer := request(prefix+"/viewer", operatorBrowser, 200)
	require.Contains(t, viewer, `"username":"operator"`)
	require.Contains(t, viewer, `"href":"/agent"`)
	require.NotContains(t, viewer, `"href":"/schedules"`)
	require.Contains(t, request(prefix+"/viewer", admin, 200), `"href":"/schedules"`)
	require.Contains(t, request(prefix+"/overview", operatorBrowser, 200), `"name":"Telegram"`)
	require.Contains(t, request(prefix+"/agent", operatorBrowser, 200), `"model":"workspace-model"`)
	request(prefix+"/agent", "", 401)
	workspaceMachine, err := runtime.CreateServiceAccount(t.Context(), "workspace-machine", usercmd.RoleAdministrator)
	require.NoError(t, err)
	require.Contains(t, request(prefix+"/viewer", workspaceMachine, 200), `"username":"workspace-machine"`)
	require.Contains(t, request(prefix+"/overview", workspaceMachine, 200), `"name":"Telegram"`)
	request(prefix+"/viewer", operator, 403)
	require.JSONEq(t, `{
		"total": 4,
		"items": [
			{"id":"alpha","cron":"0 0 * * *","state":"active","report_to":"daily-alerts"},
			{"id":"bravo","cron":"0 0 * * *","state":"active","report_to":"telegram:9001:0","last_run_at":"2026-12-03T08:00:00Z"},
			{"id":"charlie","cron":"0 0 * * *","state":"active"},
			{"id":"off","cron":"0 0 * * *","state":"disabled"}
		]
	}`, request(path, admin, 200))
	require.JSONEq(t, `{
		"total": 3,
		"items": [{"id":"bravo","cron":"0 0 * * *","state":"active","report_to":"telegram:9001:0","last_run_at":"2026-12-03T08:00:00Z"}]
	}`, request(path+"?state=active&sort=desc&per_page=1&page=2", admin, 200))
	require.JSONEq(t, `{"total":4,"items":[]}`, request(path+"?page=9223372036854775807", admin, 200))
	require.JSONEq(t, `{"id":"off","cron":"0 0 * * *","state":"disabled","definition":{"source":"","version":"0","report_to":"","content":"","keep_session":false}}`, request(path+"/off", admin, 200))
	request(path+"/deleted", admin, 404)
	request(path+"?per_page=0", admin, 400)
	request("/core/v1/schedules", admin, 404)
	post := func(path string, body any, token string, status int) *httptest.ResponseRecorder {
		t.Helper()
		data, err := json.Marshal(body)
		require.NoError(t, err)
		req := httptest.NewRequest(http.MethodPost, "/api/core/v1/auth/"+path, strings.NewReader(string(data)))
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp := httptest.NewRecorder()
		handler.ServeHTTP(resp, req)
		require.Equal(t, status, resp.Code, path)
		require.Equal(t, "no-store", resp.Header().Get("Cache-Control"))
		return resp
	}
	login := coreapi.LoginRequest{Username: string(usercmd.RoleAdministrator), Password: invalidPassword, Browser: "test-browser", Csrf: "test-csrf"}
	post("login", login, "", 401)
	login.Password = validPassword
	var credentials coreapi.SessionCredentials
	require.NoError(t, json.Unmarshal(post("login", login, "", 200).Body.Bytes(), &credentials))
	request(path, credentials.AccessToken, 200)
	refresh := coreapi.RefreshRequest{RefreshToken: credentials.RefreshToken, CsrfToken: credentials.CsrfToken}
	require.NoError(t, json.Unmarshal(post("refresh", refresh, "", 200).Body.Bytes(), &credentials))
	post("logout", nil, credentials.AccessToken, 204)
	request(path, credentials.AccessToken, 401)
	require.NoError(t, service.Logout(t.Context(), admin))
	request(path, admin, 401)
}

func TestCoreScheduleMutations(t *testing.T) {
	provider, cfg := newHTTPAppTestState(t)
	service, err := newSecurityService(provider.Users(), cfg.Server)
	require.NoError(t, err)
	admin := bootstrapTestUser("writer", usercmd.CredentialStateActive, true, time.Now().UTC())
	createAccessTestUser(t, provider.Users(), admin)
	credentials, err := service.Login(t.Context(), admin.Username, []byte(validPassword))
	require.NoError(t, err)

	management := scheduledjobs.NewManagement(provider.ScheduledJobs(), provider.ScheduleManagement(),
		provider.ScheduleRuns(), nil, nil)
	runtime := Runtime{config: cfg, provider: provider, schedules: management}
	api, err := runtime.CoreHandler()
	require.NoError(t, err)
	registry, err := httpfx.NewRegistry("")
	require.NoError(t, err)
	require.NoError(t, registry.AddCore("core", api))
	handler := registry.Handler()

	machine, err := runtime.CreateServiceAccount(t.Context(), "schedule-writer", usercmd.RoleAdministrator)
	require.NoError(t, err)
	operator, err := runtime.CreateServiceAccount(t.Context(), "schedule-operator", usercmd.RoleOperator)
	require.NoError(t, err)
	require.NoError(t, provider.ScheduledJobs().Upsert(t.Context(), state.ScheduledJobRecord{
		JobID: "configured", Source: state.ScheduledJobSourceConfig, Enabled: true, Content: "from config",
		ScheduleSpec: "0 9 * * *", NextRunAt: time.Now().UTC().Add(time.Hour),
	}))

	const path = "/api/core/v1/schedules"
	request := func(method, suffix, token, body string, status int) string {
		t.Helper()
		req := httptest.NewRequest(method, path+suffix, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		require.Equal(t, status, res.Code, "%s %s: %s", method, suffix, res.Body.String())
		return strings.TrimSpace(res.Body.String())
	}

	const create = `{"id":"daily","cron":"0 9 * * *","report_to":"","content":"initial","keep_session":false}`
	const update = `{"expected_version":"1","cron":"0 10 * * *","report_to":"alerts","content":"edited","keep_session":true}`
	request(http.MethodPost, "", "", create, http.StatusUnauthorized)
	request(http.MethodPost, "", operator, create, http.StatusForbidden)
	request(http.MethodPost, "", machine, strings.Replace(create, "0 9 * * *", "bad cron", 1), http.StatusBadRequest)
	request(http.MethodPost, "", machine, create, http.StatusCreated)
	request(http.MethodPost, "", machine, create, http.StatusConflict)
	request(http.MethodPut, "/configured", credentials.AccessToken, update, http.StatusForbidden)
	request(http.MethodPut, "/daily", credentials.AccessToken, update, http.StatusOK)
	request(http.MethodPut, "/daily", machine, update, http.StatusConflict)
	var detail coreapi.Schedule
	require.NoError(t, json.Unmarshal([]byte(request(http.MethodGet, "/daily", machine, "", http.StatusOK)), &detail))
	require.Equal(t, "0 10 * * *", detail.Cron)
	require.Equal(t, coreapi.ScheduleStateActive, detail.State)
	require.Equal(t, coreapi.ScheduleDefinition{
		Source: "managed", Version: "2", ReportTo: "alerts", Content: "edited", KeepSession: true,
	}, detail.Definition.Or(coreapi.ScheduleDefinition{}))
	require.NotContains(t, request(http.MethodGet, "", machine, "", http.StatusOK), "edited")
	request(http.MethodDelete, "/daily?expected_version=1", machine, "", http.StatusConflict)
	request(http.MethodDelete, "/daily?expected_version=2", machine, "", http.StatusNoContent)
	request(http.MethodGet, "/daily", machine, "", http.StatusNotFound)

	// Archived schedules retain their history. Manual request keys identify a single run.
	require.Contains(t, request(http.MethodGet, "?lifecycle=deleted", machine, "", http.StatusOK), "daily")
	require.Contains(t, request(http.MethodGet, "/daily?include_deleted=true", machine, "", http.StatusOK), `"archived":true`)
	request(http.MethodPost, "", machine, strings.Replace(create, "daily", "run-check", 1), http.StatusCreated)
	request(http.MethodPut, "/run-check/selection", machine, `{"expected_version":"1","enabled":false}`, http.StatusOK)
	const run = `{"request_key":"run-test-001","confirm_disabled":false}`
	request(http.MethodPost, "/run-check/runs", operator, run, http.StatusForbidden)
	request(http.MethodPost, "/run-check/runs", machine, run, http.StatusConflict)
	confirmed := strings.Replace(run, "false", "true", 1)
	first := request(http.MethodPost, "/run-check/runs", machine, confirmed, http.StatusOK)
	require.JSONEq(t, first, request(http.MethodPost, "/run-check/runs", machine, confirmed, http.StatusOK))
	second := request(http.MethodPost, "/run-check/runs", machine, strings.Replace(confirmed, "001", "002", 1), http.StatusOK)
	require.NotEqual(t, first, second)
	request(http.MethodGet, "/run-check/runs?before_id=bad", machine, "", http.StatusBadRequest)
	cursor := coreapi.ScheduleRunPage{}
	require.NoError(t, json.Unmarshal([]byte(request(http.MethodGet, "/run-check/runs?per_page=1", machine, "", http.StatusOK)), &cursor))
	require.Len(t, cursor.Items, 1)
	nextPage := url.Values{
		"before_at": {cursor.NextBeforeAt.Or("")}, "before_id": {cursor.NextBeforeID.Or("")}, "per_page": {"1"},
	}
	var next coreapi.ScheduleRunPage
	require.NoError(t, json.Unmarshal([]byte(request(http.MethodGet, "/run-check/runs?"+nextPage.Encode(), machine, "", http.StatusOK)), &next))
	require.Len(t, next.Items, 1)
	require.NotEqual(t, cursor.Items[0].ID, next.Items[0].ID)
	require.Contains(t, request(http.MethodGet, "/run-check/runs/"+next.Items[0].ID, machine, "", http.StatusOK), `"input":"initial"`)
	request(http.MethodGet, "/configured/runs/"+next.Items[0].ID, machine, "", http.StatusNotFound)
	request(http.MethodDelete, "/run-check?expected_version=2", machine, "", http.StatusNoContent)
	require.Contains(t, request(http.MethodGet, "/run-check/runs?per_page=1", machine, "", http.StatusOK), cursor.Items[0].ID)

	page, err := provider.Users().ListAuditEvents(t.Context(), usercmd.PageRequest{Limit: 100})
	require.NoError(t, err)
	writes := 0
	for _, event := range page.Events {
		if event.TargetID == "daily" && event.Source == "core-service-account" {
			require.Equal(t, "service-account:schedule-writer", event.ActorUserID)
			require.Empty(t, event.ActorSessionID)
			writes++
		}
	}
	require.Equal(t, 2, writes)
	require.NoError(t, runtime.RevokeServiceAccount(t.Context(), "schedule-writer"))
	request(http.MethodPost, "", machine, create, http.StatusUnauthorized)

	// A token valid at admission may be revoked before the transaction starts.
	record, found, err := provider.ScheduledJobs().GetByID(t.Context(), "daily")
	require.NoError(t, err)
	require.True(t, found)
	require.True(t, record.Deleted)
	at := time.Now().UTC()
	record.Enabled = true
	record.Deleted = false
	record.DefinitionVersion++
	err = provider.ScheduleManagement().Save(t.Context(), state.ScheduleMutation{
		Kind: state.ScheduleRecreate, ExpectedVersion: record.DefinitionVersion - 1, Record: record,
		Authority: schedulecmd.Authority{ServiceAccountDigest: serviceTokenDigest(machine), At: at},
		Audit: usercmd.AuditEvent{ID: "revoked-recreate", Source: "backoffice", TargetType: usercmd.AuditTargetSchedule,
			TargetID: record.JobID, Action: usercmd.AuditActionScheduleDefinitionChanged,
			Outcome: usercmd.AuditOutcomeSucceeded, OccurredAt: at},
	})
	require.ErrorIs(t, err, schedulecmd.ErrForbidden)
	request(http.MethodGet, "/daily", credentials.AccessToken, "", http.StatusNotFound)
}

func TestCoreAccountPasswordAndSession(t *testing.T) {
	provider, cfg := newHTTPAppTestState(t)
	admin := bootstrapTestUser("administrator", usercmd.CredentialStateActive, true, time.Now().UTC())
	createAccessTestUser(t, provider.Users(), admin)
	temporary := bootstrapTestUser("temporary", usercmd.CredentialStateTemporary, false, time.Now().UTC())
	temporary.Role = usercmd.RoleOperator
	createAccessTestUser(t, provider.Users(), temporary)
	securityService, err := newSecurityService(provider.Users(), cfg.Server)
	require.NoError(t, err)
	restricted, err := securityService.Login(t.Context(), temporary.Username, []byte(validPassword))
	require.NoError(t, err)
	require.Equal(t, usercmd.SessionAssuranceRestricted, restricted.Assurance)
	runtime := Runtime{config: cfg, provider: provider}
	api, err := runtime.CoreHandler()
	require.NoError(t, err)
	registry, err := httpfx.NewRegistry("")
	require.NoError(t, err)
	require.NoError(t, registry.AddCore("core", api))
	handler := registry.Handler()

	request := func(method, path, token string, body any, status int) []byte {
		t.Helper()
		data, err := json.Marshal(body)
		require.NoError(t, err)
		r := httptest.NewRequest(method, "/api/core/v1"+path, strings.NewReader(string(data)))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		require.Equal(t, status, w.Code, "%s %s", method, path)
		return w.Body.Bytes()
	}

	request(http.MethodGet, "/account", restricted.AccessToken, nil, http.StatusForbidden)
	request(http.MethodGet, "/overview", restricted.AccessToken, nil, http.StatusForbidden)
	machine, err := runtime.CreateServiceAccount(t.Context(), "machine", usercmd.RoleAdministrator)
	require.NoError(t, err)
	request(http.MethodGet, "/account", machine, nil, http.StatusForbidden)
	request(http.MethodPut, "/account/password", machine, coreapi.AccountPasswordRequest{
		CurrentPassword: validPassword, NewPassword: validPassword,
	}, http.StatusForbidden)

	const nextPassword = " a new synthetic credential! "
	var credentials coreapi.SessionCredentials
	data := request(http.MethodPut, "/account/password", restricted.AccessToken, coreapi.AccountPasswordRequest{
		CurrentPassword: validPassword, NewPassword: nextPassword,
	}, http.StatusOK)
	require.NoError(t, json.Unmarshal(data, &credentials))
	require.Equal(t, "normal", credentials.Assurance)
	request(http.MethodGet, "/account", restricted.AccessToken, nil, http.StatusUnauthorized)
	_, err = securityService.Login(t.Context(), temporary.Username, []byte(validPassword))
	require.Error(t, err)

	var account coreapi.Account
	require.NoError(t, json.Unmarshal(request(http.MethodGet, "/account", credentials.AccessToken, nil, http.StatusOK), &account))
	require.Equal(t, temporary.Username, account.Username)
	require.False(t, account.Passkey.IsSet())
	require.Len(t, account.Sessions, 1)
	require.True(t, account.Sessions[0].Current)
	revokePath := "/account/sessions/" + url.PathEscape(account.Sessions[0].ID)
	request(http.MethodDelete, revokePath, credentials.AccessToken, coreapi.RevokeAccountSessionRequest{}, http.StatusBadRequest)
	request(http.MethodDelete, revokePath, credentials.AccessToken, coreapi.RevokeAccountSessionRequest{ConfirmCurrent: true}, http.StatusNoContent)
	request(http.MethodGet, "/account", credentials.AccessToken, nil, http.StatusUnauthorized)
}

func TestCoreAccessAdministration(t *testing.T) {
	provider, cfg := newHTTPAppTestState(t)
	cfg.Balda.Telegram.Enabled = true
	securityService, err := newSecurityService(provider.Users(), cfg.Server)
	require.NoError(t, err)
	tokens := map[usercmd.Role]string{}
	for _, role := range []usercmd.Role{usercmd.RoleAdministrator, usercmd.RoleOperator} {
		user := bootstrapTestUser(string(role), usercmd.CredentialStateActive, role == usercmd.RoleAdministrator, time.Now().UTC())
		user.Role = role
		createAccessTestUser(t, provider.Users(), user)
		session, err := securityService.Login(t.Context(), user.Username, []byte(validPassword))
		require.NoError(t, err)
		tokens[role] = session.AccessToken
	}
	invitations, err := auth.NewBindingInvitations(provider.Users().(usercmd.InvitationStore))
	require.NoError(t, err)
	channels := auth.NewBindingChannels([]string{"telegram"})
	integration := usercmd.BindingIntegration{ChannelType: "telegram", Key: "123"}
	require.NoError(t, channels.Register(usercmd.BindingChannel{Integration: integration, BotUsername: "fixture_bot"}))
	runtime := Runtime{config: cfg, provider: provider, invitations: invitations, bindingChannels: channels}
	api, err := runtime.CoreHandler()
	require.NoError(t, err)
	registry, err := httpfx.NewRegistry("")
	require.NoError(t, err)
	require.NoError(t, registry.AddCore("core", api))
	handler := registry.Handler()

	request := func(method, suffix, token string, body any, status int) []byte {
		t.Helper()
		data, err := json.Marshal(body)
		require.NoError(t, err)
		req := httptest.NewRequest(method, "/api/core/v1/access"+suffix, strings.NewReader(string(data)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token)
		resp := httptest.NewRecorder()
		handler.ServeHTTP(resp, req)
		require.Equal(t, status, resp.Code, "%s %s", method, suffix)
		require.Equal(t, "no-store", resp.Header().Get("Cache-Control"))
		return resp.Body.Bytes()
	}

	admin := tokens[usercmd.RoleAdministrator]
	request(http.MethodGet, "/users", tokens[usercmd.RoleOperator], nil, http.StatusForbidden)
	request(http.MethodPut, "/users/administrator", admin, coreapi.UpdateAccessUserRequest{
		Username: "administrator", DisplayName: "administrator", Role: coreapi.AccessRoleOperator,
		Status: coreapi.AccessStatusDisabled, ExpectedVersion: "1",
	}, http.StatusConflict)
	operator, err := securityService.ValidateAccess(t.Context(), tokens[usercmd.RoleOperator])
	require.NoError(t, err)
	sessionPath := "/sessions/" + url.PathEscape(operator.FamilyID)
	request(http.MethodDelete, "/users/administrator"+sessionPath, admin, coreapi.RevokeAccountSessionRequest{}, http.StatusNotFound)
	request(http.MethodDelete, "/users/operator"+sessionPath, admin, coreapi.RevokeAccountSessionRequest{}, http.StatusNoContent)

	client, err := runtime.CreateServiceAccount(t.Context(), "fixture-admin", usercmd.RoleAdministrator)
	require.NoError(t, err)
	request(http.MethodGet, "/users", client, nil, http.StatusOK)
	newUser := coreapi.CreateAccessUserRequest{
		Username: "fixture", DisplayName: "Fixture Person", Role: coreapi.AccessRoleOperator, Status: coreapi.AccessStatusActive,
		TemporaryPassword: validPassword,
	}
	var user coreapi.AccessUser
	require.NoError(t, json.Unmarshal(request(http.MethodPost, "/users", client, newUser, http.StatusCreated), &user))
	request(http.MethodPost, "/users", admin, newUser, http.StatusConflict)
	path := "/users/" + user.ID
	var page coreapi.AccessUserPage
	require.NoError(t, json.Unmarshal(request(http.MethodGet, "/users?q=person&role=operator&sort=desc&per_page=1", admin, nil, http.StatusOK), &page))
	require.Len(t, page.Items, 1)
	require.Equal(t, user.ID, page.Items[0].ID)

	var reveal coreapi.AccessInvitationReveal
	invitePath := path + "/invitations/telegram"
	req := coreapi.IssueAccessInvitationRequest{ExpectedVersion: user.Version}
	require.NoError(t, json.Unmarshal(request(http.MethodPost, invitePath, client, req, http.StatusCreated), &reveal))
	require.NotEmpty(t, reveal.Payload)
	request(http.MethodPost, invitePath, admin, req, http.StatusConflict)
	body := request(http.MethodGet, path, admin, nil, http.StatusOK)
	require.NotContains(t, string(body), reveal.Payload)
	var details coreapi.AccessUserDetails
	require.NoError(t, json.Unmarshal(body, &details))
	require.Len(t, details.Channels, 1)
	require.Len(t, details.Channels[0].Pending, 1)
	// Instance discovery must reflect live changes after CoreHandler is built.
	live := usercmd.BindingIntegration{ChannelType: "telegram", IntegrationID: "999263c9-9b22-410b-b02c-b66159780d50", Key: "999"}
	require.NoError(t, channels.Register(usercmd.BindingChannel{Integration: live, BotUsername: "added_bot"}))
	var refreshed coreapi.AccessUserDetails
	require.NoError(t, json.Unmarshal(request(http.MethodGet, path, admin, nil, http.StatusOK), &refreshed))
	require.Len(t, refreshed.Channels, 2)
	require.Equal(t, live.IntegrationID, refreshed.Channels[1].Channel)
	require.Empty(t, refreshed.Channels[1].Pending)
	request(http.MethodPost, invitePath, admin, req, http.StatusNotFound)
	channels.Unregister(live)

	pending := details.Channels[0].Pending[0]
	cancel := coreapi.CancelAccessInvitationRequest{Version: pending.Version, Confirm: true}
	request(http.MethodDelete, invitePath+"/"+pending.ID, client, cancel, http.StatusNoContent)

	require.NoError(t, json.Unmarshal(request(http.MethodPost, invitePath, client, req, http.StatusCreated), &reveal))
	locator := deliverycmd.Locator{ChannelType: "telegram", AddressKey: "456", SessionID: "456"}
	_, err = invitations.Consume(t.Context(), usercmd.BindingProof{
		Payload: reveal.Payload, Integration: integration, Principal: "456", Direct: true, Locator: locator,
	})
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(request(http.MethodGet, path, admin, nil, http.StatusOK), &details))
	require.Len(t, details.User.Bindings, 1)
	bindingPath := path + "/bindings/" + details.User.Bindings[0].ID
	request(http.MethodDelete, bindingPath, admin, coreapi.RemoveAccessBindingRequest{ExpectedVersion: details.User.Version}, http.StatusBadRequest)
	request(http.MethodDelete, bindingPath, admin, coreapi.RemoveAccessBindingRequest{
		ExpectedVersion: details.User.Version, ConfirmBotImpact: true,
	}, http.StatusNoContent)
	require.NoError(t, json.Unmarshal(request(http.MethodGet, path, admin, nil, http.StatusOK), &details))
	require.Empty(t, details.User.Bindings)
	request(http.MethodPut, path, admin, coreapi.UpdateAccessUserRequest{
		Username: user.Username, DisplayName: "Updated fixture", Role: coreapi.AccessRoleOperator,
		Status: coreapi.AccessStatusActive, ExpectedVersion: user.Version,
	}, http.StatusConflict)
	request(http.MethodPut, path, admin, coreapi.UpdateAccessUserRequest{
		Username: user.Username, DisplayName: "Updated fixture", Role: coreapi.AccessRoleOperator,
		Status: coreapi.AccessStatusActive, ExpectedVersion: details.User.Version,
	}, http.StatusOK)
	require.NoError(t, json.Unmarshal(request(http.MethodGet, path, admin, nil, http.StatusOK), &details))
	request(http.MethodPut, path+"/credential", admin, coreapi.ResetAccessCredentialRequest{
		ExpectedUserVersion: details.User.Version, ExpectedCredentialVersion: details.User.CredentialVersion,
		TemporaryPassword: "local replacement password!", Confirm: true,
	}, http.StatusNoContent)
}

func TestCoreProvidersAdministration(t *testing.T) {
	provider, cfg := newHTTPAppTestState(t)
	u := bootstrapTestUser("administrator", usercmd.CredentialStateActive, true, time.Now().UTC())
	createAccessTestUser(t, provider.Users(), u)
	service, err := newSecurityService(provider.Users(), cfg.Server)
	require.NoError(t, err)
	session, err := service.Login(t.Context(), u.Username, []byte(validPassword))
	require.NoError(t, err)
	protector, err := newProviderProtector(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)))
	require.NoError(t, err)
	operations := providers.New(map[string]agentconfig.Config{
		"configured": {Type: agentconfig.AgentTypeCodexACP, CodexACP: &agentconfig.ACPConfig{
			Model: "configured-model", Env: map[string]string{"FIXTURE_ENV": "fixture-protected-value"},
		}},
	}, provider.ProviderManagement(), protector)
	runtime := Runtime{config: cfg, provider: provider, providers: operations}
	api, err := runtime.CoreHandler()
	require.NoError(t, err)
	registry, err := httpfx.NewRegistry("")
	require.NoError(t, err)
	require.NoError(t, registry.AddCore("core", api))
	handler := registry.Handler()

	req := func(method, suffix string, body any, expected int) []byte {
		t.Helper()
		payload, err := json.Marshal(body)
		require.NoError(t, err)
		r := httptest.NewRequest(method, "/api/core/v1/providers"+suffix, strings.NewReader(string(payload)))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+session.AccessToken)
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, r)
		require.Equal(t, expected, res.Code, "%s %s", method, suffix)
		return res.Body.Bytes()
	}

	var list coreapi.ProviderPage
	require.NoError(t, json.Unmarshal(req(http.MethodGet, "", nil, http.StatusOK), &list))
	require.NotEmpty(t, list.Types)
	input := coreapi.ProviderForm{ID: "hosted", Type: agentconfig.AgentTypeOpenAI, ExpectedVersion: list.Version,
		Model: coreapi.NewOptString("gpt-4o")}
	req(http.MethodPost, "", &input, http.StatusBadRequest)
	input.APIKey.SetTo("synthetic-private-key")
	input.APIKeyAction.SetTo(coreapi.ProviderFormAPIKeyActionReplace)
	req(http.MethodPost, "", &input, http.StatusCreated)
	require.NotContains(t, string(req(http.MethodGet, "", nil, http.StatusOK)), "synthetic-private-key")
	var current coreapi.ProviderEditor
	body := req(http.MethodGet, "/hosted", nil, http.StatusOK)
	require.NotContains(t, string(body), "synthetic-private-key")
	require.NoError(t, json.Unmarshal(body, &current))
	require.True(t, current.HasAPIKey)
	input.APIKey.Reset()
	input.APIKeyAction.SetTo(coreapi.ProviderFormAPIKeyActionKeep)
	req(http.MethodPut, "/hosted", &input, http.StatusConflict)
	input.ExpectedVersion = current.Row.Version
	input.Model.SetTo("gpt-4.1")
	req(http.MethodPut, "/hosted", &input, http.StatusOK)
	body = req(http.MethodGet, "/hosted", nil, http.StatusOK)
	require.NoError(t, json.Unmarshal(body, &current))
	require.True(t, current.HasAPIKey)
	require.Equal(t, "gpt-4.1", current.Settings.Model)
	require.NotContains(t, string(body), "synthetic-private-key")

	req(http.MethodDelete, "/hosted", coreapi.ProviderDeleteRequest{ExpectedVersion: current.Row.Version}, http.StatusBadRequest)
	req(http.MethodPut, "/hosted/selection", coreapi.ProviderSelectRequest{
		ExpectedVersion: current.Row.Version, Confirm: true, Enabled: false,
	}, http.StatusNoContent)
	require.NoError(t, json.Unmarshal(req(http.MethodGet, "/hosted", nil, http.StatusOK), &current))
	require.False(t, current.Row.Enabled)
	req(http.MethodDelete, "/hosted", coreapi.ProviderDeleteRequest{ExpectedVersion: current.Row.Version, Confirm: true}, http.StatusNoContent)
	require.Contains(t, string(req(http.MethodGet, "?lifecycle=deleted&q=hosted", nil, http.StatusOK)), `"deleted":true`)
	body = req(http.MethodGet, "/configured", nil, http.StatusOK)
	require.Contains(t, string(body), "FIXTURE_ENV")
	require.NotContains(t, string(body), "fixture-protected-value")
	req(http.MethodPut, "/configured", &input, http.StatusForbidden)

	require.NoError(t, json.Unmarshal(req(http.MethodGet, "", nil, http.StatusOK), &list))
	ds := coreapi.ProviderForm{ID: "ds", Type: agentconfig.AgentTypeDeepSeek, ExpectedVersion: list.Version,
		Model: coreapi.NewOptString("deepseek-v4-pro"), Timeout: coreapi.NewOptString("180s"), ReasoningEffort: coreapi.NewOptString("none")}
	req(http.MethodPost, "", &ds, http.StatusBadRequest)
	ds.APIKey.SetTo("synthetic-deepseek-key")
	ds.APIKeyAction.SetTo(coreapi.ProviderFormAPIKeyActionReplace)
	req(http.MethodPost, "", &ds, http.StatusCreated)
	var editor coreapi.ProviderEditor
	body = req(http.MethodGet, "/ds", nil, http.StatusOK)
	require.NotContains(t, string(body), "synthetic-deepseek-key")
	require.NoError(t, json.Unmarshal(body, &editor))
	require.True(t, editor.HasAPIKey)
	require.True(t, editor.Driver.ShowTimeout)
	require.True(t, editor.Driver.ShowReasoning)
	require.Equal(t, "180s", editor.Settings.Timeout)
	require.Equal(t, "none", editor.Settings.ReasoningEffort)
	require.Equal(t, "deepseek-v4-pro", editor.Settings.Model)
}

func TestCoreAliasesAdministration(t *testing.T) {
	provider, cfg := newHTTPAppTestState(t)
	service, err := newSecurityService(provider.Users(), cfg.Server)
	require.NoError(t, err)
	tokens := map[usercmd.Role]string{}
	for _, role := range []usercmd.Role{usercmd.RoleAdministrator, usercmd.RoleOperator} {
		user := bootstrapTestUser(string(role), usercmd.CredentialStateActive, role == usercmd.RoleAdministrator, time.Now().UTC())
		user.Role = role
		createAccessTestUser(t, provider.Users(), user)
		session, err := service.Login(t.Context(), user.Username, []byte(validPassword))
		require.NoError(t, err)
		tokens[role] = session.AccessToken
	}
	runtime := Runtime{config: cfg, provider: provider, aliases: aliases.New(provider.Aliases())}
	api, err := runtime.CoreHandler()
	require.NoError(t, err)
	registry, err := httpfx.NewRegistry("")
	require.NoError(t, err)
	require.NoError(t, registry.AddCore("core", api))
	handler := registry.Handler()

	request := func(method, suffix, body, token string, status int) []byte {
		t.Helper()
		r := httptest.NewRequest(method, "/api/core/v1/aliases"+suffix, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		require.Equal(t, status, w.Code, "%s %s", method, suffix)
		return w.Body.Bytes()
	}
	admin := tokens[usercmd.RoleAdministrator]
	operator := tokens[usercmd.RoleOperator]
	machine, err := runtime.CreateServiceAccount(t.Context(), "alias-service", usercmd.RoleAdministrator)
	require.NoError(t, err)
	request(http.MethodGet, "", "", "", http.StatusUnauthorized)
	request(http.MethodGet, "", "", operator, http.StatusForbidden)
	request(http.MethodGet, "", "", machine, http.StatusOK)
	request(http.MethodPost, "", `{"name":"hello","locator_ref":"bad"}`, admin, http.StatusBadRequest)
	for _, name := range []string{"fixture-a", "fixture-b", "different"} {
		request(http.MethodPost, "", `{"name":"`+name+`","locator_ref":"telegram:-1003953132277:0"}`, admin, http.StatusCreated)
	}
	var page coreapi.AliasPage
	require.NoError(t, json.Unmarshal(request(http.MethodGet, "?q=FIXTURE&sort=desc&per_page=1&page=2", "", admin, http.StatusOK), &page))
	require.Equal(t, 2, page.Total)
	require.Equal(t, []coreapi.Alias{{Name: "fixture-a", LocatorRef: "telegram:-1003953132277:0", Version: "1"}}, page.Items)
	const retarget = `{"expected_version":"1","locator_ref":"telegram:-1003953132278:0"}`
	request(http.MethodPut, "/fixture-a", retarget, operator, http.StatusForbidden)
	request(http.MethodPut, "/fixture-a", retarget, machine, http.StatusOK)
	request(http.MethodPut, "/fixture-a", retarget, admin, http.StatusConflict)
	require.JSONEq(t, `{"name":"fixture-a","locator_ref":"telegram:-1003953132278:0","version":"2"}`,
		string(request(http.MethodGet, "/fixture-a", "", admin, http.StatusOK)))
	request(http.MethodDelete, "/fixture-a", `{"expected_version":"2","confirm":false}`, admin, http.StatusBadRequest)
	request(http.MethodDelete, "/fixture-a", `{"expected_version":"1","confirm":true}`, admin, http.StatusConflict)
	request(http.MethodDelete, "/fixture-a", `{"expected_version":"2","confirm":true}`, machine, http.StatusNoContent)
	request(http.MethodGet, "/fixture-a", "", admin, http.StatusNotFound)

	req := httptest.NewRequest(http.MethodGet, "/api/core/v1/audit", nil)
	req.Header.Set("Authorization", "Bearer "+machine)
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	require.Equal(t, http.StatusOK, res.Code)
	require.Contains(t, res.Body.String(), `"actor_service_account":"alias-service"`)
	require.NotContains(t, res.Body.String(), machine)

	require.NoError(t, runtime.RevokeServiceAccount(t.Context(), "alias-service"))
	request(http.MethodGet, "", "", machine, http.StatusUnauthorized)
	require.ErrorIs(t, provider.Aliases().CheckAuthority(t.Context(), aliascmd.Authority{
		UserID: usercmd.ServiceAccountActorID("alias-service"), ServiceAccountDigest: serviceTokenDigest(machine), At: time.Now().UTC(),
	}), aliascmd.ErrForbidden)
}

func TestCoreHooksAdministration(t *testing.T) {
	provider, cfg := newHTTPAppTestState(t)
	service, err := newSecurityService(provider.Users(), cfg.Server)
	require.NoError(t, err)
	tokens := map[usercmd.Role]string{}
	for _, role := range []usercmd.Role{usercmd.RoleAdministrator, usercmd.RoleOperator} {
		user := bootstrapTestUser(string(role), usercmd.CredentialStateActive, role == usercmd.RoleAdministrator, time.Now().UTC())
		user.Role = role
		createAccessTestUser(t, provider.Users(), user)
		session, err := service.Login(t.Context(), user.Username, []byte(validPassword))
		require.NoError(t, err)
		tokens[role] = session.AccessToken
	}
	operations := hookbackofficeapp.New(hooks.NewManagement(provider.HookManagement()))
	runtime := Runtime{config: cfg, provider: provider, hooks: operations}
	api, err := runtime.CoreHandler()
	require.NoError(t, err)
	registry, err := httpfx.NewRegistry("")
	require.NoError(t, err)
	require.NoError(t, registry.AddCore("core", api))
	handler := registry.Handler()
	request := func(method, suffix, token string, body any, status int) []byte {
		t.Helper()
		data, err := json.Marshal(body)
		require.NoError(t, err)
		r := httptest.NewRequest(method, "/api/core/v1/hooks"+suffix, bytes.NewReader(data))
		r.Header.Set("Content-Type", "application/json")
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		require.Equal(t, status, w.Code, "%s %s", method, suffix)
		return w.Body.Bytes()
	}
	admin := tokens[usercmd.RoleAdministrator]
	operator := tokens[usercmd.RoleOperator]
	request(http.MethodGet, "", "", nil, http.StatusUnauthorized)
	request(http.MethodGet, "", operator, nil, http.StatusForbidden)
	input := coreapi.HookForm{Name: "fixture", Event: coreapi.HookEventPreToolUse, Enabled: true,
		Command: "fixture-command", Args: []string{"fixture argument"}, ExpectedVersion: "0"}
	request(http.MethodPost, "", operator, &input, http.StatusForbidden)
	request(http.MethodPost, "", admin, &input, http.StatusUnprocessableEntity)
	input.Event = coreapi.HookEventUserPromptSubmit
	input.Matcher = "["
	request(http.MethodPost, "", admin, &input, http.StatusBadRequest)
	input.Matcher = "^fixture$"
	request(http.MethodPost, "", admin, &input, http.StatusCreated)
	request(http.MethodPost, "", admin, &input, http.StatusConflict)
	require.NotContains(t, string(request(http.MethodGet, "?state=enabled", admin, nil, http.StatusOK)), "fixture argument")
	var page coreapi.HookPage
	require.NoError(t, json.Unmarshal(request(http.MethodGet, "?q=fixture&state=enabled", admin, nil, http.StatusOK), &page))
	require.Len(t, page.Items, 1)
	require.True(t, page.Items[0].Enabled)
	require.Equal(t, coreapi.HookVersion("1"), page.Metadata.Version)
	input.ExpectedVersion = page.Metadata.Version
	input.Enabled = false
	request(http.MethodPut, "/fixture", admin, &input, http.StatusNoContent)
	request(http.MethodPut, "/fixture", admin, &input, http.StatusConflict)
	var editor coreapi.HookEditor
	require.NoError(t, json.Unmarshal(request(http.MethodGet, "/fixture", admin, nil, http.StatusOK), &editor))
	require.False(t, editor.Definition.Enabled)
	require.Equal(t, []string{"fixture argument"}, editor.Definition.Args)
	require.Equal(t, coreapi.HookVersion("2"), editor.Metadata.Version)
	request(http.MethodDelete, "/fixture", admin, &coreapi.HookDeleteRequest{ExpectedVersion: "2"}, http.StatusBadRequest)
	request(http.MethodDelete, "/fixture", admin, &coreapi.HookDeleteRequest{ExpectedVersion: "2", Confirm: true}, http.StatusNoContent)
	request(http.MethodGet, "/fixture", admin, nil, http.StatusNotFound)
}

type committedMCPFixture struct{ mcpHTTPFixture }

func (f *committedMCPFixture) Create(context.Context, mcpcmd.CreateDefinition) (mcpcmd.Item, error) {
	return f.items[0], mcpcmd.ErrUnavailable
}

func TestCoreMCPCommittedChangeRecovery(t *testing.T) {
	provider, cfg := newHTTPAppTestState(t)
	user := bootstrapTestUser("administrator", usercmd.CredentialStateActive, true, time.Now().UTC())
	createAccessTestUser(t, provider.Users(), user)
	service, err := newSecurityService(provider.Users(), cfg.Server)
	require.NoError(t, err)
	session, err := service.Login(t.Context(), user.Username, []byte(validPassword))
	require.NoError(t, err)
	fixture := &committedMCPFixture{mcpHTTPFixture: mcpHTTPFixture{items: []mcpcmd.Item{
		{Connection: mcpcmd.Connection{ID: "saved", Source: mcpcmd.SourceManaged}},
	}}}
	runtime := Runtime{config: cfg, provider: provider, mcp: fixture}
	api, err := runtime.CoreHandler()
	require.NoError(t, err)
	registry, err := httpfx.NewRegistry("")
	require.NoError(t, err)
	require.NoError(t, registry.AddCore("core", api))
	input := coreapi.MCPConnectionForm{
		PublicID: "example", ExpectedVersion: "0", Transport: coreapi.MCPTransportStdio, Command: "fixture",
		TargetsAll: true, Providers: []string{}, Env: []coreapi.MCPValueEdit{}, Headers: []coreapi.MCPValueEdit{},
	}
	body, err := json.Marshal(&input)
	require.NoError(t, err)
	r := httptest.NewRequest(http.MethodPost, "/api/core/v1/mcp/connections", bytes.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer "+session.AccessToken)
	w := httptest.NewRecorder()
	registry.Handler().ServeHTTP(w, r)
	require.Equal(t, http.StatusAccepted, w.Code)
	require.JSONEq(t, `{"id":"saved"}`, w.Body.String())
	require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
}

func TestCoreMCPAuthorizationHandoff(t *testing.T) {
	now := time.Now()
	query := url.Values{
		"state":        {"fixture-state"},
		"redirect_uri": {"https://backoffice.example/backoffice/mcp/oauth/callback"},
	}
	started := mcpcmd.BrowserAuthorization{
		ID: "attempt", ConnectionID: "connection", ExpiresAt: now.Add(10 * time.Minute),
		AuthorizationURL: "https://issuer.example/authorize?" + query.Encode(),
	}
	principal := mcpPrincipal{Principal: security.Principal{AccessExpiresAt: now.Add(2 * time.Minute)}, AccessToken: "fixture-access"}
	var handoffs mcpBrowserHandoffs
	result, err := handoffs.begin(started, principal)
	require.NoError(t, err)
	require.Equal(t, principal.Principal.AccessExpiresAt, result.ExpiresAt)
	browser, ok := result.Browser.Get()
	require.True(t, ok)
	require.Equal(t, "/backoffice/mcp/oauth/callback", browser.CallbackPath)
	require.True(t, browser.CallbackSecure)
	require.NotContains(t, browser.CallbackTicket, principal.AccessToken)

	entry, matched := handoffs.take("legacy-state", browser.CallbackTicket, true)
	require.False(t, matched)
	require.Empty(t, entry.access)
	entry, matched = handoffs.take("fixture-state", "ordinary-browser-cookie", true)
	require.True(t, matched)
	require.Empty(t, entry.access)
	entry, matched = handoffs.take("fixture-state", browser.CallbackTicket, false)
	require.True(t, matched)
	require.Empty(t, entry.access)
	entry, matched = handoffs.take("fixture-state", browser.CallbackTicket, true)
	require.True(t, matched)
	require.Equal(t, principal.AccessToken, entry.access)
	entry, matched = handoffs.take("fixture-state", browser.CallbackTicket, true)
	require.True(t, matched)
	require.Empty(t, entry.access)

	result, err = handoffs.begin(started, principal)
	require.NoError(t, err)
	browser, _ = result.Browser.Get()
	key := sha256.Sum256([]byte("fixture-state"))
	entry = handoffs.entries[key]
	entry.expiresAt = now.Add(-time.Second)
	handoffs.entries[key] = entry
	entry, matched = handoffs.take("fixture-state", browser.CallbackTicket, true)
	require.True(t, matched)
	require.Empty(t, entry.access)

	var restarted mcpBrowserHandoffs
	entry, matched = restarted.take("fixture-state", browser.CallbackTicket, true)
	require.True(t, matched)
	require.Empty(t, entry.access)
}

func TestCoreWebhookSecretWriteOnly(t *testing.T) {
	provider, cfg := newHTTPAppTestState(t)
	base, public := "/public", "https://fixture.example"
	cfg.Server.WebhookURLBasePath, cfg.Server.WebhookPublicOrigin = &base, &public
	admin := bootstrapTestUser("administrator", usercmd.CredentialStateActive, true, time.Now().UTC())
	createAccessTestUser(t, provider.Users(), admin)
	service, err := newSecurityService(provider.Users(), cfg.Server)
	require.NoError(t, err)
	session, err := service.Login(t.Context(), admin.Username, []byte(validPassword))
	require.NoError(t, err)
	manager := webhookmanagement.New(webhookroutefx.NewStore(provider))
	operations := webhookbackofficeapp.New(manager, nil, provider.WebhookAdmissions())
	runtime := Runtime{config: cfg, provider: provider, webhooks: operations}
	api, err := runtime.CoreHandler()
	require.NoError(t, err)
	registry, err := httpfx.NewRegistry("")
	require.NoError(t, err)
	require.NoError(t, registry.AddCore("core", api))
	handler := registry.Handler()

	request := func(method, path string, body any, status int) []byte {
		t.Helper()
		data, err := json.Marshal(body)
		require.NoError(t, err)
		r := httptest.NewRequest(method, "/api/core/v1/webhooks"+path, bytes.NewReader(data))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+session.AccessToken)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		require.Equal(t, status, w.Code)
		require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
		return w.Body.Bytes()
	}
	input := coreapi.WebhookForm{Name: "fixtures", ExpectedVersion: "0", PromptTemplate: "{{.RawBody}}",
		DedupeSource: coreapi.WebhookDedupeSourceRequestID}
	var created, rotated coreapi.WebhookSecret
	require.NoError(t, json.Unmarshal(request(http.MethodPost, "", &input, http.StatusCreated), &created))
	require.NotEmpty(t, created.Secret)
	require.Equal(t, "https://fixture.example/public/webhooks/fixtures", created.URL)
	require.NotContains(t, string(request(http.MethodGet, "", nil, http.StatusOK)), created.Secret)
	var editor coreapi.WebhookEditor
	detail := request(http.MethodGet, "/fixtures", nil, http.StatusOK)
	require.NotContains(t, string(detail), created.Secret)
	require.NoError(t, json.Unmarshal(detail, &editor))
	change := coreapi.WebhookChange{ExpectedVersion: editor.Row.Version, Confirm: false}
	request(http.MethodPost, "/fixtures/rotate", &change, http.StatusBadRequest)
	change.Confirm = true
	require.NoError(t, json.Unmarshal(request(http.MethodPost, "/fixtures/rotate", &change, http.StatusOK), &rotated))
	require.NotEmpty(t, rotated.Secret)
	require.NotEqual(t, created.Secret, rotated.Secret)
	request(http.MethodPost, "/fixtures/rotate", &change, http.StatusConflict)
	require.NotContains(t, string(request(http.MethodGet, "/fixtures", nil, http.StatusOK)), rotated.Secret)
}

func TestCoreSkillOutcomePreservesAcceptedPending(t *testing.T) {
	outcome := skillcmd.Outcome{Accepted: true, Pending: true, Entry: &skillcmd.Entry{
		Ownership: skillcmd.OwnershipManaged,
		ID: runtimecatalogcmd.ContributionID{
			Source: runtimecatalogcmd.SourceID{Kind: runtimecatalogcmd.SourceKindUserSkill, Name: "fixture"},
		},
	}}
	result, err := coreSkillOutcome(outcome, skillcmd.ErrUnavailable)
	require.NoError(t, err)
	require.Equal(t, &coreapi.SkillOutcome{Path: "/skills/managed/fixture", Pending: true}, result)

	result, err = coreSkillOutcome(skillcmd.Outcome{}, skillcmd.ErrUnavailable)
	require.ErrorIs(t, err, skillcmd.ErrUnavailable)
	require.Nil(t, result)
}
