//go:build integration

package backoffice

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"testing"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"github.com/baldaworks/balda/core/internal/apps/balda/acplaunch"
	"github.com/baldaworks/balda/core/internal/apps/balda/sshconnections"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/ssh"
)

func (*sshTestTransport) WorkingDirectory(context.Context, sshconnections.Connection, ssh.Signer) (string, error) {
	return "/remote", nil
}
func (s *sshTestTransport) Dial(_ context.Context, _ sshconnections.Connection, _ ssh.Signer, _ string, _ acplaunch.Target) (io.ReadWriteCloser, error) {
	s.calls.Add(1)
	a, b := net.Pipe()
	go func() {
		defer func() { _ = b.Close() }()
		dec, enc := json.NewDecoder(b), json.NewEncoder(b)
		for {
			var req struct {
				ID     int
				Method string
			}
			if dec.Decode(&req) != nil {
				return
			}
			var result json.RawMessage
			switch req.Method {
			case "initialize":
				result = json.RawMessage(`{"protocolVersion":1}`)
			case "session/new":
				result = json.RawMessage(`{"sessionId":"test","configOptions":[{"type":"boolean","id":"fast","name":"Fast","currentValue":true}]}`)
			case "session/set_config_option":
				result = json.RawMessage(`{"configOptions":[{"type":"boolean","id":"fast","name":"Fast","currentValue":false}]}`)
			default:
				return
			}
			if enc.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result}) != nil {
				return
			}
		}
	}()
	return a, nil
}

func TestCoreProviderProbe(t *testing.T) {
	api := newSSHAPI(t)
	var catalog struct {
		Types []coreapi.ProviderType `json:"types"`
	}
	require.NoError(t, json.Unmarshal(api.request(api.admin, "GET", "providers", nil, 200), &catalog))
	require.NotEmpty(t, catalog.Types)
	for _, preset := range catalog.Types {
		if preset.DriverClass == "acp" && preset.Type != "generic_acp" {
			require.NotEmpty(t, preset.AutomaticCommand, preset.Type)
			require.True(t, preset.SupportsSSH, preset.Type)
			require.NotEmpty(t, preset.InstalledCommand, preset.Type)
		}
	}
	id := api.create("remote")
	for _, invalid := range []string{"", "-flag", "a b", "a;bad", "acp/-flag", "../agent", "acp/a/b", "acp/"} {
		api.request(api.admin, "POST", "providers/probes", map[string]any{"type": "registry_acp", "registry_id": invalid, "ssh_connection_id": id, "id": "bad", "expected_version": "0", "edit": false}, 422)
	}
	target := map[string]any{"binary_path": "/opt/bin/opencode", "type": "opencode_acp", "ssh_connection_id": id, "id": "remote", "expected_version": "0", "edit": false}
	api.request(api.operator, "POST", "providers/probes", target, 403)
	var v coreapi.ProviderProbe
	require.NoError(t, json.Unmarshal(api.request(api.admin, "POST", "providers/probes", target, 200), &v))
	path := "providers/probes/" + v.Handle
	api.request(api.admin, "GET", path, nil, 200)
	api.request(api.admin, "PATCH", path, map[string]any{"revision": v.Revision, "id": "fast", "selection": "false"}, 422)
	patch := map[string]any{"revision": v.Revision, "id": "fast", "boolean": false}
	require.NoError(t, json.Unmarshal(api.request(api.admin, "PATCH", path, patch, 200), &v))
	require.True(t, v.Fields[0].Boolean.Set)
	require.False(t, v.Fields[0].Boolean.Value)
	api.request(api.admin, "PATCH", path, patch, 409)
	delete(target, "edit")
	target["probe_handle"] = v.Handle
	target["probe_revision"] = v.Revision
	target["id"] = "other"
	api.request(api.admin, "POST", "providers", target, 409)
	target["id"] = "remote"
	target["binary_path"] = "opencode"
	api.request(api.admin, "POST", "providers", target, 409)
	target["binary_path"] = "/opt/bin/opencode"
	api.request(api.admin, "POST", "providers", target, 201)
	api.request(api.admin, "POST", "providers", target, 410)
	require.Contains(t, string(api.request(api.admin, "GET", "providers/remote", nil, 200)), "/opt/bin/opencode")
	api.request(api.admin, "DELETE", path, nil, 204)
	require.Equal(t, int32(1), api.transport.calls.Load())
	item, _, err := api.runtime.providers.Get(t.Context(), "remote")
	require.NoError(t, err)
	require.Len(t, item.Revision.Definition.Options, 1)
	require.Equal(t, false, item.Revision.Definition.Options[0].Value)
}
