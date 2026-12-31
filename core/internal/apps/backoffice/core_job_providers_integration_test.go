//go:build integration

package backoffice

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"github.com/baldaworks/balda/core/internal/apps/balda/httpfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/providers"
	"github.com/baldaworks/balda/core/internal/apps/balda/scheduledjobs"
	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/webhookbackofficeapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/webhookmanagement"
	"github.com/baldaworks/balda/core/internal/apps/balda/webhookroutefx"
	"github.com/baldaworks/runtime/v2/agentconfig"
	"github.com/stretchr/testify/require"
)

func TestCoreJobProviders(t *testing.T) {
	db, cfg := newHTTPAppTestState(t)
	base, public := "/public", "https://fixture.example"
	cfg.Server.WebhookURLBasePath, cfg.Server.WebhookPublicOrigin = &base, &public
	protector, err := newProviderProtector(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)))
	require.NoError(t, err)
	configured := make(map[string]agentconfig.Config)
	for i := 1; i <= 12; i++ {
		configured[fmt.Sprintf("worker-%02d", i)] = agentconfig.Config{
			Type: agentconfig.AgentTypeCodexACP, CodexACP: &agentconfig.ACPConfig{
				Model: "configured-model", Env: map[string]string{"FIXTURE_ENV": "private-env-value"},
			},
		}
	}
	manager := webhookmanagement.New(webhookroutefx.NewStore(db))
	runtime := Runtime{
		config: cfg, provider: db,
		providers: providers.New(configured, db.ProviderManagement(), protector),
		schedules: scheduledjobs.NewManagement(db.ScheduledJobs(), db.ScheduleManagement(), db.ScheduleRuns(), nil, nil),
		webhooks:  webhookbackofficeapp.New(manager, nil, db.WebhookAdmissions()),
	}
	api, err := runtime.CoreHandler()
	require.NoError(t, err)
	registry, err := httpfx.NewRegistry("")
	require.NoError(t, err)
	require.NoError(t, registry.AddCore("core", api))
	handler := registry.Handler()

	service, err := newSecurityService(db.Users(), cfg.Server)
	require.NoError(t, err)
	login := func(role usercmd.Role) string {
		t.Helper()
		u := bootstrapTestUser(string(role), usercmd.CredentialStateActive, role == usercmd.RoleAdministrator, time.Now().UTC())
		u.Role = role
		createAccessTestUser(t, db.Users(), u)
		credentials, err := service.Login(t.Context(), u.Username, []byte(validPassword))
		require.NoError(t, err)
		return credentials.AccessToken
	}
	admin, operator := login(usercmd.RoleAdministrator), login(usercmd.RoleOperator)
	request := func(token, method, path string, body any, status int) []byte {
		t.Helper()
		data, err := json.Marshal(body)
		require.NoError(t, err)
		req := httptest.NewRequest(method, "/api/core/v1/"+path, bytes.NewReader(data))
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		require.Equal(t, status, res.Code, "%s %s", method, path)
		require.NotContains(t, res.Body.String(), "private-env-value")
		require.NotContains(t, res.Body.String(), "private-hosted-key")
		return res.Body.Bytes()
	}
	get := func(path string, out any) {
		t.Helper()
		require.NoError(t, json.Unmarshal(request(admin, http.MethodGet, path, nil, http.StatusOK), out))
	}

	request("", http.MethodGet, "job-providers", nil, http.StatusUnauthorized)
	request(operator, http.MethodGet, "job-providers", nil, http.StatusForbidden)
	var page coreapi.ProviderPage
	get("providers", &page)
	require.Less(t, len(page.Items), len(configured))
	request(admin, http.MethodPost, "providers", &coreapi.ProviderForm{
		ID: "hosted", Type: agentconfig.AgentTypeOpenAI, ExpectedVersion: page.Version,
		Model: coreapi.NewOptString("gpt-4o"), APIKey: coreapi.NewOptString("private-hosted-key"),
		APIKeyAction: coreapi.NewOptProviderFormAPIKeyAction(coreapi.ProviderFormAPIKeyActionReplace),
	}, http.StatusCreated)
	options := func() []string {
		t.Helper()
		var choices struct {
			DefaultProviderID string `json:"default_provider_id"`
			Items []struct {
				ID    string `json:"id"`
				Label string `json:"label"`
			} `json:"items"`
		}
		body := request(admin, http.MethodGet, "job-providers", nil, http.StatusOK)
		decoder := json.NewDecoder(bytes.NewReader(body))
		decoder.DisallowUnknownFields()
		require.NoError(t, decoder.Decode(&choices))
		var ids []string
		for _, item := range choices.Items {
			require.NotEmpty(t, item.ID)
			require.NotEmpty(t, item.Label)
			ids = append(ids, item.ID)
		}
		return ids
	}
	require.Contains(t, options(), "hosted")
	var hosted coreapi.ProviderEditor
	get("providers/hosted", &hosted)
	request(admin, http.MethodPut, "providers/hosted/selection", &coreapi.ProviderSelectRequest{
		ExpectedVersion: hosted.Row.Version, Confirm: true, Enabled: false,
	}, http.StatusNoContent)
	ids := options()
	require.Len(t, ids, len(configured))
	for id := range configured {
		require.Contains(t, ids, id)
	}

	// The provider is independent of the report recipient. Omitting the field
	// preserves the selection, while the empty string restores automatic choice.
	const schedulePath = "schedules/daily"
	const webhookPath = "webhooks/orders"
	create := &coreapi.CreateScheduleRequest{
		ID: "daily", Cron: "0 9 * * *", Content: "daily summary", KeepSession: true, ReportTo: "alerts",
	}
	webhook := &coreapi.WebhookForm{
		Name: "orders", ExpectedVersion: "0", PromptTemplate: "{{.RawBody}}", ReportTo: "alerts",
		DedupeSource: coreapi.WebhookDedupeSourceRequestID,
	}
	for _, id := range []string{"unknown", "hosted", " ", " worker-12"} {
		create.ProviderID.SetTo(id)
		webhook.ProviderID.SetTo(id)
		request(admin, http.MethodPost, "schedules", create, http.StatusBadRequest)
		request(admin, http.MethodPost, "webhooks", webhook, http.StatusBadRequest)
	}
	create.ProviderID.SetTo("worker-12")
	webhook.ProviderID.SetTo("worker-12")
	request(operator, http.MethodPost, "schedules", create, http.StatusForbidden)
	request(operator, http.MethodPost, "webhooks", webhook, http.StatusForbidden)
	request(admin, http.MethodPost, "schedules", create, http.StatusCreated)
	request(admin, http.MethodPost, "webhooks", webhook, http.StatusCreated)

	checkSchedule := func(version, providerID string) {
		t.Helper()
		var detail coreapi.Schedule
		get(schedulePath, &detail)
		def := detail.Definition.Or(coreapi.ScheduleDefinition{})
		require.Equal(t, version, def.Version)
		require.Equal(t, providerID != "", def.ProviderID.IsSet())
		require.Equal(t, providerID, def.ProviderID.Or(""))
		require.Equal(t, "alerts", def.ReportTo)
	}
	checkSchedule("1", "worker-12")
	edit := &coreapi.UpdateScheduleRequest{
		ExpectedVersion: "1", Cron: "0 10 * * *", Content: create.Content, KeepSession: true, ReportTo: create.ReportTo,
	}
	request(admin, http.MethodPut, schedulePath, edit, http.StatusOK)
	checkSchedule("2", "worker-12")
	edit.ExpectedVersion = "2"
	edit.ProviderID.SetTo("worker-01")
	request(admin, http.MethodPut, schedulePath, edit, http.StatusBadRequest)
	checkSchedule("2", "worker-12")
	edit.ConfirmSessionReset.SetTo(true)
	request(operator, http.MethodPut, schedulePath, edit, http.StatusForbidden)
	request(admin, http.MethodPut, schedulePath, edit, http.StatusOK)
	edit.ProviderID.SetTo("")
	request(admin, http.MethodPut, schedulePath, edit, http.StatusConflict)
	checkSchedule("3", "worker-01")
	edit.ExpectedVersion = "3"
	edit.KeepSession = false
	edit.ConfirmSessionReset.SetTo(false)
	request(admin, http.MethodPut, schedulePath, edit, http.StatusBadRequest)
	edit.ConfirmSessionReset.SetTo(true)
	edit.ProviderID.SetTo("hosted")
	request(admin, http.MethodPut, schedulePath, edit, http.StatusBadRequest)
	edit.ProviderID.SetTo("")
	request(admin, http.MethodPut, schedulePath, edit, http.StatusOK)
	checkSchedule("4", "")
	edit.ExpectedVersion = "4"
	edit.ProviderID.SetTo("worker-12")
	edit.ConfirmSessionReset.Reset()
	request(admin, http.MethodPut, schedulePath, edit, http.StatusOK)
	checkSchedule("5", "worker-12")
	request(admin, http.MethodDelete, schedulePath+"?expected_version=5", nil, http.StatusNoContent)

	checkWebhook := func(version coreapi.WebhookVersion, providerID string) {
		t.Helper()
		var detail coreapi.WebhookEditor
		get(webhookPath, &detail)
		require.Equal(t, version, detail.Row.Version)
		require.Equal(t, providerID != "", detail.ProviderID.IsSet())
		require.Equal(t, providerID, detail.ProviderID.Or(""))
		require.Equal(t, "alerts", detail.ReportTo)
	}
	checkWebhook("1", "worker-12")
	webhook.ProviderID.Reset()
	webhook.ExpectedVersion = "1"
	webhook.PromptTemplate = "Updated {{.RawBody}}"
	request(admin, http.MethodPut, webhookPath, webhook, http.StatusNoContent)
	checkWebhook("2", "worker-12")
	webhook.ExpectedVersion = "2"
	webhook.ProviderID.SetTo("hosted")
	request(admin, http.MethodPut, webhookPath, webhook, http.StatusBadRequest)
	webhook.ProviderID.SetTo("worker-01")
	request(operator, http.MethodPut, webhookPath, webhook, http.StatusForbidden)
	request(admin, http.MethodPut, webhookPath, webhook, http.StatusNoContent)
	webhook.ProviderID.SetTo("")
	request(admin, http.MethodPut, webhookPath, webhook, http.StatusConflict)
	checkWebhook("3", "worker-01")
	webhook.ExpectedVersion = "3"
	request(admin, http.MethodPut, webhookPath, webhook, http.StatusNoContent)
	checkWebhook("4", "")
	request(admin, http.MethodDelete, webhookPath, &coreapi.WebhookChange{ExpectedVersion: "4", Confirm: true}, http.StatusNoContent)
}
