//go:build integration

package sessionapp

import (
	"bufio"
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
	"github.com/baldaworks/balda/core/internal/apps/balda/actors"
	baldaagent "github.com/baldaworks/balda/core/internal/apps/balda/agent"
	"github.com/baldaworks/balda/core/internal/apps/balda/modelapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/providerapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/providers"
	baldasession "github.com/baldaworks/balda/core/internal/apps/balda/session"
	baldastate "github.com/baldaworks/balda/core/internal/apps/balda/state"
	"github.com/baldaworks/balda/core/internal/apps/balda/statetest"
	"github.com/baldaworks/runtime/v2/agentconfig"
	"github.com/baldaworks/runtime/v2/agentfactory"
	"github.com/baldaworks/runtime/v2/mcpregistry"
	"github.com/baldaworks/runtime/v2/sessionstate"
	"github.com/google/uuid"
	"github.com/rs/zerolog"
	adkagent "google.golang.org/adk/v2/agent"
	adksession "google.golang.org/adk/v2/session"
	"google.golang.org/genai"
)

const (
	sshEast = "f4b38b66-2c5f-4bf0-98f5-48248df5c954"
	sshWest = "d67086cd-6708-43b6-9b67-7dec66360d81"
)

// Only the SSH stream and provider inventory are simulated. Requests use the
// real queue, SQLite operations, manager, exact bindings, ADK and ACP client.
type sshHosts struct {
	providers.Store
	mu          sync.Mutex
	trace       []string
	wire        strings.Builder
	directories map[string]string
	disconnect  bool
	recipe      string
}

func (h *sshHosts) HasSSHConnection(_ context.Context, id string) (bool, error) {
	_, ok := h.directories[id]
	return ok, nil
}

func (h *sshHosts) Read(context.Context) (providers.State, error) {
	var state providers.State
	for name, connection := range map[string]string{"east": sshEast, "west": sshWest} {
		const driver = agentconfig.AgentTypeCodexACP
		state.Records = append(state.Records, providers.Record{ID: name, Enabled: true, CurrentRevisionID: "revision-" + name})
		state.Revisions = append(state.Revisions, providers.Revision{
			ID: "revision-" + name, ProviderID: name, DriverType: driver, ContractVersion: 1, FormatVersion: providers.StorageFormatVersionSSH,
			Definition: providers.Definition{SSHConnectionID: connection, Config: agentconfig.Config{Type: driver}},
		})
		if h.recipe != "" {
			r := &state.Revisions[len(state.Revisions)-1]
			r.FormatVersion = providers.StorageFormatVersionSSHOptions
			r.Definition.Options = []providers.ACPOption{{ID: "model", Kind: "select", Value: h.recipe}}
		}
	}
	return state, nil
}

func (h *sshHosts) Revisions(ctx context.Context, refs []providers.RevisionRef) ([]providers.Revision, error) {
	if len(refs) == 0 {
		return nil, nil
	}
	state, _ := h.Read(ctx)
	for _, r := range state.Revisions {
		if len(refs) == 1 && refs[0].ProviderID == r.ProviderID && refs[0].RevisionID == r.ID {
			return []providers.Revision{r}, nil
		}
	}
	return nil, providers.ErrUnavailable
}

func (h *sshHosts) WorkingDirectory(_ context.Context, id string) (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.trace = append(h.trace, "directory "+id)
	return h.directories[id], nil
}

func (h *sshHosts) Dial(_ context.Context, id, cwd string, target acplaunch.Target) (io.ReadWriteCloser, error) {
	if target.Driver != agentconfig.AgentTypeCodexACP || cwd == "" || cwd != h.directories[id] {
		return nil, errors.New("wrong SSH destination")
	}
	client, server := net.Pipe()
	go h.serve(server, id)
	return client, nil
}

func (h *sshHosts) log() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return strings.Join(h.trace, "\n")
}

func (h *sshHosts) messages() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.wire.String()
}

func (h *sshHosts) serve(conn net.Conn, id string) {
	defer func() { _ = conn.Close() }()
	in, out := bufio.NewScanner(conn), json.NewEncoder(conn)
	model := "alpha"
	options := func() any {
		return []any{map[string]any{"id": "model", "category": "model", "name": "Model", "type": "select", "currentValue": model,
			"options": []any{map[string]string{"value": "alpha", "name": "Alpha"}, map[string]string{"value": "beta", "name": "Beta"}}}}
	}
	sessionID := "native-" + id
	for {
		var req struct {
			ID     json.RawMessage
			Method string
			Params struct{ CWD, SessionID, Value string }
		}
		if !in.Scan() || json.Unmarshal(in.Bytes(), &req) != nil {
			return
		}
		h.mu.Lock()
		h.trace = append(h.trace, id+" "+req.Method+" "+req.Params.CWD+" "+req.Params.SessionID+" "+req.Params.Value)
		h.wire.Write(in.Bytes())
		drop := req.Method == "session/prompt" && h.disconnect
		if drop {
			h.disconnect = false
		}
		h.mu.Unlock()
		if drop {
			return
		}
		var result any
		switch req.Method {
		case "initialize":
			result = map[string]any{"protocolVersion": 1, "agentCapabilities": map[string]any{"sessionCapabilities": map[string]any{"resume": map[string]any{}}}}
		case "session/new", "session/resume":
			result = map[string]any{"sessionId": sessionID, "configOptions": options()}
		case "session/set_config_option":
			model = req.Params.Value
			result = map[string]any{"configOptions": options()}
		case "session/prompt":
			update := map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "reply from " + id}}
			if out.Encode(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": sessionID, "update": update}}) != nil {
				return
			}
			result = map[string]any{"stopReason": "end_turn"}
		default:
			continue
		}
		if out.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result}) != nil {
			return
		}
	}
}

// The local test product has no subprocess. Remote products use the same
// ACP client as production without any native tool assignments.
type sshScopedFactory struct{ *realSwitchScopedFactory }

func (*sshScopedFactory) CheckSSHPolicy(context.Context, string) error { return nil }
func (*sshScopedFactory) BuildSSHProduct(ctx context.Context, r agentfactory.BuildRequest, driver string, remaining time.Duration) (*baldaagent.RuntimeProduct, error) {
	cfg := agentconfig.Config{Type: driver, CodexACP: &agentconfig.ACPConfig{}}
	factory := agentfactory.New(map[string]agentconfig.Config{r.AgentID: cfg}, mcpregistry.New(nil),
		agentfactory.WithPermissionHandlerV3(baldaagent.NewPermissionHandler(nil, zerolog.Nop())), agentfactory.WithACPInitializeTimeout(remaining))
	product, err := factory.BuildProduct(ctx, r)
	if err != nil {
		return nil, err
	}
	return baldaagent.NewRuntimeProduct(product.Agent, product.Control, product.Close)
}

type sshChats struct {
	hosts     *sshHosts
	db        baldastate.Provider
	svc       adksession.Service
	dir       string
	manager   *baldasession.Manager
	runtimes  *baldaagent.RuntimeManager
	queue     *actors.TurnDispatcher
	models    *modelapp.Service
	providers *providerapp.Service
}

func newSSHChats(t *testing.T, provider string) *sshChats {
	t.Helper()
	db, err := baldastate.NewSQLiteProvider(t.Context(), statetest.TempSQLite(t))
	if err != nil {
		t.Fatal(err)
	}
	c := &sshChats{db: db, dir: t.TempDir(), svc: db.RuntimeSessions(), queue: actors.NewTurnDispatcher(zerolog.Nop()), hosts: &sshHosts{directories: map[string]string{sshEast: "/srv/east", sshWest: "/srv/west"}}}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = c.queue.Shutdown(ctx)
		c.stop(ctx)
		_ = db.Close()
	})
	c.start(t, provider, false)
	return c
}

func (c *sshChats) stop(ctx context.Context) {
	if c.manager != nil {
		_ = c.manager.Stop(ctx)
	}
	if c.runtimes != nil {
		_ = c.runtimes.Stop(ctx)
	}
}

func (c *sshChats) start(t *testing.T, provider string, workspaces bool) {
	t.Helper()
	c.stop(t.Context())
	local := map[string]agentconfig.Config{"local": {Type: agentconfig.AgentTypeGenericACP, GenericACP: &agentconfig.ACPConfig{Cmd: []string{"local"}}}}
	builder := baldaagent.NewBuilder(baldaagent.BuilderParams{
		ScopedFactory: &sshScopedFactory{&realSwitchScopedFactory{t: t}}, WorkingDir: c.dir, SessionService: c.svc,
		BaldaGlobalInstruction: "Global scope {cwd}.",
		WorkspaceEnabled:       workspaces, WorkspaceBaseBranch: "main",
		SSHRuntime: baldaagent.SSHRuntime{Access: c.hosts, StartupTimeout: 5 * time.Second},
	})
	c.runtimes = baldaagent.NewRuntimeManager(baldaagent.RuntimeManagerParams{
		Builder: builder, BaldaProviderID: provider, WorkingDir: c.dir, StateDir: t.TempDir(), WorkspaceEnabled: workspaces,
		ProviderService: providers.New(local, c.hosts, nil), CapabilityBinder: &realSwitchCapabilityBinder{snapshotID: "snapshot"},
		MCPRegistry: mcpregistry.New(nil), Logger: zerolog.Nop(),
	})
	var err error
	c.manager, err = baldasession.NewManager(baldasession.ManagerParams{
		AgentBuilder: SessionAgentBuilderAdapter{Builder: builder}, RuntimeManager: SessionRuntimeManagerAdapter{Manager: c.runtimes}, BaldaProviderID: provider,
		WorkingDir: c.dir, WorkspaceEnabled: workspaces, SessionsPersistent: true, SessionStore: c.db.Sessions(), Archive: c.db.ChatArchive(),
		Workspaces:        SessionWorkspaceManagerAdapter{Manager: baldaagent.NewWorkspaceManagerWithSessionsDir(c.dir, t.TempDir(), "main", "workspaces")},
		RuntimeOperations: c.db.RuntimeOperations(), Logger: zerolog.Nop(),
	})
	if err != nil {
		t.Fatal(err)
	}
	c.models = modelapp.New(c.queue, c.manager)
	c.providers = providerapp.New(c.queue, c.manager)
}

func (c *sshChats) create(t *testing.T, id string) baldasession.SessionContext {
	t.Helper()
	locator, err := baldasession.NewSessionLocator("telegram", id+":topic", "{}", id)
	if err != nil {
		t.Fatal(err)
	}
	session := baldasession.SessionContext{Locator: locator, UserID: "user", Kind: baldasession.KindChat}
	if err = c.manager.CreateSession(t.Context(), session, "chat"); err != nil {
		t.Fatal(err)
	}
	return session
}

func (c *sshChats) record(t *testing.T, id string) baldastate.SessionRecord {
	t.Helper()
	record, found, err := c.db.Sessions().GetBySessionID(t.Context(), id)
	if err != nil || !found {
		t.Fatalf("missing chat %q: %v", id, err)
	}
	return record
}

func (c *sshChats) run(t *testing.T, chat baldasession.SessionContext) (string, error) {
	t.Helper()
	topic, err := c.manager.GetSession(chat.Locator)
	if err != nil {
		t.Fatal(err)
	}
	lease, err := topic.AcquireRuntime()
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Release()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	var answer strings.Builder
	for event, err := range lease.Runner().Run(ctx, lease.UserID(), lease.SessionID(), genai.NewContentFromText("hello", genai.RoleUser), adkagent.RunConfig{}) {
		if err != nil {
			return "", err
		}
		if event != nil && event.Content != nil {
			for _, part := range event.Content.Parts {
				answer.WriteString(part.Text)
			}
		}
	}
	stored, err := lease.SessionService().Get(ctx, &adksession.GetRequest{AppName: lease.AppName(), UserID: lease.UserID(), SessionID: lease.SessionID()})
	if err != nil {
		t.Fatal(err)
	}
	if cwd, err := stored.Session.State().Get(sessionstate.CWDKey); err != nil || cwd != c.dir {
		t.Fatalf("local workspace changed: %v %v", cwd, err)
	}
	return answer.String(), nil
}

func (c *sshChats) switchProvider(t *testing.T, id, target string) baldasession.ProviderSwitchResult {
	t.Helper()
	done, _, err := c.providers.Submit(t.Context(), providerapp.Request{OperationID: uuid.NewString(), SessionID: id, ProviderID: target})
	if err != nil {
		t.Fatal(err)
	}
	completed := <-done
	if completed.Err != nil {
		t.Fatal(completed.Err)
	}
	return completed.Result
}

func TestSSHProviderOptionsBeforePrompt(t *testing.T) {
	for _, model := range []string{"beta", "retired"} {
		t.Run(model, func(t *testing.T) {
			c := newSSHChats(t, "east")
			c.hosts.recipe = model
			chat := c.create(t, "configured")
			answer, err := c.run(t, chat)
			trace := c.hosts.log()
			prompt := strings.Index(trace, "session/prompt")
			set := strings.Index(trace, "session/set_config_option")
			if model == "retired" {
				if prompt >= 0 || answer != "" || !strings.Contains(trace, "session/new") {
					t.Fatalf("unexpected prompt after rejection: %s", trace)
				}
				return
			}
			if err != nil || answer == "" || set < 0 || prompt <= set || !strings.Contains(trace, "beta") {
				t.Fatalf("recipe not applied before turn: %s (%v)", trace, err)
			}
		})
	}
}
