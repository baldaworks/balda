//go:build unit || (!integration && !e2e)

package agent

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/deliverycmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/providers"
	"github.com/baldaworks/runtime/v2/agentconfig"
	"github.com/baldaworks/runtime/v2/agentfactory"
	runtimeconfig "github.com/baldaworks/runtime/v2/appconfig"
	"github.com/baldaworks/runtime/v2/mcpregistry"
	"github.com/rs/zerolog"
	adkagent "google.golang.org/adk/v2/agent"
)

type providerStateFixture struct {
	state     providers.State
	readCalls int
}

func (s *providerStateFixture) Read(context.Context) (providers.State, error) {
	s.readCalls++
	return s.state, nil
}
func (s *providerStateFixture) Apply(context.Context, providers.Mutation) (providers.State, error) {
	return providers.State{}, errors.New("unexpected mutation")
}
func (s *providerStateFixture) Revisions(_ context.Context, refs []providers.RevisionRef) ([]providers.Revision, error) {
	result := make([]providers.Revision, 0, len(refs))
	for _, ref := range refs {
		found := false
		for _, revision := range s.state.Revisions {
			if revision.ProviderID == ref.ProviderID && revision.ID == ref.RevisionID {
				result = append(result, revision)
				found = true
			}
		}
		if !found {
			return nil, providers.ErrUnavailable
		}
	}
	return result, nil
}

func (*providerStateFixture) HasSSHConnection(context.Context, string) (bool, error) {
	return false, nil
}

func (s *providerStateFixture) ListRevisions(context.Context) ([]providers.Revision, error) {
	return append([]providers.Revision(nil), s.state.Revisions...), nil
}

type providerGraphCapture struct{ models []string }

type graphFactory struct {
	configs map[string]agentconfig.Config
	capture *providerGraphCapture
}

type sessionFailingGraphFactory struct {
	err error
}

func (f *sessionFailingGraphFactory) WithProviders(map[string]agentconfig.Config) ScopedRuntimeFactory {
	return f
}

func (f *sessionFailingGraphFactory) BuildScoped(_ context.Context, request agentfactory.BuildRequest, _ map[string][]string) (adkagent.Agent, error) {
	return adkagent.New(adkagent.Config{Name: request.Name, Description: request.Description})
}

func (f *sessionFailingGraphFactory) BuildSession(context.Context, agentfactory.BuildRequest, map[string][]string, string) (adkagent.Agent, error) {
	return nil, f.err
}

func (f *graphFactory) WithProviders(configs map[string]agentconfig.Config) ScopedRuntimeFactory {
	return &graphFactory{configs: maps.Clone(configs), capture: f.capture}
}

func (f *graphFactory) BuildScoped(_ context.Context, request agentfactory.BuildRequest, _ map[string][]string) (adkagent.Agent, error) {
	model := ""
	if cfg := f.configs[request.AgentID]; cfg.CodexACP != nil {
		model = cfg.CodexACP.Model
	}
	f.capture.models = append(f.capture.models, model)
	return adkagent.New(adkagent.Config{Name: request.Name, Description: request.Description})
}

func TestRuntimeManagerRefusesRestoreFallbackFromSSH(t *testing.T) {
	previous := `{"RootProviderID":"worker","Entries":[{"ProviderID":"worker","Source":"managed","RevisionID":"old"}],"Reproducible":false,"Warnings":["provider worker uses an external SSH agent"]}`
	store := &providerStateFixture{state: providers.State{
		Revisions: []providers.Revision{{
			ID: "old", ProviderID: "worker", DriverType: agentconfig.AgentTypeCodexACP, ContractVersion: 1,
			FormatVersion: providers.StorageFormatVersionSSH, Definition: providers.Definition{
				Config: agentconfig.Config{Type: agentconfig.AgentTypeCodexACP}, SSHConnectionID: "eac5149d-7062-442a-a7a5-93fdcacfce31",
			},
		}},
	}}
	configured := map[string]agentconfig.Config{
		"worker": {Type: agentconfig.AgentTypeCodexACP, CodexACP: &agentconfig.ACPConfig{Model: "local"}},
	}
	service := providers.New(configured, store, nil)
	builder := &Builder{scopedFactory: &graphFactory{}}
	for _, svc := range []*providers.Service{service, nil} {
		manager := &RuntimeManager{providerService: svc}
		request := SessionRuntimeRequest{FallbackFromBinding: &previous}
		if _, _, _, err := manager.resolveProviderGraph(t.Context(), builder, "worker", request); !errors.Is(err, providers.ErrUnavailable) {
			t.Fatalf("remote session moved to the local provider: %v", err)
		}
	}
	if _, _, _, err := (&RuntimeManager{providerService: service}).resolveProviderGraph(t.Context(), builder, "worker", SessionRuntimeRequest{}); err != nil {
		t.Fatalf("new local session blocked: %v", err)
	}
}

func TestRuntimeManagerPinsAndRestoresProviderGraph(t *testing.T) {
	now := time.Date(2026, 10, 19, 12, 0, 0, 0, time.UTC)
	oldReasoning := "high"
	revision := func(id, model, reasoning, mcp string) providers.Revision {
		return providers.Revision{ID: id, ProviderID: "managed", DriverType: agentconfig.AgentTypeCodexACP,
			ContractVersion: 1, FormatVersion: providers.StorageFormatVersion, CreatedAt: now,
			Definition: providers.Definition{Config: agentconfig.Config{
				Type: agentconfig.AgentTypeCodexACP, MCPServers: []string{mcp},
				CodexACP: &agentconfig.ACPConfig{Model: model, ReasoningEffort: reasoning},
			}, Reproducible: false}}
	}
	oldRevision := revision("old", "old-model", oldReasoning, "old-tools")
	newRevision := revision("new", "new-model", "low", "new-tools")
	store := &providerStateFixture{state: providers.State{
		DefaultImported: true, DefaultID: "managed",
		Records:   []providers.Record{{ID: "managed", CurrentRevisionID: oldRevision.ID, Enabled: true}},
		Revisions: []providers.Revision{oldRevision, newRevision},
	}}
	service := providers.New(map[string]agentconfig.Config{"second": {Type: agentconfig.AgentTypeCodexACP, CodexACP: &agentconfig.ACPConfig{Model: "second-model"}}}, store, nil)
	capture := &providerGraphCapture{}
	scoped := &graphFactory{capture: capture}
	builder := &Builder{
		factory:       &recordingRuntimeFactory{},
		scopedFactory: scoped,
		normaCfg: runtimeconfig.RuntimeConfig{Providers: map[string]agentconfig.Config{
			"managed": {Type: agentconfig.AgentTypeCodexACP, CodexACP: &agentconfig.ACPConfig{Model: "root-display-model"}},
		}},
	}
	binder := &recordingCapabilityBinder{binding: SessionCapabilityBinding{SnapshotID: "snapshot", Skills: SkillMetadataProjection{Snapshot: "snapshot"}}}
	manager := NewRuntimeManager(RuntimeManagerParams{
		Builder: builder, BaldaProviderID: "obsolete", WorkingDir: t.TempDir(), StateDir: t.TempDir(),
		CapabilityBinder: binder, ProviderService: service, MCPRegistry: mcpregistry.New(nil), Logger: zerolog.Nop(),
	})
	if store.readCalls != 0 {
		t.Fatalf("provider reads during construction = %d, want 0", store.readCalls)
	}

	fresh, err := manager.RuntimeForSession(t.Context(), SessionRuntimeRequest{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = fresh.Close() }()
	var binding providers.Binding
	if fresh.ProviderBindingJSON == "" || json.Unmarshal([]byte(fresh.ProviderBindingJSON), &binding) != nil || binding.Entries[0].RevisionID != "old" {
		t.Fatalf("fresh binding = %q", fresh.ProviderBindingJSON)
	}
	if fresh.RecipeModel != "old-model" {
		t.Fatalf("fresh recipe receipt = %q, want managed old-model", fresh.RecipeModel)
	}
	if metadata := fresh.PublicRuntimeMetadata; metadata.ProviderID != "managed" || metadata.ProviderType != agentconfig.AgentTypeCodexACP ||
		metadata.ReasoningEffort != oldReasoning || !slicesEqualStrings(metadata.MCPServers, []string{"balda", "old-tools"}) {
		t.Fatalf("fresh public runtime metadata = %+v", metadata)
	}

	store.state.Records[0].CurrentRevisionID = newRevision.ID
	current, err := manager.RuntimeForSession(t.Context(), SessionRuntimeRequest{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = current.Close() }()
	selectedBinding, selectedModel, err := manager.CurrentSessionProvider(t.Context())
	if err != nil || selectedBinding != current.ProviderBindingJSON || selectedModel != current.RecipeModel {
		t.Fatalf("active reset target = %q, %q, %v; want new session graph and model", selectedBinding, selectedModel, err)
	}
	if current.RecipeModel != "new-model" {
		t.Fatalf("current recipe receipt = %q, want managed new-model", current.RecipeModel)
	}
	if metadata := current.PublicRuntimeMetadata; metadata.ReasoningEffort != "low" ||
		!slicesEqualStrings(metadata.MCPServers, []string{"balda", "new-tools"}) {
		t.Fatalf("current public runtime metadata = %+v", metadata)
	}
	store.state.DefaultID = "second"
	switched, err := manager.RuntimeForSession(t.Context(), SessionRuntimeRequest{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = switched.Close() }()
	if switched.ProviderID != "second" || switched.RecipeModel != "second-model" || current.ProviderID != "managed" {
		t.Fatal("default replacement crossed session boundaries")
	}
	store.state.Records[0].Enabled = false
	restored, err := manager.RuntimeForSession(t.Context(), SessionRuntimeRequest{ProviderBindingJSON: fresh.ProviderBindingJSON})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = restored.Close() }()
	if restored.RecipeModel != "old-model" {
		t.Fatalf("restored recipe receipt = %q, want pinned old-model", restored.RecipeModel)
	}
	if metadata := restored.PublicRuntimeMetadata; metadata.ReasoningEffort != oldReasoning ||
		!slicesEqualStrings(metadata.MCPServers, []string{"balda", "old-tools"}) {
		t.Fatalf("restored public runtime metadata = %+v, want exact old binding receipt", metadata)
	}
	store.state.DefaultID = "managed"
	if _, err := manager.RuntimeForSession(t.Context(), SessionRuntimeRequest{}); !errors.Is(err, providers.ErrUnavailable) {
		t.Fatalf("disabled current graph error = %v", err)
	}
	if got, want := capture.models, []string{"old-model", "new-model", "second-model", "old-model"}; !slicesEqualStrings(got, want) {
		t.Fatalf("built models = %v, want %v", got, want)
	}
}

func TestRuntimeManagerPublicMetadataExcludesPrivateBoundRuntimeData(t *testing.T) {
	const (
		providerID        = "configured"
		bindingCanary     = "binding-private-canary"
		configCanary      = "config-private-canary"
		credentialCanary  = "credential-private-canary"
		urlCanary         = "https://url-private-canary.invalid/mcp"
		headerCanary      = "header-private-canary"
		snapshotCanary    = "snapshot-private-canary"
		publicMCPServerID = "public-tools"
	)
	reasoningEffort := "minimal"
	configured := map[string]agentconfig.Config{providerID: {
		Type: agentconfig.AgentTypeCodexACP, MCPServers: []string{publicMCPServerID}, SystemInstructions: configCanary,
		CodexACP: &agentconfig.ACPConfig{
			Model: "bound-model", ReasoningEffort: reasoningEffort, Env: map[string]string{"PRIVATE_TOKEN": credentialCanary},
		},
	}}
	store := &providerStateFixture{}
	service := providers.New(configured, store, nil)
	compiled, err := service.CompileCurrent(t.Context(), providerID)
	if err != nil {
		t.Fatal(err)
	}
	bindingJSON, err := json.Marshal(compiled.Binding)
	if err != nil {
		t.Fatal(err)
	}
	boundInput := strings.TrimSuffix(string(bindingJSON), "}") + `,"private_canary":"` + bindingCanary + `"}`

	capture := &providerGraphCapture{}
	builder := &Builder{
		factory:       &recordingRuntimeFactory{},
		scopedFactory: &graphFactory{capture: capture},
		normaCfg:      runtimeconfig.RuntimeConfig{Providers: configured},
	}
	binder := &recordingCapabilityBinder{binding: SessionCapabilityBinding{
		SnapshotID: snapshotCanary,
		Skills:     SkillMetadataProjection{Snapshot: snapshotCanary},
		ProviderMCPServerIDs: map[string][]string{
			providerID: {publicMCPServerID},
		},
		MCPServerPublicNames: map[string]string{publicMCPServerID: "knowl"},
	}}
	registry := mcpregistry.New(map[string]agentconfig.MCPServerConfig{
		publicMCPServerID: {
			Type: agentconfig.MCPServerTypeHTTP, URL: urlCanary,
			Headers: map[string]string{"Authorization": headerCanary},
		},
	})
	manager := NewRuntimeManager(RuntimeManagerParams{
		Builder: builder, BaldaProviderID: providerID, WorkingDir: t.TempDir(), StateDir: t.TempDir(),
		CapabilityBinder: binder, ProviderService: service, MCPRegistry: registry, Logger: zerolog.Nop(),
	})
	runtime, err := manager.RuntimeForSession(t.Context(), SessionRuntimeRequest{
		RuntimeSnapshotID: snapshotCanary, ProviderBindingJSON: boundInput,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = runtime.Close() })
	if runtime.RuntimeSnapshotID != snapshotCanary || !strings.Contains(boundInput, bindingCanary) {
		t.Fatalf("private fixture was not bound: snapshot=%q binding=%q", runtime.RuntimeSnapshotID, boundInput)
	}
	encoded, err := json.Marshal(runtime.PublicRuntimeMetadata)
	if err != nil {
		t.Fatal(err)
	}
	for _, canary := range []string{bindingCanary, configCanary, credentialCanary, urlCanary, headerCanary, snapshotCanary, publicMCPServerID} {
		if strings.Contains(string(encoded), canary) {
			t.Fatalf("public runtime metadata %q contains private canary %q", encoded, canary)
		}
	}
	if metadata := runtime.PublicRuntimeMetadata; metadata.ProviderID != providerID ||
		metadata.ProviderType != agentconfig.AgentTypeCodexACP || metadata.ReasoningEffort != reasoningEffort ||
		!slicesEqualStrings(metadata.MCPServers, []string{"balda", "knowl"}) {
		t.Fatalf("public runtime metadata = %+v", metadata)
	}
}

func TestRuntimeManagerReportsEmptyProviderAsUnavailable(t *testing.T) {
	manager := NewRuntimeManager(RuntimeManagerParams{
		Builder:     &Builder{},
		WorkingDir:  t.TempDir(),
		StateDir:    t.TempDir(),
		MCPRegistry: mcpregistry.New(nil),
		Logger:      zerolog.Nop(),
	})

	if _, err := manager.Runtime(t.Context()); !errors.Is(err, ErrProviderUnavailable) {
		t.Fatalf("Runtime() error = %v, want ErrProviderUnavailable", err)
	}
}

func TestRuntimeManagerDefersUnavailableManagedProviderUntilFirstUse(t *testing.T) {
	store := &providerStateFixture{state: providers.State{
		Records: []providers.Record{{ID: "managed", CurrentRevisionID: "deleted", Deleted: true}},
	}}
	manager := NewRuntimeManager(RuntimeManagerParams{
		Builder:         &Builder{scopedFactory: &graphFactory{capture: &providerGraphCapture{}}},
		BaldaProviderID: "managed",
		WorkingDir:      t.TempDir(),
		StateDir:        t.TempDir(),
		ProviderService: providers.New(nil, store, nil),
		MCPRegistry:     mcpregistry.New(nil),
		Logger:          zerolog.Nop(),
	})
	if store.readCalls != 0 {
		t.Fatalf("provider reads during construction = %d, want 0", store.readCalls)
	}

	_, err := manager.RuntimeForSession(t.Context(), SessionRuntimeRequest{})
	if !errors.Is(err, ErrProviderUnavailable) || !errors.Is(err, providers.ErrUnavailable) {
		t.Fatalf("RuntimeForSession() error = %v, want typed unavailable provider error", err)
	}
	if store.readCalls != 1 {
		t.Fatalf("provider reads after first use = %d, want 1", store.readCalls)
	}
}

func TestRuntimeManagerReportsSessionProviderLaunchFailureAsUnavailable(t *testing.T) {
	launchErr := errors.New("launch provider session")
	factory := &sessionFailingGraphFactory{err: launchErr}
	manager := NewRuntimeManager(RuntimeManagerParams{
		Builder: &Builder{
			factory:       &recordingRuntimeFactory{},
			scopedFactory: factory,
		},
		BaldaProviderID: "configured",
		WorkingDir:      t.TempDir(),
		StateDir:        t.TempDir(),
		CapabilityBinder: &recordingCapabilityBinder{binding: SessionCapabilityBinding{
			SnapshotID: "snapshot",
			Skills:     SkillMetadataProjection{Snapshot: "snapshot"},
		}},
		MCPRegistry: mcpregistry.New(nil),
		Logger:      zerolog.Nop(),
	})

	if err := manager.EnsureProviderAvailable(t.Context()); err != nil {
		t.Fatalf("EnsureProviderAvailable() error = %v, want app runtime available", err)
	}
	_, err := manager.RuntimeForSession(t.Context(), SessionRuntimeRequest{
		Locator:        deliverycmd.Locator{ChannelType: "telegram", AddressKey: "1:0", SessionID: "tg-1-0"},
		UserID:         "telegram:1",
		AgentSessionID: "tg-1-0",
	})
	if !errors.Is(err, ErrProviderUnavailable) || !errors.Is(err, launchErr) {
		t.Fatalf("RuntimeForSession() error = %v, want typed provider launch failure", err)
	}
}

func TestRuntimeManagerBuildsTargetProviderPreservingSnapshotAndRejectingOverride(t *testing.T) {
	now := time.Date(2026, 12, 23, 2, 0, 0, 0, time.UTC)
	revA := providers.Revision{
		ID: "rev-a", ProviderID: "provider-a", DriverType: agentconfig.AgentTypeCodexACP,
		ContractVersion: 1, FormatVersion: providers.StorageFormatVersion, CreatedAt: now,
		Definition: providers.Definition{Config: agentconfig.Config{
			Type: agentconfig.AgentTypeCodexACP, CodexACP: &agentconfig.ACPConfig{Model: "model-a"},
		}, Reproducible: true},
	}
	revB := providers.Revision{
		ID: "rev-b", ProviderID: "provider-b", DriverType: agentconfig.AgentTypeCodexACP,
		ContractVersion: 1, FormatVersion: providers.StorageFormatVersion, CreatedAt: now,
		Definition: providers.Definition{Config: agentconfig.Config{
			Type: agentconfig.AgentTypeCodexACP, CodexACP: &agentconfig.ACPConfig{Model: "model-b"},
		}, Reproducible: true},
	}
	store := &providerStateFixture{state: providers.State{
		Records: []providers.Record{
			{ID: "provider-a", CurrentRevisionID: revA.ID, Enabled: true},
			{ID: "provider-b", CurrentRevisionID: revB.ID, Enabled: true},
		},
		Revisions: []providers.Revision{revA, revB},
	}}
	service := providers.New(nil, store, nil)
	capture := &providerGraphCapture{}
	builder := &Builder{
		factory:       &recordingRuntimeFactory{},
		scopedFactory: &graphFactory{capture: capture},
		normaCfg: runtimeconfig.RuntimeConfig{Providers: map[string]agentconfig.Config{
			"provider-a": {Type: agentconfig.AgentTypeCodexACP, CodexACP: &agentconfig.ACPConfig{Model: "model-a"}},
		}},
	}
	binder := &recordingCapabilityBinder{binding: SessionCapabilityBinding{
		SnapshotID: "snapshot-keep",
		Skills:     SkillMetadataProjection{Snapshot: "snapshot-keep"},
	}}
	manager := NewRuntimeManager(RuntimeManagerParams{
		Builder: builder, BaldaProviderID: "provider-a", WorkingDir: t.TempDir(), StateDir: t.TempDir(),
		CapabilityBinder: binder, MCPRegistry: mcpregistry.New(nil), ProviderService: service, Logger: zerolog.Nop(),
	})

	override := "carried-override"
	if _, err := manager.BuildUnpublishedSessionRuntime(t.Context(), SessionRuntimeRequest{
		Locator: deliverycmd.Locator{ChannelType: "telegram", AddressKey: "1:0", SessionID: "tg-1-0"},
		UserID:  "telegram:1", AgentSessionID: "tg-1-0", RuntimeSnapshotID: "snapshot-keep",
		TargetProviderID: "provider-b", ModelOverride: &override,
	}); err == nil {
		t.Fatal("BuildUnpublishedSessionRuntime() with TargetProviderID and ModelOverride succeeded, want error")
	}

	if _, err := manager.BuildUnpublishedSessionRuntime(t.Context(), SessionRuntimeRequest{
		Locator: deliverycmd.Locator{ChannelType: "telegram", AddressKey: "1:0", SessionID: "tg-1-0"},
		UserID:  "telegram:1", AgentSessionID: "tg-1-0", RuntimeSnapshotID: "snapshot-keep",
		TargetProviderID: "provider-b", ProviderBindingJSON: `{"RootProviderID":"provider-a"}`,
	}); err == nil {
		t.Fatal("BuildUnpublishedSessionRuntime() with TargetProviderID and ProviderBindingJSON succeeded, want error")
	}

	candidate, err := manager.BuildUnpublishedSessionRuntime(t.Context(), SessionRuntimeRequest{
		Locator: deliverycmd.Locator{ChannelType: "telegram", AddressKey: "1:0", SessionID: "tg-1-0"},
		UserID:  "telegram:1", AgentSessionID: "tg-1-0", RuntimeSnapshotID: "snapshot-keep",
		TargetProviderID: "provider-b",
	})
	if err != nil {
		t.Fatalf("BuildUnpublishedSessionRuntime(target=provider-b) error = %v", err)
	}
	defer func() { _ = candidate.Abort(t.Context()) }()
	rt := candidate.Runtime()
	if rt.ProviderID != "provider-b" || rt.RuntimeSnapshotID != "snapshot-keep" || rt.RecipeModel != "model-b" {
		t.Fatalf("candidate runtime = provider %q snapshot %q recipe %q, want provider-b/snapshot-keep/model-b",
			rt.ProviderID, rt.RuntimeSnapshotID, rt.RecipeModel)
	}
	if !strings.Contains(rt.ProviderBindingJSON, `"RootProviderID":"provider-b"`) {
		t.Fatalf("candidate ProviderBindingJSON = %q, want provider-b binding", rt.ProviderBindingJSON)
	}
}

func slicesEqualStrings(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}
