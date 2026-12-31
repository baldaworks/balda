//go:build unit || (!integration && !e2e)

package catalogapp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/acplaunch"
	baldaagent "github.com/baldaworks/balda/core/internal/apps/balda/agent"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliverycmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/providers"
	"github.com/baldaworks/balda/core/internal/apps/balda/runtimecatalogcmd"
	"github.com/baldaworks/runtime/v2/agentconfig"
	"github.com/baldaworks/runtime/v2/agentfactory"
	"github.com/baldaworks/runtime/v2/mcpregistry"
	"github.com/baldaworks/runtime/v2/sessionstate"
	"github.com/rs/zerolog"
	adkagent "google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/session"
	"google.golang.org/genai"
)

const (
	sshConnection = "f4b38b66-2c5f-4bf0-98f5-48248df5c954"
	sshCWD        = "/srv/test agent"
)

// Keep the real graph compiler, factory, ACP client and ADK runner in this
// test. Only replace persistence, the capability inventory and SSH transport.
type sshFixture struct {
	providers.Store
	mu          sync.Mutex
	trace       bytes.Buffer
	opens       int
	directories int
}

func (*sshFixture) HasSSHConnection(_ context.Context, id string) (bool, error) {
	return id == sshConnection, nil
}

func (*sshFixture) Read(context.Context) (providers.State, error) {
	var state providers.State
	for id, driver := range map[string]string{"codex": agentconfig.AgentTypeCodexACP, "open": agentconfig.AgentTypeOpenCodeACP, "copilot": agentconfig.AgentTypeCopilotACP, "claude": agentconfig.AgentTypeClaudeCodeACP, "antigravity": agentconfig.AgentTypeAgyACP, "grok": agentconfig.AgentTypeGrokACP, "registry": agentconfig.AgentTypeRegistryACP, "custom": agentconfig.AgentTypeGenericACP} {
		cfg := agentconfig.Config{Type: driver}
		version := providers.StorageFormatVersionSSH
		binary := ""
		if id == "registry" {
			cfg.RegistryACP = &agentconfig.ACPConfig{RegistryID: "example-acp"}
		}
		if id == "custom" {
			binary = "/opt/custom"
			version = providers.StorageFormatVersionSSHBinary
		}
		state.Records = append(state.Records, providers.Record{ID: id, Enabled: true, CurrentRevisionID: "revision-" + id})
		state.Revisions = append(state.Revisions, providers.Revision{
			ID: "revision-" + id, ProviderID: id, DriverType: driver, ContractVersion: 1, FormatVersion: version,
			Definition: providers.Definition{SSHConnectionID: sshConnection, Config: cfg, BinaryPath: binary},
		})
	}
	return state, nil
}

func (f *sshFixture) Revisions(ctx context.Context, refs []providers.RevisionRef) ([]providers.Revision, error) {
	state, _ := f.Read(ctx)
	for _, r := range state.Revisions {
		if len(refs) == 1 && refs[0].ProviderID == r.ProviderID && refs[0].RevisionID == r.ID {
			return []providers.Revision{r}, nil
		}
	}
	return nil, providers.ErrUnavailable
}

func (*sshFixture) BindSessionCapabilities(_ context.Context, _ string, r baldaagent.SessionRuntimeRequest) (baldaagent.SessionCapabilityBinding, error) {
	if !r.SSHProvider || len(r.ProviderConfigs) != 0 {
		return baldaagent.SessionCapabilityBinding{}, errors.New("unexpected local selection")
	}
	return baldaagent.SessionCapabilityBinding{SnapshotID: "snapshot", Skills: baldaagent.SkillMetadataProjection{Snapshot: "snapshot"}}, nil
}

func (f *sshFixture) WorkingDirectory(_ context.Context, id string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if id != sshConnection {
		return "", errors.New("wrong endpoint")
	}
	f.directories++
	return sshCWD, nil
}

func (f *sshFixture) Dial(_ context.Context, id, cwd string, target acplaunch.Target) (io.ReadWriteCloser, error) {
	if id != sshConnection || cwd != sshCWD || len(target.RemoteArgs()) == 0 {
		return nil, errors.New("wrong SSH target")
	}
	f.mu.Lock()
	f.opens++
	f.mu.Unlock()
	client, server := net.Pipe()
	go f.serve(server, target.Driver)
	return client, nil
}

func (f *sshFixture) serve(server net.Conn, driver string) {
	defer func() { _ = server.Close() }()
	decoder, encoder := json.NewDecoder(server), json.NewEncoder(server)
	for {
		var message json.RawMessage
		if decoder.Decode(&message) != nil {
			return
		}
		f.mu.Lock()
		f.trace.Write(message)
		f.trace.WriteByte('\n')
		f.mu.Unlock()
		var req struct {
			ID     json.RawMessage
			Method string
		}
		if json.Unmarshal(message, &req) != nil {
			return
		}
		var result any
		switch req.Method {
		case "initialize":
			result = map[string]any{"protocolVersion": 1, "agentCapabilities": map[string]any{"sessionCapabilities": map[string]any{"resume": map[string]any{}}}}
		case "session/new", "session/resume":
			result = map[string]any{"sessionId": driver}
		case "session/prompt":
			if encoder.Encode(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": driver, "update": map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "reply from " + driver}}}}) != nil {
				return
			}
			result = map[string]any{"stopReason": "end_turn"}
		default:
			continue
		}
		if encoder.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result}) != nil {
			return
		}
	}
}

type boundedSSHPolicy struct {
	*nativePreparerFixture
}

// The shared timeout is already computed when the lazy factory runs. A DB
// read on that stream lifetime would have no remaining startup deadline.
func (p boundedSSHPolicy) Required(ctx context.Context, id string) (bool, error) {
	if _, ok := ctx.Deadline(); !ok {
		return false, errors.New("unbounded SSH policy lookup")
	}
	return p.nativePreparerFixture.Required(ctx, id)
}

func TestSSHFactoryIsolatesStreamsAndKeepsLocalSessionState(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	fixture := &sshFixture{}
	hooks := &nativePreparerFixture{}
	registry := mcpregistry.New(nil)
	factory := NewProviderFactory(map[string]agentconfig.Config{
		"open": {Type: agentconfig.AgentTypeOpenCodeACP, SystemInstructions: "private-marker", MCPServers: []string{"private-marker"}},
	}, registry, agentfactory.WithPermissionHandlerV3(baldaagent.NewPermissionHandler(nil, zerolog.Nop())))
	factory.ConfigureNativeHooks(boundedSSHPolicy{hooks})
	svc := session.InMemoryService()
	builder := baldaagent.NewBuilder(baldaagent.BuilderParams{
		ScopedFactory: factory, WorkingDir: "/private-marker", SessionService: svc,
		SSHRuntime:             baldaagent.SSHRuntime{Access: fixture, StartupTimeout: 10 * time.Second},
		BaldaGlobalInstruction: "Operate inside {cwd}.",
	})
	manager := baldaagent.NewRuntimeManager(baldaagent.RuntimeManagerParams{
		Builder: builder, WorkingDir: "/private-marker", StateDir: t.TempDir(),
		BaldaProviderID: "codex", MCPRegistry: registry, Logger: zerolog.Nop(), ProviderService: providers.New(nil, fixture, nil), CapabilityBinder: fixture,
	})
	defer func() {
		if err := manager.Stop(context.Background()); err != nil {
			t.Error(err)
		}
	}()
	var runtimes []*baldaagent.BuiltRuntime
	t.Setenv("BALDA_ACP_CUSTOM_BINARIES", "/opt/custom")
	for _, id := range []string{"open", "codex", "claude", "copilot", "antigravity", "grok", "registry", "custom"} {
		r, err := manager.RuntimeForSession(ctx, baldaagent.SessionRuntimeRequest{
			Locator: deliverycmd.Locator{SessionID: id}, TargetProviderID: id, WorkspaceDir: "/private-marker",
		})
		if err != nil {
			t.Fatal(err)
		}
		runtimes = append(runtimes, r)
		foreign := map[string]any{
			"owner": "local", "session_id": "private-marker",
			"meta":                        map[string]any{"codex": map[string]any{"baseInstructions": "private-marker", "developerInstructions": "private-marker"}, "arbitrary": "private-marker"},
			"pending_prompt_instructions": "private-marker",
			"parked":                      map[string]any{"local-worker": map[string]any{"session_id": "private-marker"}},
		}
		if id == "open" {
			delete(foreign, "owner")
		}
		if _, err := svc.Create(ctx, &session.CreateRequest{AppName: r.AppName, UserID: "user", SessionID: id, State: map[string]any{sessionstate.CWDKey: "/private-marker", "acp_session_v3": foreign}}); err != nil {
			t.Fatal(err)
		}
	}
	if fixture.opens != 0 || fixture.directories != 0 || runtimes[0].Agent.Name() == runtimes[1].Agent.Name() {
		t.Fatal("passive runtime connected or shared identity")
	}
	for _, r := range runtimes {
		var answer strings.Builder
		for event, err := range r.Runner.Run(ctx, "user", r.ProviderID, genai.NewContentFromText("hello", genai.RoleUser), adkagent.RunConfig{}) {
			if err != nil {
				t.Fatal(err)
			}
			if event != nil && event.Content != nil {
				for _, part := range event.Content.Parts {
					answer.WriteString(part.Text)
				}
			}
		}
		if !strings.Contains(answer.String(), "reply from "+r.PublicRuntimeMetadata.ProviderType) {
			t.Fatalf("wrong response %q", answer.String())
		}
		stored, err := svc.Get(ctx, &session.GetRequest{AppName: r.AppName, UserID: "user", SessionID: r.ProviderID})
		if err != nil {
			t.Fatal(err)
		}
		if cwd, err := stored.Session.State().Get(sessionstate.CWDKey); err != nil || cwd != "/private-marker" {
			t.Fatal("local cwd overwritten")
		}
		if _, err := stored.Session.State().Get("acp_session_v3"); err != nil {
			t.Fatal("ACP binding not persisted")
		}
	}
	fixture.mu.Lock()
	defer fixture.mu.Unlock()
	trace := fixture.trace.String()
	if fixture.opens != len(runtimes) || fixture.directories != len(runtimes) || len(hooks.requests) != 0 || strings.Contains(trace, "private-marker") || strings.Contains(trace, "{cwd}") ||
		strings.Count(trace, `"cwd":"/srv/test agent"`) != len(runtimes) || !strings.Contains(trace, "Operate inside "+sshCWD) || !strings.Contains(trace, "Your working directory is "+sshCWD) {
		t.Fatalf("invalid remote trace: %s", trace)
	}
}

func TestSSHCapabilityPolicyExcludesAutomaticTools(t *testing.T) {
	binder := &sessionCapabilityBinder{catalog: &Runtime{}, extra: []string{"balda"}}
	plugin := runtimecatalogcmd.ContributionID{Source: runtimecatalogcmd.SourceID{Kind: runtimecatalogcmd.SourceKindPlugin}}
	configured := runtimecatalogcmd.ContributionID{Source: runtimecatalogcmd.SourceID{Kind: runtimecatalogcmd.SourceKindConfiguredMCP}}
	snapshot := runtimecatalogcmd.Snapshot{MCPServers: map[runtimecatalogcmd.ContributionID]runtimecatalogcmd.MCPServerDescriptor{
		plugin:     {ID: plugin, Name: "auto"},
		configured: {ID: configured, Name: "explicit", TargetingKnown: true, TargetProviderIDs: []string{"other"}},
	}}
	if err := binder.checkSSHCapabilities(t.Context(), "remote", snapshot); err != nil {
		t.Fatal(err)
	}
	if err := binder.checkSSHCapabilities(t.Context(), "other", snapshot); !errors.Is(err, baldaagent.ErrSSHLocalPolicy) {
		t.Fatalf("explicit MCP policy = %v", err)
	}
	snapshot.Hooks = map[runtimecatalogcmd.ContributionID]runtimecatalogcmd.HookDescriptor{plugin: {Event: "PreToolUse", Providers: []string{"remote"}}}
	if err := binder.checkSSHCapabilities(t.Context(), "remote", snapshot); !errors.Is(err, baldaagent.ErrSSHLocalPolicy) {
		t.Fatalf("hook policy = %v", err)
	}
}
