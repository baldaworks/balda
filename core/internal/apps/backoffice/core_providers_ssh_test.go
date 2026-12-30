//go:build integration

package backoffice

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"github.com/baldaworks/balda/core/internal/apps/balda/providers"
	"github.com/baldaworks/runtime/v2/agentconfig"
	"github.com/google/uuid"
)

type sshProviderInspector struct{ t *testing.T }

func (s sshProviderInspector) ProviderCapabilities(_ context.Context, entry providers.Entry) providers.Capabilities {
	if entry.ProviderID != "coder" {
		s.t.Errorf("unexpected model inspection of %q", entry.ProviderID)
	}
	return providers.Capabilities{Status: "ready", Models: []string{"local"}}
}

func TestCoreSSHProviders(t *testing.T) {
	t.Setenv("BALDA_ACP_CUSTOM_BINARIES", "/opt/custom")
	api := newSSHAPI(t)
	id := api.create("shared")
	get := func(path string, dst any) {
		t.Helper()
		body := api.request(api.admin, http.MethodGet, path, nil, http.StatusOK)
		if err := json.Unmarshal(body, dst); err != nil {
			t.Fatalf("decode %s: %v", path, err)
		}
	}
	var page coreapi.ProviderPage
	get("providers", &page)
	var supported []string
	for _, driver := range page.Types {
		if driver.SupportsSSH != (driver.DriverClass == "acp") {
			t.Fatalf("unexpected SSH support for %s", driver.Type)
		}
		if driver.SupportsSSH {
			supported = append(supported, driver.Type)
		}
	}
	if len(supported) == 0 {
		t.Fatal("no SSH presets")
	}

	codex := coreapi.ProviderForm{
		ID: "codex", Type: agentconfig.AgentTypeCodexACP, ExpectedVersion: page.Version, SSHConnectionID: coreapi.NewOptString(id),
	}
	api.request("", http.MethodPost, "providers", &codex, http.StatusUnauthorized)
	api.request(api.operator, http.MethodPost, "providers", &codex, http.StatusForbidden)
	api.request(api.admin, http.MethodPost, "providers", &codex, http.StatusCreated)
	api.request(api.operator, http.MethodGet, "providers", nil, http.StatusForbidden)
	api.request(api.operator, http.MethodGet, "providers/codex", nil, http.StatusForbidden)
	api.request(api.operator, http.MethodPut, "providers/codex", &codex, http.StatusForbidden)

	get("providers", &page)
	api.request(api.admin, http.MethodPost, "providers", &coreapi.ProviderForm{
		ID: "opencode", Type: agentconfig.AgentTypeOpenCodeACP, ExpectedVersion: page.Version, SSHConnectionID: codex.SSHConnectionID,
	}, http.StatusCreated)
	var connection coreapi.SSHConnection
	get("ssh-connections/"+id, &connection)
	if !slices.Equal(connection.ProviderIds, []string{"codex", "opencode"}) {
		t.Fatalf("shared connection provider IDs = %v", connection.ProviderIds)
	}
	api.request(api.admin, http.MethodPut, "ssh-connections/"+id, &coreapi.SSHConnectionUpdate{
		ExpectedVersion: connection.Version, Name: "renamed",
	}, http.StatusOK)
	get("providers", &page)
	if len(page.Items) != 2 {
		t.Fatalf("got %d providers, want 2", len(page.Items))
	}
	for _, row := range page.Items {
		var editor coreapi.ProviderEditor
		get("providers/"+row.ID, &editor)
		if row.SSHConnectionID != codex.SSHConnectionID || editor.Row != row ||
			editor.Settings != (coreapi.ProviderSettings{SSHConnectionID: codex.SSHConnectionID}) {
			t.Fatalf("%s did not retain its SSH-only settings", row.ID)
		}
		if !editor.Driver.SupportsSSH || editor.Driver.ShowEnvironment || editor.Driver.ShowReasoning ||
			editor.Driver.ShowBridgeVersion || editor.HasAPIKey || len(editor.EnvironmentNames) != 0 {
			t.Fatalf("%s has unexpected SSH editor options", row.ID)
		}
		if editor.Capabilities.Status != "unavailable" || len(editor.Capabilities.Models) != 0 {
			t.Fatalf("unexpected model capabilities for %s", row.ID)
		}
	}

	// An update must explicitly keep or replace the connection, even if a
	// client unaware of SSH has read the latest inventory version.
	api.request(api.admin, http.MethodPut, "providers/codex", &codex, http.StatusConflict)
	codex.ExpectedVersion = page.Version
	local := codex
	local.SSHConnectionID.Reset()
	local.Model.SetTo("local")
	api.request(api.admin, http.MethodPut, "providers/codex", &local, http.StatusBadRequest)
	local.SSHConnectionID.SetTo("")
	api.request(api.admin, http.MethodPut, "providers/codex", &local, http.StatusBadRequest)
	local.SSHConnectionID = codex.SSHConnectionID
	api.request(api.admin, http.MethodPut, "providers/codex", &local, http.StatusBadRequest)

	second := api.create("second")
	codex.SSHConnectionID.SetTo(second)
	api.request(api.admin, http.MethodPut, "providers/codex", &codex, http.StatusOK)
	var updated coreapi.ProviderEditor
	get("providers/codex", &updated)
	if updated.Settings.SSHConnectionID.Or("") != second || updated.Row.Revision == page.Items[0].Revision {
		t.Fatal("changing the SSH connection did not create a new provider revision")
	}
	get("ssh-connections/"+id, &connection)
	if connection.Name != "renamed" || !slices.Equal(connection.ProviderIds, []string{"opencode"}) {
		t.Fatalf("original connection = %q, providers = %v", connection.Name, connection.ProviderIds)
	}
	for _, driver := range supported {
		if driver == agentconfig.AgentTypeOpenCodeACP || driver == agentconfig.AgentTypeCodexACP {
			continue
		}
		get("providers", &page)
		form := coreapi.ProviderForm{ID: driver, Type: driver, ExpectedVersion: page.Version, SSHConnectionID: coreapi.NewOptString(id)}
		if driver == agentconfig.AgentTypeRegistryACP {
			form.RegistryID.SetTo("example-agent")
		}
		if driver == agentconfig.AgentTypeGenericACP {
			form.BinaryPath.SetTo("/opt/custom")
		}
		api.request(api.admin, http.MethodPost, "providers", &form, http.StatusCreated)
		var detail coreapi.ProviderEditor
		get("providers/"+driver, &detail)
		if detail.Driver.Type != driver || !detail.Driver.SupportsSSH || detail.Settings.SSHConnectionID != form.SSHConnectionID || detail.Settings.RegistryID != form.RegistryID.Or("") || detail.Settings.BinaryPath != form.BinaryPath {
			t.Fatalf("lost SSH configuration for %s", driver)
		}
	}
	if calls := api.transport.calls.Load(); calls != 0 {
		t.Fatalf("provider management made %d SSH attempts", calls)
	}
}

func TestCoreSSHProviderValidation(t *testing.T) {
	api := newSSHAPI(t)
	id := api.create("worker")
	var page coreapi.ProviderPage
	body := api.request(api.admin, http.MethodGet, "providers", nil, http.StatusOK)
	if err := json.Unmarshal(body, &page); err != nil {
		t.Fatal(err)
	}
	for field, value := range map[string]string{
		"cmd": "command", "cwd": "/path", "extra_args": "--help", "bridge_version": "latest",
		"mode": "manual", "timeout": "5s", "api_key": "private-value", "private_key": sshSecretMarker,
		"model": "", "reasoning_effort": "high", "model_config_id": "model", "reasoning_effort_config_id": "effort",
		"inherit_env": "default", "environment": "NAME=value", "environment_action": "keep", "api_key_action": "keep",
		"mcp_servers": "balda", "system_instructions": "custom", "pool_members": "local", "registry_id": "custom",
	} {
		api.request(api.admin, http.MethodPost, "providers", map[string]string{
			"id": "coder", "type": agentconfig.AgentTypeCodexACP, "ssh_connection_id": id,
			"expected_version": string(page.Version), field: value,
		}, http.StatusBadRequest)
	}
	for _, input := range []struct{ driver, connection string }{
		{agentconfig.AgentTypeOpenAI, id},
		{agentconfig.AgentTypeGeminiACP, id},
		{agentconfig.AgentTypeCodexACP, uuid.NewString()},
		{agentconfig.AgentTypeCodexACP, ""},
	} {
		api.request(api.admin, http.MethodPost, "providers", &coreapi.ProviderForm{
			ID: "coder", Type: input.driver, ExpectedVersion: page.Version, SSHConnectionID: coreapi.NewOptString(input.connection),
		}, http.StatusBadRequest)
	}

	// All rejected writes leave the version usable by a local client.
	local := coreapi.ProviderForm{
		ID: "coder", Type: agentconfig.AgentTypeCodexACP, ExpectedVersion: page.Version,
		Model: coreapi.NewOptString("local"), InheritEnv: coreapi.NewOptString("no"),
		EnvironmentAction: coreapi.NewOptProviderFormEnvironmentAction(coreapi.ProviderFormEnvironmentActionReplace),
		Environment:       coreapi.NewOptString("NAME=private-value"),
	}
	api.request(api.admin, http.MethodPost, "providers", &local, http.StatusCreated)
	var editor coreapi.ProviderEditor
	body = api.request(api.admin, http.MethodGet, "providers/coder", nil, http.StatusOK)
	if bytes.Contains(body, []byte("private-value")) {
		t.Fatal("local environment value exposed by Core")
	}
	if err := json.Unmarshal(body, &editor); err != nil {
		t.Fatal(err)
	}
	if !editor.Driver.SupportsSSH || !editor.Driver.ShowEnvironment || editor.Row.SSHConnectionID.IsSet() ||
		editor.Settings.SSHConnectionID.IsSet() || editor.Settings.Model != "local" || editor.Settings.InheritEnv != "no" ||
		!slices.Equal(editor.EnvironmentNames, []string{"NAME"}) {
		t.Fatal("local ACP provider settings were lost")
	}
	if editor.Capabilities.Status != "ready" || !slices.Equal(editor.Capabilities.Models, []string{"local"}) {
		t.Fatal("local provider capabilities were lost")
	}
	if calls := api.transport.calls.Load(); calls != 0 {
		t.Fatalf("provider validation made %d SSH attempts", calls)
	}
}
