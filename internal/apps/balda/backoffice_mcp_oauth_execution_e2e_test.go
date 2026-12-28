//go:build e2e

package balda

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/baldaworks/runtime/v2/agentconfig"
	acp "github.com/coder/acp-go-sdk"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func oauthBrowserProviders(t *testing.T) map[string]agentconfig.Config {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("BALDA_BACKOFFICE_OAUTH_ACP_CHILD", "1")
	return map[string]agentconfig.Config{
		"hosted": {Type: agentconfig.AgentTypeOpenAI, OpenAI: &agentconfig.LocalAPIConfig{APIKey: "fixture-key", Model: "oauth-browser"}, MCPServers: []string{"worker-tools"}},
		"acp":    {Type: agentconfig.AgentTypeGenericACP, GenericACP: &agentconfig.ACPConfig{Cmd: []string{executable, "-test.run=^TestBackofficeOAuthACPChild$"}}, MCPServers: []string{"worker-tools"}},
	}
}

func TestBackofficeOAuthACPChild(t *testing.T) {
	if os.Getenv("BALDA_BACKOFFICE_OAUTH_ACP_CHILD") != "1" {
		t.Skip("external ACP fixture")
	}
	ctx, cancel := context.WithCancel(context.Background())
	p := &oauthBrowserACP{ctx: ctx, sessions: make(map[acp.SessionId][]*mcp.ClientSession), ready: make(chan struct{})}
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	p.connection = acp.NewAgentSideConnection(p, os.Stdout, os.Stdin)
	close(p.ready)
	<-p.connection.Done()
	cancel()
	for _, sessions := range p.sessions {
		for _, session := range sessions {
			_ = session.Close()
		}
	}
	// The Go test runner must not write into the ACP protocol stream.
	os.Exit(0)
}

type oauthBrowserACP struct {
	ctx        context.Context
	connection *acp.AgentSideConnection
	ready      chan struct{}
	mu         sync.Mutex
	sessions   map[acp.SessionId][]*mcp.ClientSession
}

func (*oauthBrowserACP) Initialize(context.Context, acp.InitializeRequest) (acp.InitializeResponse, error) {
	if err := oauthBrowserRecordRPC("initialize"); err != nil {
		return acp.InitializeResponse{}, err
	}
	return acp.InitializeResponse{ProtocolVersion: acp.ProtocolVersionNumber, AgentCapabilities: acp.AgentCapabilities{McpCapabilities: acp.McpCapabilities{Http: true, Sse: true}}}, nil
}
func (p *oauthBrowserACP) NewSession(ctx context.Context, request acp.NewSessionRequest) (acp.NewSessionResponse, error) {
	if err := oauthBrowserRecordRPC("session/new"); err != nil {
		return acp.NewSessionResponse{}, err
	}
	var sessions []*mcp.ClientSession
	complete := false
	defer func() {
		if !complete {
			for _, s := range sessions {
				_ = s.Close()
			}
		}
	}()
	for _, server := range request.McpServers {
		var endpoint string
		var headers []acp.HttpHeader
		var sse bool
		switch {
		case server.Http != nil:
			endpoint, headers = server.Http.Url, server.Http.Headers
		case server.Sse != nil:
			endpoint, headers, sse = server.Sse.Url, server.Sse.Headers, true
		default:
			return acp.NewSessionResponse{}, fmt.Errorf("unsupported fixture transport")
		}
		private := make(map[string]string, len(headers))
		for _, h := range headers {
			if strings.EqualFold(h.Name, "Authorization") || strings.EqualFold(h.Name, "X-Worker-Secret") {
				return acp.NewSessionResponse{}, fmt.Errorf("external ACP received upstream credential headers")
			}
			private[h.Name] = h.Value
		}
		client := mcp.NewClient(&mcp.Implementation{Name: "external-browser-ACP", Version: "1"}, nil)
		httpClient := &http.Client{Transport: oauthBrowserHeaders{headers: private}}
		var wire mcp.Transport = &mcp.StreamableClientTransport{Endpoint: endpoint, HTTPClient: httpClient}
		if sse {
			wire = &mcp.SSEClientTransport{Endpoint: endpoint, HTTPClient: httpClient}
		}
		session, err := client.Connect(p.ctx, wire, nil)
		if err != nil {
			return acp.NewSessionResponse{}, fmt.Errorf("external ACP initialize failed")
		}
		if _, err := session.ListTools(ctx, &mcp.ListToolsParams{}); err != nil {
			_ = session.Close()
			return acp.NewSessionResponse{}, fmt.Errorf("external ACP discovery failed")
		}
		sessions = append(sessions, session)
	}
	p.mu.Lock()
	id := acp.SessionId(fmt.Sprintf("fixture-%d", len(p.sessions)+1))
	p.sessions[id] = sessions
	p.mu.Unlock()
	complete = true
	return acp.NewSessionResponse{SessionId: id, ConfigOptions: oauthLifetimeConfigOptions()}, nil
}
func (p *oauthBrowserACP) Prompt(ctx context.Context, request acp.PromptRequest) (acp.PromptResponse, error) {
	<-p.ready
	p.mu.Lock()
	sessions := append([]*mcp.ClientSession(nil), p.sessions[request.SessionId]...)
	p.mu.Unlock()
	text := "worker tool missing"
	for _, session := range sessions {
		tools, err := session.ListTools(ctx, &mcp.ListToolsParams{})
		if err != nil {
			return acp.PromptResponse{}, fmt.Errorf("external ACP list failed")
		}
		for _, tool := range tools.Tools {
			if tool.Name != "echo" {
				continue
			}
			result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "echo", Arguments: map[string]any{"text": "actual ACP tool"}})
			if err != nil || result.IsError || len(result.Content) != 1 {
				return acp.PromptResponse{}, fmt.Errorf("external ACP invocation failed")
			}
			content, ok := result.Content[0].(*mcp.TextContent)
			if !ok {
				return acp.PromptResponse{}, fmt.Errorf("external ACP result invalid")
			}
			text = content.Text
		}
	}
	text += fmt.Sprintf("\nNative session %d/%s", os.Getpid(), request.SessionId)
	if err := p.connection.SessionUpdate(ctx, acp.SessionNotification{SessionId: request.SessionId, Update: acp.UpdateAgentMessageText(text)}); err != nil {
		return acp.PromptResponse{}, err
	}
	return acp.PromptResponse{StopReason: acp.StopReasonEndTurn}, nil
}
func (*oauthBrowserACP) Authenticate(context.Context, acp.AuthenticateRequest) (acp.AuthenticateResponse, error) {
	return acp.AuthenticateResponse{}, nil
}
func (*oauthBrowserACP) Logout(context.Context, acp.LogoutRequest) (acp.LogoutResponse, error) {
	return acp.LogoutResponse{}, nil
}
func (*oauthBrowserACP) Cancel(context.Context, acp.CancelNotification) error { return nil }
func (*oauthBrowserACP) CloseSession(context.Context, acp.CloseSessionRequest) (acp.CloseSessionResponse, error) {
	return acp.CloseSessionResponse{}, nil
}
func (*oauthBrowserACP) ListSessions(context.Context, acp.ListSessionsRequest) (acp.ListSessionsResponse, error) {
	return acp.ListSessionsResponse{}, nil
}
func (*oauthBrowserACP) ResumeSession(context.Context, acp.ResumeSessionRequest) (acp.ResumeSessionResponse, error) {
	return acp.ResumeSessionResponse{}, fmt.Errorf("fixture does not support resume")
}
func (*oauthBrowserACP) SetSessionConfigOption(context.Context, acp.SetSessionConfigOptionRequest) (acp.SetSessionConfigOptionResponse, error) {
	return acp.SetSessionConfigOptionResponse{ConfigOptions: oauthLifetimeConfigOptions()}, nil
}
func (*oauthBrowserACP) SetSessionMode(context.Context, acp.SetSessionModeRequest) (acp.SetSessionModeResponse, error) {
	return acp.SetSessionModeResponse{}, nil
}

type oauthBrowserHeaders struct{ headers map[string]string }

func (h oauthBrowserHeaders) RoundTrip(r *http.Request) (*http.Response, error) {
	cloned := r.Clone(r.Context())
	cloned.Header = r.Header.Clone()
	for k, v := range h.headers {
		cloned.Header.Set(k, v)
	}
	return http.DefaultTransport.RoundTrip(cloned)
}

func oauthBrowserRecordRPC(name string) error {
	path := os.Getenv("BALDA_OAUTH_LIFETIME_RPC_LOG")
	if path == "" {
		return nil
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, writeErr := fmt.Fprintln(f, name)
	return errors.Join(writeErr, f.Close())
}

func oauthLifetimeConfigOptions() []acp.SessionConfigOption {
	if os.Getenv("BALDA_OAUTH_LIFETIME_RPC_LOG") == "" {
		return nil
	}
	var result []acp.SessionConfigOption
	for _, option := range []struct {
		id, value string
		category  acp.SessionConfigOptionCategory
	}{
		{"model", "fixture-model", acp.SessionConfigOptionCategoryModel},
		{"reasoning_effort", "high", acp.SessionConfigOptionCategoryThoughtLevel},
	} {
		values := acp.SessionConfigSelectOptionsUngrouped{{Name: option.value, Value: acp.SessionConfigValueId(option.value)}}
		result = append(result, acp.SessionConfigOption{Select: &acp.SessionConfigOptionSelect{Id: acp.SessionConfigId(option.id), Name: option.id, Type: "select", Category: &option.category, CurrentValue: acp.SessionConfigValueId(option.value), Options: acp.SessionConfigSelectOptions{Ungrouped: &values}}})
	}
	return result
}
