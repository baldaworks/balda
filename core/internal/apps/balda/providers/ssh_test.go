//go:build unit || (!integration && !e2e)

package providers

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
	"github.com/baldaworks/runtime/v2/agentconfig"
)

const (
	connectionA = "eac5149d-7062-442a-a7a5-93fdcacfce31"
	connectionB = "e24d992f-cb58-4eb0-8429-b762849cede3"
)

func TestSSHBindingRestoresExactConnectionAcrossRevisions(t *testing.T) {
	ctx := t.Context()
	store := &memoryStore{connections: map[string]bool{connectionA: true, connectionB: true}}
	service := newTestService(t, nil, store)
	for _, tc := range []struct{ id, driver string }{{"alpha", agentconfig.AgentTypeCodexACP}, {"beta", agentconfig.AgentTypeOpenCodeACP}} {
		id, driver := tc.id, tc.driver
		_, err := service.Create(ctx, Change{ExpectedVersion: store.state.Version, ID: id, Config: agentconfig.Config{Type: driver}, SSHConnectionID: connectionA})
		if err != nil {
			t.Fatal(err)
		}
		item, _, err := service.Get(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		r := item.Revision
		want := StorageFormatVersionSSH
		if driver == agentconfig.AgentTypeCodexACP {
			want = StorageFormatVersionSSHNPX
			legacy := r
			legacy.FormatVersion = StorageFormatVersionSSH
			if legacy.EffectiveBinaryPath() != "codex-acp" || r.EffectiveBinaryPath() != "" {
				t.Fatal("SSH launch changed across versions")
			}
		}
		if r.FormatVersion != want || r.Definition.SSHConnectionID != connectionA || len(r.ProtectedValues) > 0 || len(store.state.Revisions[len(store.state.Revisions)-1].ProtectedValues) > 0 {
			t.Fatal("expected reference-only SSH revision")
		}
		compiled, err := service.CompileCurrent(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		transport, ok := compiled.SSH(id)
		if !ok || transport.ProviderID != id || transport.RevisionID != r.ID || transport.DriverType != driver || transport.ConnectionID != connectionA || len(compiled.Configs) != 0 {
			t.Fatalf("unexpected transport %v or local config", transport)
		}
		if _, ok := compiled.SSH(strings.ToUpper(id)); ok {
			t.Fatal("transport leaked through an inexact provider ID")
		}
		raw, err := json.Marshal(compiled.Binding)
		if err != nil {
			t.Fatal(err)
		}
		canonical, err := CanonicalBindingJSON(string(raw))
		if err != nil || strings.Contains(canonical, connectionA) || !strings.Contains(canonical, r.ID) || compiled.Binding.Reproducible {
			t.Fatalf("expected revision-only binding: %s, %v", raw, err)
		}
	}
	before, err := service.CompileCurrent(ctx, "alpha")
	if err != nil {
		t.Fatal(err)
	}
	change := Change{ID: "alpha", ExpectedVersion: store.state.Version, Config: codexConfig("")}
	if _, err := service.Update(ctx, change); !errors.Is(err, ErrInvalid) {
		t.Fatalf("old editor dropped SSH link: %v", err)
	}
	change.SSHConnectionID = connectionB
	if _, err := service.Update(ctx, change); err != nil {
		t.Fatal(err)
	}
	current, err := service.CompileCurrent(ctx, "alpha")
	if err != nil {
		t.Fatal(err)
	}
	latest, ok := current.SSH("alpha")
	if !ok || latest.ConnectionID != connectionB {
		t.Fatal("new sessions should use B")
	}
	if _, err := service.Delete(ctx, store.state.Version, "beta", usercmd.AuditEvent{}); err != nil {
		t.Fatal(err)
	}
	restored, err := service.Restore(ctx, before.Binding)
	if err != nil {
		t.Fatal(err)
	}
	old, ok := restored.SSH("alpha")
	if !ok || old.ConnectionID != connectionA || old.RevisionID == latest.RevisionID || len(restored.Configs) != 0 {
		t.Fatal("session moved off the original revision")
	}
	delete(store.connections, connectionA)
	if _, err := service.Restore(ctx, before.Binding); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("deleted historical connection: %v", err)
	}
	if _, err := service.CompileCurrent(ctx, "alpha"); err != nil {
		t.Fatal(err)
	}
	delete(store.connections, connectionB)
	if _, err := service.CompileCurrent(ctx, "alpha"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("deleted current connection: %v", err)
	}
}

func TestSSHRestoreFallbackRequiresLocalEndpoints(t *testing.T) {
	ctx := t.Context()
	store := &memoryStore{connections: map[string]bool{connectionA: true}}
	service := newTestService(t, nil, store)
	if _, err := service.Create(ctx, Change{ID: "worker", Config: codexConfig("local")}); err != nil {
		t.Fatal(err)
	}
	local, err := service.CompileCurrent(ctx, "worker")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Update(ctx, Change{ID: "worker", ExpectedVersion: 1, SSHConnectionID: connectionA, Config: codexConfig("")}); err != nil {
		t.Fatal(err)
	}
	remote, err := service.CompileCurrent(ctx, "worker")
	if err != nil {
		t.Fatal(err)
	}
	previousLocal, err := json.Marshal(local.Binding)
	if err != nil {
		t.Fatal(err)
	}
	previousRemote, err := json.Marshal(remote.Binding)
	if err != nil {
		t.Fatal(err)
	}
	// Recovery must not rely on the current definition, a live connection
	// or successful decryption of old local configuration.
	delete(store.connections, connectionA)
	store.state.Revisions[0].ProtectedValues = []byte("unreadable")
	for _, test := range []struct {
		name  string
		from  string
		to    Compiled
		block bool
	}{
		{"local to local", string(previousLocal), local, false},
		{"legacy to local", "", local, false},
		{"local to remote", string(previousLocal), remote, true},
		{"legacy to remote", "", remote, true},
		{"remote to local", string(previousRemote), local, true},
		{"remote to remote", string(previousRemote), remote, true},
		{"unknown revision", strings.Replace(string(previousRemote), remote.Binding.Entries[0].RevisionID, "missing", 1), local, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := service.CheckRestoreFallback(ctx, test.from, test.to)
			if test.block && !errors.Is(err, ErrUnavailable) || !test.block && err != nil {
				t.Fatalf("fallback error = %v, blocked = %t", err, test.block)
			}
		})
	}
}

func TestSSHRevisionRejectsLocalSettingsAndUnsupportedDrivers(t *testing.T) {
	store := &memoryStore{connections: map[string]bool{connectionA: true}}
	service := newTestService(t, nil, store)
	value := "private"
	for name, bad := range map[string]Change{
		"unknown":         {Config: codexConfig(""), SSHConnectionID: connectionB},
		"malformed":       {Config: codexConfig(""), SSHConnectionID: " "},
		"hosted":          {Config: openAIConfig("gpt")},
		"generic":         {Config: agentconfig.Config{Type: agentconfig.AgentTypeGenericACP}},
		"unsupported ACP": {Config: agentconfig.Config{Type: agentconfig.AgentTypeGeminiACP}},
		"pool":            {Config: agentconfig.Config{Type: agentconfig.AgentTypePool, PoolConfig: &agentconfig.PoolConfig{Members: []string{"a"}}}},
		"model":           {Config: codexConfig("gpt")},
		"command":         {Config: agentconfig.Config{Type: agentconfig.AgentTypeOpenCodeACP, OpenCodeACP: &agentconfig.ACPConfig{Cmd: []string{"custom"}}}},
		"env":             {Config: agentconfig.Config{Type: agentconfig.AgentTypeCodexACP, CodexACP: &agentconfig.ACPConfig{Env: map[string]string{"X": value}}}},
		"args":            {Config: agentconfig.Config{Type: agentconfig.AgentTypeCodexACP, CodexACP: &agentconfig.ACPConfig{ExtraArgs: []string{"--custom"}}}},
		"config ID":       {Config: agentconfig.Config{Type: agentconfig.AgentTypeCodexACP, CodexACP: &agentconfig.ACPConfig{ModelConfigID: "other"}}},
		"extra block":     {Config: agentconfig.Config{Type: agentconfig.AgentTypeOpenCodeACP, CodexACP: &agentconfig.ACPConfig{}}},
		"instructions":    {Config: agentconfig.Config{Type: agentconfig.AgentTypeOpenCodeACP, SystemInstructions: "instructions"}},
		"MCP":             {Config: agentconfig.Config{Type: agentconfig.AgentTypeOpenCodeACP, MCPServers: []string{"server"}}},
		"key":             {Config: codexConfig(""), Protected: ProtectedEdit{APIKey: &value}},
		"protected env":   {Config: codexConfig(""), Protected: ProtectedEdit{Environment: map[string]*string{"TOKEN": &value}}},
	} {
		t.Run(name, func(t *testing.T) {
			bad.ID = "invalid"
			bad.Options = []ACPOption{{ID: "fast", Kind: "boolean", Value: false}}
			if bad.SSHConnectionID == "" {
				bad.SSHConnectionID = connectionA
			}
			if _, err := service.Create(t.Context(), bad); !errors.Is(err, ErrInvalid) || strings.Contains(err.Error(), value) {
				t.Fatalf("unexpected error %v", err)
			}
			if store.state.Version != 0 {
				t.Fatal("invalid SSH definition was saved")
			}
		})
	}
}

func TestSSHBindingRejectsMalformedStoredTransport(t *testing.T) {
	store := &memoryStore{connections: map[string]bool{connectionA: true}}
	service := newTestService(t, nil, store)
	_, err := service.Create(t.Context(), Change{ID: "remote", Config: codexConfig(""), SSHConnectionID: connectionA})
	if err != nil {
		t.Fatal(err)
	}
	good := store.state.Revisions[0]
	compiled, err := service.CompileCurrent(t.Context(), "remote")
	if err != nil {
		t.Fatal(err)
	}
	for name, mutate := range map[string]func(*Revision){
		"missing connection":   func(r *Revision) { r.Definition.SSHConnectionID = "" },
		"old format with link": func(r *Revision) { r.FormatVersion = StorageFormatVersion },
		"unknown format":       func(r *Revision) { r.FormatVersion++ },
		"protected payload":    func(r *Revision) { r.ProtectedValues = []byte{1} },
		"driver mismatch":      func(r *Revision) { r.DriverType = agentconfig.AgentTypeOpenCodeACP },
		"local setting":        func(r *Revision) { r.Definition.Config = codexConfig("gpt") },
	} {
		t.Run(name, func(t *testing.T) {
			store.state.Revisions[0] = good
			mutate(&store.state.Revisions[0])
			if _, err := service.Restore(t.Context(), compiled.Binding); !errors.Is(err, ErrUnavailable) {
				t.Fatalf("unexpected restore result %v", err)
			}
			if _, err := service.CompileCurrent(t.Context(), "remote"); !errors.Is(err, ErrUnavailable) {
				t.Fatalf("unexpected current result %v", err)
			}
		})
	}
}

func TestSSHProviderRejectsPoolAndFallbacksBeforeCommit(t *testing.T) {
	ctx := t.Context()
	pool := agentconfig.Config{Type: agentconfig.AgentTypePool, PoolConfig: &agentconfig.PoolConfig{Members: []string{"local", "worker"}}}
	remote := Change{ID: "worker", Config: codexConfig(""), SSHConnectionID: connectionA}
	configured := map[string]agentconfig.Config{"local": codexConfig("local")}
	store := &memoryStore{connections: map[string]bool{connectionA: true}}
	service := newTestService(t, configured, store)
	if _, err := service.Create(ctx, remote); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Create(ctx, Change{ID: "pool", Config: pool, ExpectedVersion: 1}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("SSH as fallback: %v", err)
	}
	if _, err := service.Delete(ctx, 1, "worker", usercmd.AuditEvent{}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Create(ctx, Change{ID: "worker", Config: codexConfig("model"), ExpectedVersion: 2}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Create(ctx, Change{ID: "pool", Config: pool, ExpectedVersion: 3}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.SetEnabled(ctx, 4, "pool", false, usercmd.AuditEvent{}); err != nil {
		t.Fatal(err)
	}
	remote.ExpectedVersion = 5
	if _, err := service.Update(ctx, remote); !errors.Is(err, ErrInvalid) {
		t.Fatalf("disabled pool: %v", err)
	}
	if store.state.Version != 5 {
		t.Fatal("pool changed despite failed edit")
	}

	configured["pool"] = pool
	store = &memoryStore{connections: map[string]bool{connectionA: true}}
	service = newTestService(t, configured, store)
	remote.ExpectedVersion = 0
	if _, err := service.Create(ctx, remote); !errors.Is(err, ErrInvalid) {
		t.Fatalf("configured pool: %v", err)
	}
}

func TestLocalConfigOptions(t *testing.T) {
	store := &memoryStore{}
	svc := newTestService(t, nil, store)
	ctx := t.Context()
	change := Change{ID: "local", Config: codexConfig("")}
	for _, opts := range [][]ACPOption{
		{{ID: "a", Kind: "select", Value: false}},
		{{ID: "a", Kind: "future", Value: "x"}},
		{{ID: "a", Kind: "boolean", Value: "false"}},
		{{ID: "a", Kind: "boolean", Value: true}, {ID: "a", Kind: "select", Value: "max"}},
	} {
		change.Options = opts
		if _, err := svc.Create(ctx, change); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid options accepted: %v", err)
		}
	}
	change.Options = []ACPOption{{ID: "effort", Kind: "select", Value: "persistent"}, {ID: "speed", Kind: "boolean", Value: false}}
	if _, err := svc.Create(ctx, change); err != nil {
		t.Fatal(err)
	}
	change.Options[0].Value = "modified"
	compiled, err := svc.CompileCurrent(ctx, "local")
	if err != nil {
		t.Fatal(err)
	}
	change.Options = nil
	change.ExpectedVersion = 1
	if _, err := svc.Update(ctx, change); err != nil {
		t.Fatal(err)
	}
	item, version, err := svc.Get(ctx, "local")
	if err != nil || item.Revision.FormatVersion != StorageFormatVersionOptions || len(item.Revision.Definition.Options) != 2 || item.Revision.Definition.Options[0].Value != "persistent" {
		t.Fatalf("edit lost settings: %v", err)
	}
	change.ExpectedVersion = version
	change.SSHConnectionID = connectionB
	store.connections = map[string]bool{connectionB: true}
	if _, err := svc.Update(ctx, change); !errors.Is(err, ErrInvalid) {
		t.Fatalf("inherited options across target change: %v", err)
	}
	change.SSHConnectionID = ""
	change.Options = []ACPOption{}
	if _, err := svc.Update(ctx, change); err != nil {
		t.Fatal(err)
	}
	item, _, err = svc.Get(ctx, "local")
	if err != nil || len(item.Revision.Definition.Options) != 0 || item.Revision.FormatVersion != StorageFormatVersion {
		t.Fatalf("reset failed: %v", err)
	}
	restored, err := svc.Restore(ctx, compiled.Binding)
	if err != nil {
		t.Fatal(err)
	}
	if opts := restored.SessionOptions()["local"]; len(opts) != 2 || opts[0].Value != "persistent" || opts[1].BoolValue == nil || *opts[1].BoolValue {
		t.Fatal("lost historical recipe")
	}
}
