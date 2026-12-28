//go:build integration

package internalmcp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"testing"

	baldaagent "github.com/baldaworks/balda/core/internal/apps/balda/agent"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliverycmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/runtimecatalogcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/session"
	"github.com/baldaworks/balda/core/internal/apps/balda/sessionmemorymcp"
	"github.com/baldaworks/balda/core/sessionmemory"
	"github.com/baldaworks/runtime/v2/mcpregistry"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rs/zerolog"
	"go.uber.org/fx"
)

type testSessionStore struct {
	mu     sync.RWMutex
	values map[string]any
}

func newTestSessionStore() *testSessionStore {
	return &testSessionStore{values: make(map[string]any)}
}

func (s *testSessionStore) Get(_ context.Context, key string) (string, bool, error) {
	val, ok, err := s.get(key)
	if err != nil {
		return "", false, err
	}
	if !ok {
		return "", false, nil
	}
	str, ok := val.(string)
	if ok {
		return str, true, nil
	}
	data, err := json.Marshal(val)
	if err != nil {
		return "", false, fmt.Errorf("marshal value: %w", err)
	}
	return string(data), true, nil
}

func (s *testSessionStore) Set(_ context.Context, key, value string) error {
	s.set(key, value)
	return nil
}

func (s *testSessionStore) Delete(_ context.Context, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.values, strings.TrimSpace(key))
	return nil
}

func (s *testSessionStore) List(_ context.Context, prefix string) ([]string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	trimmedPrefix := strings.TrimSpace(prefix)
	keys := make([]string, 0, len(s.values))
	for key := range s.values {
		if trimmedPrefix == "" || strings.HasPrefix(key, trimmedPrefix) {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	return keys, nil
}

func (s *testSessionStore) Clear(_ context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.values = make(map[string]any)
	return nil
}

func (s *testSessionStore) GetJSON(_ context.Context, key string) (interface{}, bool, error) {
	return s.get(key)
}

func (s *testSessionStore) SetJSON(_ context.Context, key string, value interface{}) error {
	s.set(key, value)
	return nil
}

func (s *testSessionStore) MergeJSON(_ context.Context, key string, fields map[string]interface{}) (map[string]interface{}, error) {
	trimmedKey := strings.TrimSpace(key)
	if trimmedKey == "" {
		return nil, fmt.Errorf("key is required")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	merged := make(map[string]interface{})
	if current, ok := s.values[trimmedKey].(map[string]interface{}); ok {
		for k, v := range current {
			merged[k] = v
		}
	}
	for k, v := range fields {
		merged[k] = v
	}
	s.values[trimmedKey] = merged
	return merged, nil
}

func (s *testSessionStore) get(key string) (interface{}, bool, error) {
	trimmedKey := strings.TrimSpace(key)
	if trimmedKey == "" {
		return nil, false, nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	val, ok := s.values[trimmedKey]
	return val, ok, nil
}

func (s *testSessionStore) set(key string, value any) {
	trimmedKey := strings.TrimSpace(key)
	if trimmedKey == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.values[trimmedKey] = value
}

func TestStartBundledMCPHTTPServer_MountsNamedRoutes(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	mkHandler := func(text string) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, text)
		})
	}

	res, err := startBundledMCPHTTPServer(ctx, "127.0.0.1:0", map[string]http.Handler{
		"balda": mkHandler("balda"),
	})
	if err != nil {
		t.Fatalf("startBundledMCPHTTPServer() error = %v", err)
	}
	t.Cleanup(func() {
		_ = res.Close()
	})

	assertBody := func(path, want string) {
		t.Helper()
		resp, err := http.Get("http://" + res.Addr + path)
		if err != nil {
			t.Fatalf("GET %s error = %v", path, err)
		}
		defer func() { _ = resp.Body.Close() }()

		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("read body for %s: %v", path, err)
		}
		if got := string(body); got != want {
			t.Fatalf("GET %s body = %q, want %q", path, got, want)
		}
	}

	assertBody("/mcp/balda", "balda")
}

func TestEnsureBundledServers_RegistersSharedListenerURLs(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	manager := &InternalMCPManager{
		workspaceEnabled: true,
		logger:           zerolog.Nop(),
		registry:         mcpregistry.New(nil),
		sessionManager:   &session.Manager{},
		stateStore:       newTestSessionStore(),
		shutdowner:       noopShutdowner{},
	}

	if err := manager.ensureBundledServers(ctx); err != nil {
		t.Fatalf("ensureBundledServers() error = %v", err)
	}
	t.Cleanup(func() {
		for _, cleanup := range manager.cleanups {
			_ = cleanup()
		}
	})

	cfg, ok := manager.registry.Get("balda")
	if !ok {
		t.Fatal("registry missing balda")
	}
	u, err := url.Parse(cfg.URL)
	if err != nil {
		t.Fatalf("parse URL for balda: %v", err)
	}
	if u.Scheme != "http" {
		t.Fatalf("balda scheme = %q, want http", u.Scheme)
	}
	if u.Path != "/mcp/balda" {
		t.Fatalf("balda path = %q, want /mcp/balda", u.Path)
	}
	if strings.TrimSpace(u.Host) == "" {
		t.Fatal("shared host is empty")
	}
}

type retainedSkillFixture struct {
	snapshot runtimecatalogcmd.Snapshot
}

func (f retainedSkillFixture) RetainedSkillSnapshot(_ context.Context, id runtimecatalogcmd.SnapshotID) (runtimecatalogcmd.Snapshot, error) {
	if id != f.snapshot.ID {
		return runtimecatalogcmd.Snapshot{}, runtimecatalogcmd.ErrSnapshotUnavailable
	}
	return f.snapshot, nil
}

func (f retainedSkillFixture) ReadSkill(_ context.Context, request runtimecatalogcmd.SkillReadRequest) (runtimecatalogcmd.LoadedSkill, error) {
	return runtimecatalogcmd.LoadedSkill{Ref: request.Ref, Instructions: "loaded through bundled MCP"}, nil
}

func TestEnsureBundledServers_LoadsSkillFromAuthenticatedRuntimeSnapshot(t *testing.T) {
	source := runtimecatalogcmd.SourceID{Kind: runtimecatalogcmd.SourceKindPlugin, Name: "prism"}
	id := runtimecatalogcmd.ContributionID{Source: source, Kind: runtimecatalogcmd.ContributionKindSkill, Name: "story"}
	fixture := retainedSkillFixture{snapshot: runtimecatalogcmd.Snapshot{
		ID: "snapshot-prism",
		Skills: map[runtimecatalogcmd.ContributionID]runtimecatalogcmd.SkillMetadata{
			id: {ID: id, Name: "story", Revision: "revision-prism", Resource: "skills/story/SKILL.md"},
		},
	}}
	skills, err := baldaagent.NewSkillManager(fixture, fixture, baldaagent.SkillMetadataBudget{})
	if err != nil {
		t.Fatalf("NewSkillManager() error = %v", err)
	}
	broker := sessionmemorymcp.NewContextBroker()
	manager := &InternalMCPManager{
		logger:         zerolog.Nop(),
		registry:       mcpregistry.New(nil),
		sessionManager: &session.Manager{},
		stateStore:     newTestSessionStore(),
		shutdowner:     noopShutdowner{},
		contextBroker:  broker,
		skills:         skills,
	}
	if err := manager.ensureBundledServers(t.Context()); err != nil {
		t.Fatalf("ensureBundledServers() error = %v", err)
	}
	t.Cleanup(func() {
		for i := len(manager.cleanups) - 1; i >= 0; i-- {
			_ = manager.cleanups[i]()
		}
	})
	locator, err := deliverycmd.NewLocator("telegram", "101:77", `{"chat_id":101,"topic_id":77}`, "tg-101-77")
	if err != nil {
		t.Fatalf("NewLocator() error = %v", err)
	}
	binding, err := broker.Bind(sessionmemorymcp.CurrentSession{
		Locator:           locator,
		Session:           sessionmemory.SessionRef{SessionID: locator.SessionID, AgentSessionID: "agent-101-77"},
		RuntimeSnapshotID: "snapshot-prism",
	})
	if err != nil {
		t.Fatalf("Bind() error = %v", err)
	}
	t.Cleanup(func() { _ = binding.Release() })
	client := mcp.NewClient(&mcp.Implementation{Name: "bundled-skill-test", Version: "1"}, nil)
	connected, err := client.Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: binding.URL}, nil)
	if err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	t.Cleanup(func() { _ = connected.Close() })
	result, err := connected.CallTool(t.Context(), &mcp.CallToolParams{Name: "balda.skill.load", Arguments: map[string]any{
		"source_kind": "plugin", "source_name": "prism", "skill_name": "story",
	}})
	if err != nil {
		t.Fatalf("CallTool() error = %v", err)
	}
	encoded, err := json.Marshal(result.StructuredContent)
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	if result.IsError || !strings.Contains(string(encoded), "loaded through bundled MCP") || !strings.Contains(string(encoded), "revision-prism") {
		t.Fatalf("CallTool() result = %s, IsError = %v", encoded, result.IsError)
	}
}

func TestInternalMCPManagerEnsureStarted_IsIdempotent(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	manager := &InternalMCPManager{
		workspaceEnabled: false,
		logger:           zerolog.Nop(),
		registry:         mcpregistry.New(nil),
		sessionManager:   &session.Manager{},
		stateStore:       newTestSessionStore(),
		shutdowner:       noopShutdowner{},
	}

	if err := manager.EnsureStarted(ctx); err != nil {
		t.Fatalf("EnsureStarted() first call error = %v", err)
	}
	firstCleanupCount := len(manager.cleanups)
	if firstCleanupCount == 0 {
		t.Fatal("EnsureStarted() did not register cleanup handlers")
	}

	if err := manager.EnsureStarted(ctx); err != nil {
		t.Fatalf("EnsureStarted() second call error = %v", err)
	}
	if got := len(manager.cleanups); got != firstCleanupCount {
		t.Fatalf("EnsureStarted() cleanup count = %d, want %d", got, firstCleanupCount)
	}
	manager.mu.RLock()
	started := manager.started
	manager.mu.RUnlock()
	if !started {
		t.Fatal("started = false, want true")
	}

	t.Cleanup(func() {
		for i := len(manager.cleanups) - 1; i >= 0; i-- {
			_ = manager.cleanups[i]()
		}
	})
}

type noopShutdowner struct{}

func (noopShutdowner) Shutdown(...fx.ShutdownOption) error {
	return nil
}
