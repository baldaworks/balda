//go:build integration

package backoffice

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/httpfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/providers"
	"github.com/baldaworks/balda/core/internal/apps/balda/secrets"
	"github.com/baldaworks/balda/core/internal/apps/balda/sshconnections"
	"github.com/baldaworks/balda/core/internal/apps/balda/state"
	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/ssh"
)

const sshSecretMarker = "private-key-fixture-marker"

type sshTestTransport struct {
	sshconnections.Transport
	calls atomic.Int32
	err   error
}

func (s *sshTestTransport) Check(ctx context.Context, _ sshconnections.Connection, signer ssh.Signer) error {
	s.calls.Add(1)
	if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > 10*time.Second || signer == nil {
		return errors.New("unbounded or unauthenticated check")
	}
	return s.err
}

type sshAPI struct {
	t               *testing.T
	admin, operator string
	handler         http.Handler
	runtime         *Runtime
	service         *sshconnections.Service
	provider        state.Provider
	transport       *sshTestTransport
	key             string
}

func newSSHAPI(t *testing.T) *sshAPI {
	t.Helper()
	db, cfg := newHTTPAppTestState(t)
	auth, err := newSecurityService(db.Users(), cfg.Server)
	require.NoError(t, err)
	token := func(role usercmd.Role) string {
		u := bootstrapTestUser(string(role), usercmd.CredentialStateActive, role == usercmd.RoleAdministrator, time.Now().UTC())
		u.Role = role
		createAccessTestUser(t, db.Users(), u)
		cred, err := auth.Login(t.Context(), u.Username, []byte(validPassword))
		require.NoError(t, err)
		return cred.AccessToken
	}
	api := &sshAPI{t: t, admin: token(usercmd.RoleAdministrator), operator: token(usercmd.RoleOperator), provider: db, transport: &sshTestTransport{}}
	encoded := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32))
	root, err := secrets.NewRoot(encoded)
	require.NoError(t, err)
	protector, err := root.Protector(secrets.ScopeSSHConnectionKey)
	require.NoError(t, err)
	api.service = sshconnections.NewService(db.SSHConnections(), protector, api.transport)
	api.runtime, err = NewRuntime(cfg, db)
	require.NoError(t, err)
	providerProtector, err := newProviderProtector(encoded)
	require.NoError(t, err)
	service := providers.New(nil, db.ProviderManagement(), providerProtector)
	require.NoError(t, api.runtime.ConfigureProvidersOperations(service))
	probes := providers.NewProbes(service, api.service, t.TempDir())
	t.Cleanup(probes.Close)
	api.runtime.ConfigureProviderProbes(probes)
	require.NoError(t, api.runtime.ConfigureSSHConnections(api.service))
	require.NoError(t, api.runtime.ConfigureProviderInspector(sshProviderInspector{t: t}))
	handler, err := api.runtime.CoreHandler()
	require.NoError(t, err)
	registry, err := httpfx.NewRegistry("")
	require.NoError(t, err)
	require.NoError(t, registry.AddCore("core", handler))
	api.handler = registry.Handler()
	key, err := ssh.MarshalPrivateKey(ed25519.NewKeyFromSeed(bytes.Repeat([]byte{1}, 32)), sshSecretMarker)
	require.NoError(t, err)
	api.key = string(pem.EncodeToMemory(key))
	return api
}

func (a *sshAPI) request(token, method, path string, body any, status int) []byte {
	t := a.t
	t.Helper()
	payload, err := json.Marshal(body)
	require.NoError(t, err)
	req := httptest.NewRequest(method, "/api/core/v1/"+strings.TrimPrefix(path, "/"), bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res := httptest.NewRecorder()
	a.handler.ServeHTTP(res, req)
	data := res.Body.Bytes()
	if strings.Contains(path, "probes") {
		require.Equal(t, "no-store", res.Header().Get("Cache-Control"))
	}
	if bytes.Contains(data, []byte(sshSecretMarker)) || bytes.Contains(data, []byte("PRIVATE KEY")) || bytes.Contains(data, []byte(strings.Split(a.key, "\n")[1])) {
		t.Fatal("SSH key exposed by Core")
	}
	require.Equal(t, status, res.Code, "%s %s", method, path)
	return data
}

func (a *sshAPI) form(name string) map[string]any {
	return map[string]any{"name": name, "host": "ssh.example.org", "port": 22, "user": "agent", "fingerprint": "SHA256:" + base64.RawStdEncoding.EncodeToString(bytes.Repeat([]byte{8}, 32)), "private_key": a.key}
}

func (a *sshAPI) create(name string) string {
	a.t.Helper()
	var result struct{ ID string }
	require.NoError(a.t, json.Unmarshal(a.request(a.admin, http.MethodPost, "ssh-connections", a.form(name), 200), &result))
	require.NotEmpty(a.t, result.ID)
	return result.ID
}

func TestCoreSSHConnectionCRUD(t *testing.T) {
	api := newSSHAPI(t)
	id := api.create("Test connection")
	path := "ssh-connections/" + id
	fields := api.form("Test connection")
	delete(fields, "private_key")
	fields["id"], fields["has_private_key"], fields["version"], fields["provider_ids"] = id, true, "1", []string{}
	fields["in_use"] = false
	want, err := json.Marshal(fields)
	require.NoError(t, err)
	require.JSONEq(t, string(want), string(api.request(api.admin, http.MethodGet, path, nil, 200)))

	before, err := api.provider.SSHConnections().Get(t.Context(), id)
	require.NoError(t, err)
	update := map[string]any{"expected_version": "1", "name": "Updated", "private_key": ""}
	result := api.request(api.admin, http.MethodPut, path, update, 200)
	require.JSONEq(t, `{"id":"`+id+`","version":"2"}`, string(result))
	after, err := api.provider.SSHConnections().Get(t.Context(), id)
	require.NoError(t, err)
	require.Equal(t, "Updated", after.Name)
	require.Equal(t, before.Ciphertext, after.Ciphertext)
	conflict := api.request(api.admin, http.MethodPut, path, update, 409)
	require.JSONEq(t, `{"code":"version_conflict","field":"expected_version"}`, string(conflict))
	api.request(api.admin, http.MethodDelete, path, map[string]any{"expected_version": "1", "confirm": true}, 409)
	api.request(api.admin, http.MethodPost, path+"/check", map[string]any{"expected_version": "1"}, 409)
	update["expected_version"], update["private_key"] = "2", api.key
	api.request(api.admin, http.MethodPut, path, update, 200)
	rotated, err := api.provider.SSHConnections().Get(t.Context(), id)
	require.NoError(t, err)
	require.NotEqual(t, after.Ciphertext, rotated.Ciphertext)
	require.NoError(t, api.service.ValidateCredentials(t.Context()))

	api.request(api.admin, http.MethodDelete, path, map[string]any{"expected_version": "3", "confirm": false}, 422)
	api.request(api.admin, http.MethodDelete, path, map[string]any{"expected_version": "3", "confirm": true}, 204)
	api.request(api.admin, http.MethodGet, path, nil, 404)
	api.request(api.admin, http.MethodPost, path+"/check", map[string]any{"expected_version": "3"}, 404)
	events := api.request(api.admin, http.MethodGet, "audit?action=ssh.connection.changed&target=ssh_connection", nil, 200)
	require.Equal(t, 4, bytes.Count(events, []byte(id)))
	require.NotContains(t, string(events), "ssh.example.org")
	require.Contains(t, string(events), "Changed SSH connection")
	require.Zero(t, api.transport.calls.Load())
}

func TestCoreSSHConnectionInventory(t *testing.T) {
	api := newSSHAPI(t)
	api.create("beta")
	api.create("Alpha")
	api.create("Zebra")
	for _, tc := range []struct {
		query, name string
		total       int
	}{
		{"?per_page=1", "Alpha", 3},
		{"?sort=desc&per_page=1", "Zebra", 3},
		{"?per_page=1&page=2", "beta", 3},
		{"?q=ALP", "Alpha", 1},
		{"?q=SSH.EXAMPLE&per_page=1", "Alpha", 3},
		{"?q=agent&per_page=1", "Alpha", 3},
	} {
		var result struct {
			Items []struct{ Name string }
			Total int
		}
		data := api.request(api.admin, http.MethodGet, "ssh-connections"+tc.query, nil, 200)
		require.NoError(t, json.Unmarshal(data, &result))
		require.Equal(t, tc.total, result.Total)
		require.Len(t, result.Items, 1)
		require.Equal(t, tc.name, result.Items[0].Name)
	}
	empty := api.request(api.admin, http.MethodGet, "ssh-connections?page=9223372036854775807&per_page=100", nil, 200)
	require.JSONEq(t, `{"items":[],"total":3}`, string(empty))
	api.request(api.admin, http.MethodGet, "ssh-connections?per_page=0", nil, 400)
	api.request(api.admin, http.MethodGet, "ssh-connections?page=0", nil, 400)
	require.Zero(t, api.transport.calls.Load())
}

func TestCoreSSHConnectionValidation(t *testing.T) {
	api := newSSHAPI(t)
	for _, tc := range []struct {
		field string
		value any
	}{
		{"name", " "}, {"host", "user@host"}, {"user", " "}, {"port", 0}, {"port", 65536},
		{"fingerprint", ""}, {"private_key", sshSecretMarker},
	} {
		form := api.form("Test")
		form[tc.field] = tc.value
		result := api.request(api.admin, http.MethodPost, "ssh-connections", form, 422)
		require.JSONEq(t, `{"code":"invalid","field":"`+tc.field+`"}`, string(result))
	}
	id := api.create("Test")
	path := "ssh-connections/" + id
	api.request(api.admin, http.MethodPut, path, map[string]any{"name": "Moved", "expected_version": "1", "host": "other.example.org"}, 400)
	api.request(api.admin, http.MethodPost, path+"/check", map[string]any{"expected_version": "1", "private_key": api.key}, 400)
	api.request(api.admin, http.MethodPost, path+"/check", map[string]any{}, 400)
	for _, version := range []string{"", "0", "01", "-1", "+1", "1.2", "9223372036854775808"} {
		data := api.request(api.admin, http.MethodPost, path+"/check", map[string]any{"expected_version": version}, 422)
		require.JSONEq(t, `{"code":"invalid","field":"expected_version"}`, string(data))
	}
	require.Zero(t, api.transport.calls.Load())
}

func TestCoreDefaultProvider(t *testing.T) {
	api := newSSHAPI(t)
	const path = "default-provider"
	body := map[string]any{"provider_id": "default", "expected_version": "0"}
	api.request("", http.MethodPut, path, body, 401)
	api.request(api.operator, http.MethodPut, path, body, 403)
	api.request(api.admin, http.MethodPut, path, body, 422)
	for _, value := range []any{nil, ""} {
		api.request(api.admin, http.MethodPut, path, map[string]any{"provider_id": value, "expected_version": "0"}, 400)
	}
	api.request(api.admin, http.MethodPut, path, map[string]any{"expected_version": "0"}, 400)
	conn := api.create("shared")
	for i, name := range []string{"first", "default"} {
		api.request(api.admin, http.MethodPost, "providers", map[string]any{"id": name, "type": "codex_acp", "expected_version": []string{"0", "1"}[i], "ssh_connection_id": conn}, 201)
	}
	api.request(api.admin, http.MethodPut, path, body, 409)
	body["expected_version"] = "2"
	require.JSONEq(t, `{"provider_id":"default","version":"3"}`, string(api.request(api.admin, http.MethodPut, path, body, 200)))
	for _, route := range []string{"providers?q=first", "providers/default"} {
		var result struct {
			ID string `json:"default_provider_id"`
		}
		require.NoError(t, json.Unmarshal(api.request(api.admin, http.MethodGet, route, nil, 200), &result))
		require.Equal(t, "default", result.ID)
	}
	require.Zero(t, api.transport.calls.Load())
}

func TestCoreSSHConnectionInUse(t *testing.T) {
	api := newSSHAPI(t)
	id := api.create("shared")
	path := "ssh-connections/" + id
	version := func() string {
		t.Helper()
		var page struct{ Version string }
		require.NoError(t, json.Unmarshal(api.request(api.admin, http.MethodGet, "providers", nil, 200), &page))
		return page.Version
	}
	// The first provider is the default. Keep it enabled throughout the test.
	for _, name := range []string{"pinned", "other"} {
		api.request(api.admin, http.MethodPost, "providers", map[string]any{
			"id": name, "type": "codex_acp", "expected_version": version(), "ssh_connection_id": id,
		}, 201)
	}
	// Keep a live binding to an older revision while the provider moves to another host.
	svc := providers.New(nil, api.provider.ProviderManagement(), nil)
	current, err := svc.CompileCurrent(t.Context(), "pinned")
	require.NoError(t, err)
	raw, err := json.Marshal(current.Binding)
	require.NoError(t, err)
	const sessionID = "ssh-pinned"
	require.NoError(t, api.provider.Sessions().Upsert(t.Context(), state.SessionRecord{
		SessionID: sessionID, UserID: "user", ChannelType: state.ChannelTypeTelegram,
		AddressKey: "42:0", AddressJSON: "{}", RuntimeSnapshotID: "snapshot", ProviderBindingJSON: string(raw),
		Status: state.SessionStatusActive,
	}))
	api.request(api.admin, http.MethodPut, "providers/pinned", map[string]any{
		"id": "pinned", "type": "codex_acp", "expected_version": version(), "ssh_connection_id": api.create("replacement"),
	}, 200)
	api.request(api.admin, http.MethodPut, "providers/other/selection", map[string]any{
		"expected_version": version(), "enabled": false, "confirm": true,
	}, 204)
	remove := func() string {
		t.Helper()
		return string(api.request(api.admin, http.MethodDelete, path, map[string]any{"expected_version": "1", "confirm": true}, 409))
	}
	data := api.request(api.admin, http.MethodGet, "ssh-connections", nil, 200)
	var page struct {
		Items []struct {
			ID        string
			InUse     bool     `json:"in_use"`
			Providers []string `json:"provider_ids"`
		}
	}
	require.NoError(t, json.Unmarshal(data, &page))
	require.Len(t, page.Items, 2)
	for _, row := range page.Items {
		require.True(t, row.InUse)
		if row.ID == id {
			require.Equal(t, []string{"other", "pinned"}, row.Providers)
		} else {
			require.Equal(t, []string{"pinned"}, row.Providers)
		}
	}
	require.JSONEq(t, `{"code":"in_use","provider_ids":["other","pinned"]}`, remove())
	require.NoError(t, api.provider.Sessions().DeleteBySessionID(t.Context(), sessionID))
	require.JSONEq(t, `{"code":"in_use","provider_ids":["other"]}`, remove())
	api.request(api.admin, http.MethodDelete, "providers/other", map[string]any{
		"expected_version": version(), "confirm": true,
	}, 204)
	_, release, err := api.provider.SSHConnections().Acquire(t.Context(), id)
	require.NoError(t, err)
	defer release()
	require.Contains(t, string(api.request(api.admin, http.MethodGet, path, nil, 200)), `"in_use":true`)
	require.JSONEq(t, `{"code":"in_use","provider_ids":[]}`, remove())
	release()
	api.request(api.admin, http.MethodDelete, path, map[string]any{"expected_version": "1", "confirm": true}, 204)
	require.Zero(t, api.transport.calls.Load())
}

func TestCoreSSHConnectionCheck(t *testing.T) {
	api := newSSHAPI(t)
	path := "ssh-connections/" + api.create("Test") + "/check"
	req := map[string]any{"expected_version": "1"}
	api.request(api.admin, http.MethodPost, path, req, 204)
	for _, tc := range []struct {
		err    error
		status int
		code   string
	}{
		{sshconnections.ErrHostKeyMismatch, 502, "host_key_mismatch"},
		{sshconnections.ErrAuthFailed, 502, "auth_failed"},
		{context.DeadlineExceeded, 504, "timeout"},
		{sshconnections.ErrUnavailable, 503, "unavailable"},
		{errors.New("unclassified"), 503, "unavailable"},
	} {
		api.transport.err = errors.Join(errors.New(sshSecretMarker), tc.err)
		data := api.request(api.admin, http.MethodPost, path, req, tc.status)
		require.JSONEq(t, `{"code":"`+tc.code+`"}`, string(data))
	}
	api.transport.err = nil
	data := api.request(api.admin, http.MethodPost, path, req, 429)
	require.JSONEq(t, `{"code":"rate_limited"}`, string(data))
	require.EqualValues(t, 6, api.transport.calls.Load())
}

func TestCoreSSHConnectionPermissions(t *testing.T) {
	api := newSSHAPI(t)
	admin, err := api.runtime.CreateServiceAccount(t.Context(), "connection-admin", usercmd.RoleAdministrator)
	require.NoError(t, err)
	operator, err := api.runtime.CreateServiceAccount(t.Context(), "connection-operator", usercmd.RoleOperator)
	require.NoError(t, err)
	require.Contains(t, string(api.request(admin, http.MethodGet, "viewer", nil, 200)), `"href":"/ssh-connections"`)
	require.NotContains(t, string(api.request(api.operator, http.MethodGet, "viewer", nil, 200)), "ssh-connections")
	form := api.form("Test")
	var result struct{ ID string }
	require.NoError(t, json.Unmarshal(api.request(admin, http.MethodPost, "ssh-connections", form, 200), &result))
	require.NotEmpty(t, result.ID)
	path := "ssh-connections/" + result.ID
	check := map[string]any{"expected_version": "1"}
	for _, tc := range []struct {
		token  string
		status int
	}{
		{"", 401}, {"bad-token", 401}, {operator, 403}, {api.operator, 403},
	} {
		api.request(tc.token, http.MethodGet, "ssh-connections", nil, tc.status)
		api.request(tc.token, http.MethodGet, path, nil, tc.status)
		api.request(tc.token, http.MethodPost, "ssh-connections", form, tc.status)
		api.request(tc.token, http.MethodPut, path, map[string]any{"expected_version": "1", "name": "Test", "private_key": api.key}, tc.status)
		api.request(tc.token, http.MethodDelete, path, map[string]any{"expected_version": "1", "confirm": true}, tc.status)
		require.Empty(t, api.request(tc.token, http.MethodPost, path+"/check", check, tc.status))
	}
	require.Zero(t, api.transport.calls.Load())
	api.request(admin, http.MethodPost, path+"/check", check, 204)
	require.EqualValues(t, 1, api.transport.calls.Load())
}
