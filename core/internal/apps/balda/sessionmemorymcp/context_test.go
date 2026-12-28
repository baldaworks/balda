//go:build unit || (!integration && !e2e)

package sessionmemorymcp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/deliverycmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/sessionmemoryapp"
	"github.com/baldaworks/balda/core/sessionmemory"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestHeaderSessionResolverRequiresActiveBrokerBinding(t *testing.T) {
	t.Parallel()

	broker := NewContextBroker()
	if err := broker.SetBaseURL("http://127.0.0.1:12345/mcp/balda"); err != nil {
		t.Fatalf("SetBaseURL() error = %v", err)
	}
	locator, err := deliverycmd.NewLocator("telegram", "101:77", `{"chat_id":101,"topic_id":77}`, "tg-101-77")
	if err != nil {
		t.Fatalf("NewLocator() error = %v", err)
	}
	locator.IntegrationID = "999263c9-9b22-410b-b02c-b66159780d50"
	current := CurrentSession{
		Locator:           locator,
		Session:           sessionmemory.SessionRef{SessionID: locator.SessionID, AgentSessionID: "agent-101-77"},
		RuntimeSnapshotID: "snapshot-101-77",
	}
	binding, err := broker.Bind(current)
	if err != nil {
		t.Fatalf("Bind() error = %v", err)
	}

	var injected http.Header
	broker.Wrap(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		injected = r.Header.Clone()
	})).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, binding.URL, nil))
	resolver := HeaderSessionResolver{Broker: broker}
	request := &mcp.CallToolRequest{Extra: &mcp.RequestExtra{Header: injected}}
	got, err := resolver.Resolve(context.Background(), request)
	if err != nil {
		t.Fatalf("Resolve(bound) error = %v", err)
	}
	if got.Locator != locator || got.Session.AgentSessionID != current.Session.AgentSessionID || got.RuntimeSnapshotID != current.RuntimeSnapshotID {
		t.Fatalf("Resolve(bound) = %+v, want %+v", got, current)
	}

	scopes := sessionmemoryapp.NewScopeResolver(map[string]sessionmemoryapp.ScopeClassifier{
		"telegram": func(deliverycmd.Locator) (deliverycmd.LocatorScopeKind, error) {
			return deliverycmd.LocatorScopePersonal, nil
		},
	}).WithOrigins(func(context.Context, string) (string, bool, error) {
		return "02c6074d-6a2e-4ade-afd1-52ce2d229ed0", true, nil
	})
	adapter := ScopeResolverAdapter{Session: resolver, Locator: scopes}
	expected, err := scopes.Resolve(t.Context(), locator)
	if err != nil {
		t.Fatal(err)
	}
	if scope, err := adapter.Resolve(t.Context(), request); err != nil || scope != expected || scope.Key == "telegram:101:77" {
		t.Fatalf("authenticated scope = %+v, %v", scope, err)
	}

	for _, test := range []struct {
		name   string
		header string
		value  string
	}{
		{name: "locator", header: HeaderSessionLocator, value: `{"channel_type":"telegram","address_key":"-100:77"}`},
		{name: "session", header: HeaderSessionID, value: "attacker-session"},
		{name: "integration", header: HeaderSessionLocator, value: strings.Replace(injected.Get(HeaderSessionLocator), locator.IntegrationID, "02c6074d-6a2e-4ade-afd1-52ce2d229ed0", 1)},
		{name: "agent session", header: HeaderAgentSessionID, value: "attacker-agent"},
		{name: "lineage", header: HeaderLineageID, value: "attacker-lineage"},
		{name: "binding", header: HeaderSessionBinding, value: "attacker-binding"},
		{name: "runtime snapshot", header: HeaderRuntimeSnapshotID, value: "attacker-snapshot"},
	} {
		t.Run("rejects tampered "+test.name, func(t *testing.T) {
			tampered := injected.Clone()
			tampered.Set(test.header, test.value)
			tamperedRequest := &mcp.CallToolRequest{Extra: &mcp.RequestExtra{Header: tampered}}
			if _, err := resolver.Resolve(context.Background(), tamperedRequest); err == nil {
				t.Fatalf("Resolve(tampered %s) error = nil, want authentication failure", test.name)
			}
		})
	}
	if gotSnapshot, err := resolver.ResolveRuntimeSnapshot(context.Background(), request); err != nil || gotSnapshot != "snapshot-101-77" {
		t.Fatalf("ResolveRuntimeSnapshot() = %q, %v", gotSnapshot, err)
	}
	if _, err := (HeaderSessionResolver{}).Resolve(context.Background(), request); err == nil {
		t.Fatal("Resolve(without broker) error = nil, want authentication failure")
	}
	_ = binding.Release()
}
