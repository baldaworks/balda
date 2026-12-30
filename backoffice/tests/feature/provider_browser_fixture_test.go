//go:build e2e

package feature

import (
	"encoding/json"
	"net/http"
	"sync"
	"testing"

	coreapi "github.com/baldaworks/balda/api/core/gen"
)

func browserProviders(t *testing.T, core *http.ServeMux) {
	t.Helper()
	acp := coreapi.ProviderType{Type: "opencode_acp", DriverClass: "acp", ShowReasoning: true, ShowEnvironment: true}
	types := []coreapi.ProviderType{
		acp,
		{Type: "openai", DriverClass: "hosted", ShowAPIKey: true, RequireAPIKey: true, ShowTimeout: true, ShowReasoning: true},
		{Type: "deepseek", DriverClass: "hosted", ShowAPIKey: true, RequireAPIKey: true, ShowTimeout: true, ShowReasoning: true},
		{Type: "aistudio", DriverClass: "hosted", ShowAPIKey: true},
		{Type: "pool", DriverClass: "pool"},
		{Type: "registry_acp", DriverClass: "acp", ShowRegistryID: true},
	}
	core.HandleFunc("POST /api/core/v1/providers/catalog/models", func(w http.ResponseWriter, r *http.Request) {
		var req coreapi.DiscoverProviderModelsReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		if req.Type == "openai" && req.APIKey.Or("") == "synthetic-secret" {
			coreJSON(t, w, &coreapi.DiscoverProviderModelsOK{Models: []string{"model-a"}})
			return
		}
		if req.Type != "opencode_acp" || req.APIKey.IsSet() {
			t.Error("unexpected catalog request")
		}
		coreJSON(t, w, &coreapi.DiscoverProviderModelsOK{Models: []string{"local/example", "local/other"}})
	})
	var mu sync.Mutex
	var current coreapi.ProviderEditor
	core.HandleFunc("GET /api/core/v1/providers", func(w http.ResponseWriter, r *http.Request) {
		items := []coreapi.ProviderRow{}
		if r.URL.Query().Get("kind") == "provider" {
			items = []coreapi.ProviderRow{
				{ID: "alpha", Version: "1", Type: acp.Type, Enabled: true}, {ID: "beta", Version: "1", Type: acp.Type, Enabled: true},
				{ID: "disabled", Version: "1", Type: acp.Type}, {ID: "remote", Version: "1", Type: acp.Type, Enabled: true, SSHConnectionID: coreapi.NewOptString("server")},
			}
		}
		coreJSON(t, w, &coreapi.ProviderPage{Version: "1", Types: types, Items: items, Total: len(items)})
	})
	core.HandleFunc("GET /api/core/v1/providers/team", func(w http.ResponseWriter, _ *http.Request) {
		coreJSON(t, w, &coreapi.ProviderEditor{
			Row:    coreapi.ProviderRow{ID: "team", Type: "pool", Enabled: true, Version: "2"},
			Driver: coreapi.ProviderType{Type: "pool", DriverClass: "pool"}, EnvironmentNames: []string{},
			Settings: coreapi.ProviderSettings{PoolMembers: "beta\nalpha"},
		})
	})
	core.HandleFunc("GET /api/core/v1/providers/local", func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		coreJSON(t, w, &current)
	})
	save := func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		var form coreapi.ProviderForm
		if err := json.NewDecoder(r.Body).Decode(&form); err != nil {
			t.Errorf("provider input: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if form.Type == "pool" {
			if form.ID != "team" || form.PoolMembers.Or("") != "beta\nalpha" {
				t.Error("unexpected pool membership")
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			coreJSON(t, w, &coreapi.ProviderWriteResult{ID: "team"})
			return
		}
		if form.ID != "local" || form.Type != acp.Type || form.Environment.IsSet() || form.APIKey.IsSet() || form.EnvironmentAction.Or("keep") != "keep" {
			t.Error("unexpected identity or protected field write")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if r.Method == http.MethodPost {
			if form.ExpectedVersion != "1" || form.Model.Or("") != "local/example" {
				t.Error("unexpected provider defaults")
			}
			current = coreapi.ProviderEditor{Row: coreapi.ProviderRow{ID: "local", Type: acp.Type, Enabled: true, Version: "2"},
				Driver: acp, Capabilities: coreapi.ProviderCapabilities{Status: "ready", Models: []string{"custom-model", "conflict"}}, EnvironmentNames: []string{}, Settings: coreapi.ProviderSettings{Model: form.Model.Or(""), InheritEnv: form.InheritEnv.Or("")}}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
		} else {
			if form.ExpectedVersion != current.Row.Version {
				t.Error("unexpected version")
			}
			if form.Model.Or("") == "conflict" {
				w.WriteHeader(http.StatusConflict)
				return
			}
			current.Settings.Model = form.Model.Or("")
			current.Settings.ExtraArgs = form.ExtraArgs.Or("")
			current.Settings.McpServers = form.McpServers.Or("")
			current.Row.Version = "3"
			if current.Settings.ExtraArgs != "--verbose" || current.Settings.McpServers != "balda" {
				t.Error("lost advanced settings")
			}
		}
		coreJSON(t, w, &coreapi.ProviderWriteResult{ID: "local"})
	}
	core.HandleFunc("POST /api/core/v1/providers", save)
	core.HandleFunc("PUT /api/core/v1/providers/local", save)
}
