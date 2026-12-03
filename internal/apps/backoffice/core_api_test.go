package backoffice

import (
	"encoding/json"
	coreapi "github.com/baldaworks/balda/api/core/gen"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/baldaworks/balda/internal/apps/balda/httpfx"
	"github.com/baldaworks/balda/internal/apps/balda/schedulecmd"
	"github.com/baldaworks/balda/internal/apps/balda/usercmd"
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
	fixture := &schedulesHTTPFixture{}
	for _, id := range []string{"charlie", "off", "alpha", "bravo", "deleted"} {
		fixture.items = append(fixture.items, schedulecmd.Item{Definition: schedulecmd.Definition{ID: id, Cron: "0 0 * * *"}, Enabled: id != "off", Deleted: id == "deleted"})
	}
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
	request(path, tokens[string(usercmd.RoleOperator)], 403)
	require.JSONEq(t, `{"total":3,"items":[{"id":"bravo","cron":"0 0 * * *","state":"active"}]}`, request(path+"?state=active&sort=desc&per_page=1&page=2", admin, 200))
	require.JSONEq(t, `{"total":4,"items":[]}`, request(path+"?page=9223372036854775807", admin, 200))
	require.JSONEq(t, `{"id":"off","cron":"0 0 * * *","state":"disabled"}`, request(path+"/off", admin, 200))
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
