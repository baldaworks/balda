//go:build integration

package feature

import (
	"encoding/json"
	"net/http"
	"testing"

	coreapi "github.com/baldaworks/balda/api/core/gen"
)

func TestIntegrationListAndEditor(t *testing.T) {
	core := http.NewServeMux()
	core.HandleFunc("GET /api/core/v1/integrations", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("q") == "blocked" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		coreJSON(t, w, &coreapi.IntegrationPage{Items: []coreapi.Integration{}, Page: 1, PerPage: 10, WebhookAvailable: true})
	})
	core.HandleFunc("GET /api/core/v1/job-providers", func(w http.ResponseWriter, _ *http.Request) {
		coreJSON(t, w, &coreapi.JobProviders{DefaultProviderID: coreapi.NewOptString("alpha"), Items: []coreapi.JobProvider{{ID: "alpha", Label: "Alpha"}, {ID: "beta", Label: "Beta"}}})
	})
	core.HandleFunc("POST /api/core/v1/integrations", func(w http.ResponseWriter, r *http.Request) {
		var input coreapi.IntegrationInput
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			t.Error(err)
		}
		if input.ProviderID.Or("") != "beta" || input.Settings.Direct.Or(true) || input.Settings.Groups.Or(true) || input.Token.Or("") != "test-secret" {
			t.Error("lost credentials or explicit switches")
		}
		coreJSON(t, w, &coreapi.Integration{ID: "fixture", DisplayName: "Demo", ChannelType: "telegram", Status: "Connecting", Version: "1", Enabled: true, Endpoints: []coreapi.IntegrationEndpoint{}})
	})
	client := newCoreClient(t, core)
	client.Get("/integrations?q=blocked").AssertStatus(403)
	client.Get("/integrations/new").AssertOK().AssertInertia("IntegrationEditor").AssertProp("webhookAvailable", true).AssertProp("defaultProviderID", "alpha").AssertProp("providers.1.id", "beta")
	client.Get("/integrations?page=2&status=Connected").AssertRedirect("/integrations?page=1&status=Connected").AssertOK().AssertInertia("Integrations").AssertProp("total", 0)
	client.WithoutRedirects().PostJSON("/integrations", map[string]any{
		"display_name": "Demo", "provider_id": "beta", "channel_type": "telegram", "enabled": true, "token": "test-secret", "settings": map[string]any{"direct": false, "groups": false},
	}).AssertRedirect("/integrations/fixture")
}

func TestAliasEditorUsesAllEnabledOptionsAndKeepsHistoricalID(t *testing.T) {
	core := http.NewServeMux()
	core.HandleFunc("GET /api/core/v1/aliases/demo", func(w http.ResponseWriter, _ *http.Request) {
		coreJSON(t, w, &coreapi.Alias{Name: "demo", Version: "1", LocatorRef: "telegram:9001:0", IntegrationID: coreapi.NewOptString("old")})
	})
	core.HandleFunc("GET /api/core/v1/integrations", func(w http.ResponseWriter, r *http.Request) {
		page, id := 1, "old"
		if r.URL.Query().Get("page") == "2" {
			page, id = 2, "current"
		}
		coreJSON(t, w, &coreapi.IntegrationPage{Page: page, Total: 2, PerPage: 1, Items: []coreapi.Integration{
			{ID: id, DisplayName: "Support", ChannelType: "telegram", Enabled: page == 2, Version: "1", Endpoints: []coreapi.IntegrationEndpoint{}},
		}})
	})
	newCoreClient(t, core).Get("/aliases/demo").AssertOK().AssertInertia("AliasEditor").
		AssertProp("alias.integration_id", "old").AssertProp("connections.0.id", "current")
}
