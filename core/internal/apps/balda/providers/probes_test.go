//go:build unit || (!integration && !e2e)

package providers

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/acplaunch"
	"github.com/baldaworks/runtime/v2/agentconfig"
)

type probeHost struct {
	version int64
	t       *testing.T
}

func (h *probeHost) ProbeVersion(context.Context, string) (int64, error) { return h.version, nil }
func (h *probeHost) ProbeDirectory(_ context.Context, id string, v int64) (string, error) {
	if id != connectionA || v != h.version {
		return "", ErrConflict
	}
	return "/remote", nil
}
func (h *probeHost) ProbeDial(_ context.Context, id, cwd string, target acplaunch.Target, v int64) (io.ReadWriteCloser, error) {
	if id != connectionA || v != h.version || cwd != "/remote" || target.Driver != agentconfig.AgentTypeOpenCodeACP {
		return nil, ErrConflict
	}
	a, b := net.Pipe()
	go func() {
		defer func() { _ = b.Close() }()
		dec, enc := json.NewDecoder(b), json.NewEncoder(b)
		for {
			var req struct {
				ID     int
				Method string
				Params json.RawMessage
			}
			if dec.Decode(&req) != nil {
				return
			}
			var result json.RawMessage
			switch req.Method {
			case "initialize":
				result = json.RawMessage(`{"protocolVersion":1}`)
			case "session/new":
				if !strings.Contains(string(req.Params), `"mcpServers":[]`) || !strings.Contains(string(req.Params), `"cwd":"/remote"`) {
					h.t.Error("unexpected recipe")
				}
				result = json.RawMessage(`{"sessionId":"s","configOptions":[{"id":"fast","type":"boolean","name":"Fast","currentValue":true},{"id":"effort","category":"thought_level","name":"Reasoning","type":"select","currentValue":"max","options":[{"group":"standard","name":"All","options":[{"name":"Max","value":"max"}]}]},{"id":"later","type":"future","opaque":"secret"}]}`)
			case "session/set_config_option":
				if !strings.Contains(string(req.Params), `"value":false`) {
					h.t.Error("expected false")
				}
				result = json.RawMessage(`{"configOptions":[{"id":"fast","type":"boolean","name":"Fast","currentValue":false}]}`)
			default:
				h.t.Error("unexpected RPC", req.Method)
				return
			}
			if enc.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result}) != nil {
				return
			}
		}
	}()
	return a, nil
}

func TestProbeLifetime(t *testing.T) {
	ctx := t.Context()
	store := &memoryStore{}
	host := &probeHost{version: 1, t: t}
	m := NewProbes(newTestService(t, nil, store), host, "/local")
	defer m.Close()
	owner := ProbeOwner{"admin", "tab"}
	target := ProbeTarget{ProviderID: "bot", Driver: agentconfig.AgentTypeOpenCodeACP, ConnectionID: connectionA}
	v, err := m.Connect(ctx, owner, target)
	if err != nil || len(v.Fields) != 3 || v.Fields[1].Choices[0].Group != "All" || v.Fields[2].Kind != "unsupported" {
		t.Fatalf("connect: %#v %v", v, err)
	}
	id := v.Handle
	pinned, _ := m.lookup(owner, id)
	pinned.mu.Lock()
	_, busyErr := m.Read(ctx, owner, id)
	pinned.mu.Unlock()
	if !errors.Is(busyErr, ErrConflict) {
		t.Fatal(busyErr)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := m.Connect(cancelled, owner, target); err == nil {
		t.Fatal("cancelled probe admitted")
	}
	if _, err := m.Read(ctx, ProbeOwner{"admin", "other"}, id); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if _, err := m.Change(ctx, owner, id, v.Revision, ACPOption{"later", "boolean", false}, false); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	o := ACPOption{"fast", "boolean", false}
	next, err := m.Change(ctx, owner, id, v.Revision, o, false)
	if err != nil || len(next.Fields) != 1 || !next.Fields[0].Explicit || next.Fields[0].Current != false {
		t.Fatal(next, err)
	}
	if _, err = m.Change(ctx, owner, id, v.Revision, o, false); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	reset, err := m.Change(ctx, owner, id, next.Revision, o, true)
	if err != nil || reset.Revision <= next.Revision || reset.Fields[0].Explicit || reset.Fields[0].Current != true {
		t.Fatal(reset, err)
	}
	other, err := m.Connect(ctx, owner, target)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = m.Connect(ctx, owner, target); !errors.Is(err, ErrProbeLimit) {
		t.Fatal(err)
	}
	p, _ := m.lookup(owner, other.Handle)
	p.mu.Lock()
	p.idle = time.Now().Add(-time.Second)
	p.mu.Unlock()
	if _, err = m.Read(ctx, owner, other.Handle); !errors.Is(err, ErrProbeExpired) {
		t.Fatal(err)
	}
	host.version++
	if _, err = m.Read(ctx, owner, id); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	if err = m.Disconnect(owner, id); err != nil || len(store.state.Records) != 0 {
		t.Fatal(err)
	}
	if _, err = m.Read(ctx, owner, id); !errors.Is(err, ErrProbeExpired) {
		t.Fatal(err)
	}
}
