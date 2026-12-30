//go:build unit || (!integration && !e2e)

package agent

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/acplaunch"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliverycmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/providers"
	"github.com/baldaworks/runtime/v2/agentconfig"
	"github.com/baldaworks/runtime/v2/agentfactory"
	"github.com/baldaworks/runtime/v2/agentproduct"
	"github.com/baldaworks/runtime/v2/mcpregistry"
	"github.com/rs/zerolog"
	adksession "google.golang.org/adk/v2/session"
)

const sshFixtureID = "4b3e41f2-cd4e-4cf7-a66d-c253c086cc38"

type sshProviderFixture struct {
	providerStateFixture
	active bool
}

func (s *sshProviderFixture) HasSSHConnection(_ context.Context, id string) (bool, error) {
	return id == sshFixtureID && s.active, nil
}

type sshFactoryFixture struct {
	product func(agentfactory.BuildRequest) (*RuntimeProduct, error)
	graphFactory
	required    bool
	directories int
	builds      []agentfactory.BuildRequest
}

func (f *sshFactoryFixture) CheckSSHPolicy(context.Context, string) error {
	if f.required {
		return ErrSSHLocalPolicy
	}
	return nil
}

func (f *sshFactoryFixture) WorkingDirectory(_ context.Context, id string) (string, error) {
	f.directories++
	if id != sshFixtureID {
		return "", ErrProviderUnavailable
	}
	return "/remote/home", nil
}

func (*sshFactoryFixture) Dial(context.Context, string, string, acplaunch.Target) (io.ReadWriteCloser, error) {
	return sshTestStream{}, nil
}

func (f *sshFactoryFixture) BuildSSHProduct(_ context.Context, r agentfactory.BuildRequest, driver string, remaining time.Duration) (*RuntimeProduct, error) {
	if driver == agentconfig.AgentTypeOpenCodeACP && remaining > 0 && remaining <= time.Minute {
		f.builds = append(f.builds, r)
		if f.product != nil {
			return f.product(r)
		}
	}
	return nil, ErrProviderUnavailable
}

func sshManagerFixture(t *testing.T) (*RuntimeManager, *sshProviderFixture, *sshFactoryFixture) {
	t.Helper()
	store := &sshProviderFixture{active: true}
	for _, id := range []string{"alpha", "beta"} {
		store.state.Records = append(store.state.Records, providers.Record{ID: id, Enabled: true, CurrentRevisionID: "v1"})
		store.state.Revisions = append(store.state.Revisions, providers.Revision{
			ProviderID: id, ID: "v1", DriverType: agentconfig.AgentTypeOpenCodeACP, FormatVersion: providers.StorageFormatVersionSSH, ContractVersion: 1,
			Definition: providers.Definition{SSHConnectionID: sshFixtureID, Config: agentconfig.Config{Type: agentconfig.AgentTypeOpenCodeACP}},
		})
	}
	factory := &sshFactoryFixture{}
	builder := &Builder{
		scopedFactory: factory, workingDir: "/local/secret",
		baldaGlobalInstruction: "Use {cwd}", sessionSvc: adksession.InMemoryService(),
		sshRuntime: SSHRuntime{Access: factory, StartupTimeout: time.Minute},
	}
	binder := &recordingCapabilityBinder{binding: SessionCapabilityBinding{SnapshotID: "snapshot", Skills: SkillMetadataProjection{Snapshot: "snapshot", Skills: []SkillPromptMetadata{{Description: "local-skill-secret"}}}}}
	manager := NewRuntimeManager(RuntimeManagerParams{
		Builder: builder, BaldaProviderID: "alpha", WorkingDir: "/local/secret", StateDir: t.TempDir(),
		BaldaMCPServerIDs: []string{"balda"}, ProviderService: providers.New(nil, store, nil),
		CapabilityBinder: binder, SessionMCPBinder: &recordingSessionMCPBinder{}, MCPRegistry: mcpregistry.New(nil), Logger: zerolog.Nop(),
	})
	t.Cleanup(func() {
		if err := manager.Stop(context.Background()); err != nil {
			t.Error(err)
		}
	})
	return manager, store, factory
}

func TestSSHRuntimePinsIdentityWithoutLocalCapabilities(t *testing.T) {
	ctx := t.Context()
	manager, store, factory := sshManagerFixture(t)
	store.state.Revisions[0].FormatVersion = providers.StorageFormatVersionSSHOptions
	store.state.Revisions[0].Definition.Options = []providers.ACPOption{{ID: "speed", Kind: "boolean", Value: false}}
	root, err := manager.Runtime(ctx)
	if err != nil {
		t.Fatal(err)
	}
	binding, model, err := manager.CurrentSessionProvider(ctx)
	if err != nil || model != "" || binding != root.ProviderBindingJSON {
		t.Fatalf("passive selection %v", err)
	}
	restore := func(id, binding, target string) *BuiltRuntime {
		t.Helper()
		r, err := manager.RuntimeForSession(ctx, SessionRuntimeRequest{
			Locator: deliverycmd.Locator{SessionID: id}, ProviderBindingJSON: binding, TargetProviderID: target,
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(r.PublicRuntimeMetadata.MCPServers) != 0 || r.runnerScope.Enabled || r.SessionControl == nil {
			t.Fatal("unexpected SSH tool or control projection")
		}
		return r
	}
	first := restore("one", binding, "")
	second := restore("two", "", "beta")
	next := store.state.Revisions[0]
	next.ID = "v2"
	store.state.Records[0].CurrentRevisionID = next.ID
	store.state.Revisions = append(store.state.Revisions, next)
	latest := restore("three", "", "alpha")
	if first.Agent.Name() != root.Agent.Name() || first.Agent.Name() == second.Agent.Name() || first.Agent.Name() == latest.Agent.Name() {
		t.Fatalf("unexpected identity: %q, %q, %q", first.Agent.Name(), second.Agent.Name(), latest.Agent.Name())
	}
	if factory.directories != 0 || len(factory.builds) != 0 || len(manager.sessionMCPBinder.(*recordingSessionMCPBinder).requests) != 0 {
		t.Fatal("passive construction touched SSH or registered host MCP")
	}
	for _, request := range manager.capabilityBinder.(*recordingCapabilityBinder).requests {
		if !request.SSHProvider || len(request.ProviderConfigs) > 0 {
			t.Fatal("local catalog selection for SSH")
		}
	}
	sess, err := first.SessionSvc.Create(ctx, &adksession.CreateRequest{AppName: first.AppName, UserID: "user", SessionID: "one"})
	if err != nil {
		t.Fatal(err)
	}
	first.SessionControl.Inspect(ctx, sess.Session)
	if factory.directories != 1 || len(factory.builds) != 1 {
		t.Fatal("expected one cold inspection")
	}
	r := factory.builds[0]
	if opts := r.ACPOptions["alpha"]; len(opts) != 1 || opts[0].ID != "speed" || opts[0].BoolValue == nil || *opts[0].BoolValue {
		t.Fatal("missing SSH options")
	}
	if r.ACPDial == nil || r.WorkingDirectory != "/remote/home" || r.AgentID != "alpha" || r.Name != first.Agent.Name() || r.GlobalInstruction != "Use /remote/home" || len(r.MCPServerIDs) > 0 || strings.Contains(r.Instruction, "secret") || !strings.Contains(r.Instruction, "/remote/home") {
		t.Fatal("wrong SSH build request")
	}
	store.active = false
	second.SessionControl.Inspect(ctx, sess.Session)
	if factory.directories != 1 || len(factory.builds) != 1 {
		t.Fatal("revoked assignment reached SSH")
	}
}

type changeSSHControl struct{ productTestControl }

func (*changeSSHControl) ChangeModel(_ context.Context, _ adksession.Session, model string) agentproduct.ModelChange {
	if model == "rejected" {
		return agentproduct.ModelChange{Status: agentproduct.ModelChangeFailed}
	}
	return agentproduct.ModelChange{Status: agentproduct.ModelApplied, EffectiveModel: model}
}

func TestSSHRuntimeReconnectUsesLastConfirmedModel(t *testing.T) {
	manager, _, factory := sshManagerFixture(t)
	model := "initial"
	var stream io.ReadWriteCloser
	factory.product = func(r agentfactory.BuildRequest) (*RuntimeProduct, error) {
		var err error
		stream, err = r.ACPDial(t.Context())
		if err != nil {
			return nil, err
		}
		return NewRuntimeProduct(mustProductTestAgent(t, r.Name), &changeSSHControl{}, nil)
	}
	r, err := manager.RuntimeForSession(t.Context(), SessionRuntimeRequest{ModelOverride: &model, Locator: deliverycmd.Locator{SessionID: "one"}})
	if err != nil {
		t.Fatal(err)
	}
	_, sess := sshTestSession(t)
	if got := r.SessionControl.ChangeModel(t.Context(), sess, "selected"); got.Status != agentproduct.ModelApplied {
		t.Fatal(got)
	}
	if got := r.SessionControl.ChangeModel(t.Context(), sess, "rejected"); got.Status != agentproduct.ModelChangeFailed {
		t.Fatal(got)
	}
	if err := stream.Close(); err != nil {
		t.Fatal(err)
	}
	if got := r.SessionControl.Inspect(t.Context(), sess); got.Status != agentproduct.ControlReady {
		t.Fatal(got)
	}
	defer func() { _ = stream.Close() }()
	if len(factory.builds) != 2 || *factory.builds[0].ModelOverride != "initial" || *factory.builds[1].ModelOverride != "selected" || factory.builds[0].Name != factory.builds[1].Name {
		t.Fatal("reconnect lost the last confirmed model or changed identity")
	}
}

func TestSSHRuntimeRejectsRetainedProjectWithoutWorkspaceDefault(t *testing.T) {
	manager, _, factory := sshManagerFixture(t)
	_, err := manager.RuntimeForSession(t.Context(), SessionRuntimeRequest{ProjectWorkspace: true, WorkspaceDir: "/project"})
	if !errors.Is(err, ErrSSHWorkspace) || factory.directories != 0 {
		t.Fatalf("project guard = %v", err)
	}
}

func TestSSHRuntimeRejectsLocalPolicyBeforeNetwork(t *testing.T) {
	for name, configure := range map[string]func(*RuntimeManager, *sshFactoryFixture){
		"workspace":     func(m *RuntimeManager, _ *sshFactoryFixture) { m.workspaceEnabled = true },
		"mandatory MCP": func(m *RuntimeManager, _ *sshFactoryFixture) { m.baldaMCPServerIDs = []string{"required"} },
		"catalog requirement": func(m *RuntimeManager, _ *sshFactoryFixture) {
			m.capabilityBinder.(*recordingCapabilityBinder).binding.MCPServerIDs = []string{"required"}
		},
		"hook":                   func(_ *RuntimeManager, f *sshFactoryFixture) { f.required = true },
		"state interpolation":    func(m *RuntimeManager, _ *sshFactoryFixture) { m.builder.baldaGlobalInstruction = "{user:private}" },
		"artifact interpolation": func(m *RuntimeManager, _ *sshFactoryFixture) { m.builder.baldaGlobalInstruction = "{artifact:secret}" },
		"missing access":         func(m *RuntimeManager, _ *sshFactoryFixture) { m.builder.sshRuntime.Access = nil },
	} {
		t.Run(name, func(t *testing.T) {
			manager, _, factory := sshManagerFixture(t)
			configure(manager, factory)
			if _, err := manager.RuntimeForSession(t.Context(), SessionRuntimeRequest{TargetProviderID: "beta"}); err == nil {
				t.Fatal("target accepted")
			}
			if _, err := manager.Runtime(t.Context()); err == nil {
				t.Fatal("default accepted")
			}
			if factory.directories != 0 || len(factory.builds) > 0 {
				t.Fatal("policy failure reached SSH")
			}
		})
	}
}
