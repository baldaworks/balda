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
	core.HandleFunc("GET /api/core/v1/ssh-connections", func(w http.ResponseWriter, r *http.Request) {
		coreJSON(t, w, &coreapi.SSHConnectionPage{Items: []coreapi.SSHConnection{{ID: "qa", Name: "Build server", ProviderIds: []string{}, Port: 22, Version: "1"}}, Total: 1})
	})
	acp := coreapi.ProviderType{SupportsSSH: true, InstalledCommand: []string{"opencode", "acp"}, AutomaticCommand: []string{"opencode", "acp"}, Type: "opencode_acp", DriverClass: "acp", ShowReasoning: true, ShowEnvironment: true}
	types := []coreapi.ProviderType{
		acp,
		{Type: "codex_acp", DriverClass: "acp", SupportsSSH: true, InstalledCommand: []string{"codex-acp"}, AutomaticCommand: []string{"npx", "-y", "codex-acp@1.11.0"}},
		{Type: "copilot_acp", DriverClass: "acp", SupportsSSH: true, InstalledCommand: []string{"copilot", "--acp", "--stdio"}, AutomaticCommand: []string{"copilot", "--acp", "--stdio"}},
		{Type: "claude_code_acp", DriverClass: "acp", SupportsSSH: true, InstalledCommand: []string{"claude-agent-acp"}, AutomaticCommand: []string{"npx", "-y", "@zed-industries/claude-code-acp@latest"}},
		{Type: "agy_acp", DriverClass: "acp", SupportsSSH: true, InstalledCommand: []string{"antigravity", "acp", "--process-per-session"}, AutomaticCommand: []string{"npx", "-y", "@baldaworks/acprun@0.2.1", "run", "antigravity-acp"}},
		{Type: "grok_acp", DriverClass: "acp", SupportsSSH: true, InstalledCommand: []string{"grok", "agent", "stdio"}, AutomaticCommand: []string{"grok", "agent", "stdio"}},
		{Type: "openai", DriverClass: "hosted", ShowAPIKey: true, RequireAPIKey: true, ShowTimeout: true, ShowReasoning: true},
		{Type: "deepseek", DriverClass: "hosted", ShowAPIKey: true, RequireAPIKey: true, ShowTimeout: true, ShowReasoning: true},
		{Type: "aistudio", DriverClass: "hosted", ShowAPIKey: true},
		{Type: "pool", DriverClass: "pool"},
		{Type: "registry_acp", SupportsSSH: true, InstalledCommand: []string{"acprun", "run", "REGISTRY_ID"}, AutomaticCommand: []string{"npx", "-y", "@baldaworks/acprun@0.2.1", "run", "REGISTRY_ID"}, DriverClass: "acp", ShowRegistryID: true},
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
		t.Error("unexpected catalog request")
	})
	var mu sync.Mutex
	var probe coreapi.ProviderProbe
	serveProbe := func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case http.MethodPost:
			var target coreapi.ProbeTarget
			if json.NewDecoder(r.Body).Decode(&target) != nil || target.Type != "opencode_acp" || target.ID != "local" {
				t.Error("unexpected target")
			}
			probe = coreapi.ProviderProbe{Handle: "sample", Revision: 1, Conflicts: []string{}, Fields: []coreapi.ProbeField{
				{ID: "engine", Name: "Model", Kind: "select", Category: "model", Selection: coreapi.NewOptString("local/other"), Choices: []coreapi.ProbeChoice{{Name: "Example", GroupID: "local", Group: "Local", Value: "local/example"}, {Name: "Other", GroupID: "local", Group: "Local", Value: "local/other"}}},
				{ID: "effort", Name: "Reasoning", Kind: "select", Category: "thought_level", Selection: coreapi.NewOptString("max"), Choices: []coreapi.ProbeChoice{{Name: "Max", Value: "max"}, {Name: "Persistent", Value: "persistent"}}},
				{ID: "fast", Name: "Fast mode", Kind: "boolean", Boolean: coreapi.NewOptBool(true), Choices: []coreapi.ProbeChoice{}},
				{ID: "other", Name: "Future", Kind: "unsupported", Choices: []coreapi.ProbeChoice{}},
			}}
			if target.Edit {
				probe.Fields[0].Explicit = true
				probe.Fields[0].Selection.SetTo("local/example")
			}
		case http.MethodPatch:
			var change coreapi.ProbeChange
			if json.NewDecoder(r.Body).Decode(&change) != nil || change.Revision != probe.Revision {
				t.Error("stale selection")
			}
			probe.Revision++
			switch change.ID {
			case "engine":
				probe.Fields[0].Selection = change.Selection
				probe.Fields[0].Explicit = true
				probe.Fields[1].Choices = probe.Fields[1].Choices[:1]
			case "fast":
				if !change.Boolean.Set || change.Boolean.Value {
					t.Error("missing explicit false")
				}
				probe.Fields[2].Explicit = true
				probe.Fields[2].Boolean = change.Boolean
			default:
				t.Error("unexpected field")
			}
		case http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
			return
		}
		coreJSON(t, w, &probe)
	}
	core.HandleFunc("POST /api/core/v1/providers/probes", serveProbe)
	core.HandleFunc("/api/core/v1/providers/probes/sample", serveProbe)
	var current coreapi.ProviderEditor
	selected := "alpha"
	core.HandleFunc("PUT /api/core/v1/default-provider", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		var input coreapi.SetDefaultProviderReq
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if input.ProviderID == "live" && input.ExpectedVersion == "1" {
			w.WriteHeader(http.StatusConflict)
			return
		}
		if input.ProviderID != "team" || input.ExpectedVersion != "2" || selected != "alpha" {
			t.Error("unexpected default provider change")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		selected = input.ProviderID
		coreJSON(t, w, &coreapi.SetDefaultProviderOK{ProviderID: selected, Version: "3"})
	})
	core.HandleFunc("GET /api/core/v1/providers", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		items := []coreapi.ProviderRow{}
		if r.URL.Query().Get("kind") == "provider" {
			items = []coreapi.ProviderRow{
				{ID: "alpha", Version: "1", Type: acp.Type, Enabled: true}, {ID: "beta", Version: "1", Type: acp.Type, Enabled: true},
				{ID: "disabled", Version: "1", Type: acp.Type}, {ID: "remote", Version: "1", Type: acp.Type, Enabled: true, SSHConnectionID: coreapi.NewOptString("server")},
			}
		}
		if r.URL.Query().Get("kind") == "pool" && selected == "team" {
			items = []coreapi.ProviderRow{{ID: "team", Version: "3", Type: "pool", Enabled: true, Members: "beta, alpha"}}
		}
		coreJSON(t, w, &coreapi.ProviderPage{DefaultProviderID: coreapi.NewOptString(selected), Version: "1", Types: types, Items: items, Total: len(items)})
	})
	core.HandleFunc("GET /api/core/v1/providers/team", func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		coreJSON(t, w, &coreapi.ProviderEditor{DefaultProviderID: coreapi.NewOptString(selected),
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
			selected = "alpha"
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
			if form.ExpectedVersion != "1" || form.ProbeHandle.Or("") != "sample" || form.ProbeRevision.Or(0) != 3 || form.Model.Or("") != "" {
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
			if form.ProbeHandle.IsSet() {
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
