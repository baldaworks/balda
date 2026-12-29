//go:build acp_transition

package balda

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/channel/telegram"
	baldasession "github.com/baldaworks/balda/core/internal/apps/balda/session"
	"github.com/baldaworks/balda/core/internal/apps/balda/state"
	adksession "google.golang.org/adk/v2/session"
	"google.golang.org/genai"
)

const transitionModel = "fixture-model"

// This test is compiled against both sides of the upgrade. It intentionally
// reads the persisted contract through Core without importing either ACP SDK.
func TestACPTransition(t *testing.T) {
	dir := os.Getenv("BALDA_TEST_ACP_DIR")
	if dir == "" {
		t.Skip("run with qa:acp-transition")
	}
	ctx := t.Context()
	phase := strings.TrimSpace(string(readTransitionFile(t, filepath.Join(dir, "phase"))))
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CODEX_HOME", home)
	cfg, runtime, _ := acpWiringConfig(t, "30s", "0s")
	cfg.Balda.Sessions.Persistence = "sqlite"
	work := filepath.Join(dir, "work")
	cfg.Balda.WorkingDir, cfg.Balda.StateDir = work, filepath.Join(work, "state")
	key := filepath.Join(work, "key")
	if phase == "seed" {
		raw := make([]byte, 32)
		_, _ = rand.Read(raw)
		if err := os.WriteFile(key, []byte(base64.StdEncoding.EncodeToString(raw)), 0600); err != nil {
			t.Fatal(err)
		}
	}
	cfg.Balda.Security.Key = string(readTransitionFile(t, key))
	if port := os.Getenv("BALDA_TEST_ACP_PORT"); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil {
			t.Fatal(err)
		}
		cfg.Balda.Database = state.DatabaseConfig{Type: "postgres", Postgres: state.PostgresConfig{
			Host: "127.0.0.1", Port: n, User: "postgres", Password: "balda-test-only", Name: "transition", SSLMode: "disable",
		}}
	} else {
		cfg.Balda.Database = state.DatabaseConfig{Type: "sqlite", SQLite: state.SQLiteConfig{Path: filepath.Join(work, "state.db")}}
	}
	provider := runtime.Providers["fixture"]
	inherit := false
	provider.GenericACP.InheritEnv = &inherit
	provider.GenericACP.Cmd = []string{filepath.Join(dir, "agent"), "-test.run=^TestACPTransitionAgent$", "--", dir}
	provider.SystemInstructions = "verified-provider-instruction"
	runtime.Providers["fixture"] = provider

	host := newStartupComposition(t, cfg, runtime)
	who := baldasession.SessionContext{Locator: telegram.NewLocator(101, 77), UserID: "qa-user"}
	var topic *baldasession.TopicSession
	var err error
	if phase == "seed" {
		topic, err = host.sessions.EnsureSession(ctx, who, "qa")
	} else {
		topic, err = host.sessions.RestoreSession(ctx, who)
	}
	if err != nil {
		t.Fatal(err)
	}
	trace := filepath.Join(dir, phase+".log")
	if _, err := os.Stat(trace); !os.IsNotExist(err) {
		t.Fatalf("startup or restore opened ACP: %v", err)
	}
	svc := host.provider.RuntimeSessions()
	read := func() adksession.Session {
		s, err := svc.Get(ctx, &adksession.GetRequest{AppName: "norma-balda", UserID: topic.GetUserID(), SessionID: topic.GetAgentSessionID()})
		if err != nil {
			t.Fatal(err)
		}
		return s.Session
	}
	if phase == "seed" {
		if err := startupSessionTurn(ctx, topic, "pre-upgrade message"); err != nil {
			t.Fatal(err)
		}
		change, err := host.sessions.ChangeModel(ctx, baldasession.ModelChangeRequest{
			OperationID: "qa-choice", SessionID: topic.GetSessionID(), InputHash: strings.Repeat("1", 64), TargetModel: transitionModel,
		})
		if err != nil || change.Status != baldasession.ModelChangeChangedLive {
			t.Fatalf("persist model preference: %+v, %v", change, err)
		}
		sess := read()
		old, err := sess.State().Get("acp_session")
		if err != nil {
			t.Fatal(err)
		}
		entry := old.(map[string]any)
		entry["parked"] = map[string]any{"second": map[string]any{"session_id": "v2-parked"}}
		event := adksession.NewEvent(ctx, "retained")
		event.Author = startupUserAuthor
		event.Content = genai.NewContentFromText("preserved user history", genai.RoleUser)
		event.Actions.StateDelta = map[string]any{"acp_session": entry}
		if err := svc.AppendEvent(ctx, sess, event); err != nil {
			t.Fatal(err)
		}
	}
	check := func(v3, save bool) {
		t.Helper()
		s := read()
		meta, found, err := host.provider.Sessions().GetBySessionID(ctx, topic.GetSessionID())
		if err != nil || !found || meta.RequestedModel == nil || *meta.RequestedModel != transitionModel || meta.ProviderBindingJSON == "" {
			t.Fatalf("session binding or preference unavailable: %v", err)
		}
		old, err := s.State().Get("acp_session")
		if err != nil {
			t.Fatal(err)
		}
		var retained string
		for ev := range s.Events().All() {
			if ev.InvocationID == "retained" && ev.Content != nil && len(ev.Content.Parts) > 0 && ev.Content.Parts[0].Text == "preserved user history" {
				retained = ev.ID
			}
		}
		if retained == "" {
			t.Fatal("pre-upgrade history lost")
		}
		snapshot, err := json.Marshal([]any{meta, old, retained})
		if err != nil {
			t.Fatal(err)
		}
		want := filepath.Join(dir, "expected.json")
		if save {
			if !bytes.Contains(snapshot, []byte("v2-active")) || !bytes.Contains(snapshot, []byte("v2-parked")) {
				t.Fatal("missing seeded ACP bindings")
			}
			if err := os.WriteFile(want, snapshot, 0600); err != nil {
				t.Fatal(err)
			}
		} else if !bytes.Equal(snapshot, readTransitionFile(t, want)) {
			t.Fatal("binding, model preference, prior ACP state or event changed")
		}
		raw, err := s.State().Get("acp_session_v3")
		if !v3 {
			if err == nil || raw != nil {
				t.Fatal("unexpected v3 attachment before the first turn")
			}
			return
		}
		current, ok := raw.(map[string]any)
		if err != nil || !ok || current["owner"] != "fixture" || current["session_id"] != "v3-active" || current["parked"] != nil {
			t.Fatal("missing or incorrect v3 binding")
		}
	}
	check(phase == "restart", phase == "seed")
	if phase == "upgrade" {
		if _, err := host.sessions.InspectModel(ctx, topic.GetSessionID()); !errors.Is(err, baldasession.ErrRuntimeUnavailable) {
			t.Fatalf("cold model inspection: %v", err)
		}
		check(false, false)
	}
	if phase != "seed" {
		if err := startupSessionTurn(ctx, topic, phase); err != nil {
			t.Fatal(err)
		}
		check(phase != "rollback", false)
	}
	model, err := host.sessions.InspectModel(ctx, topic.GetSessionID())
	if err != nil || model.ActiveModel != transitionModel || model.RequestedModel == nil || *model.RequestedModel != transitionModel {
		t.Fatalf("model inspection: %+v, %v", model, err)
	}
	host.close(t)
	rpcs := strings.Fields(string(readTransitionFile(t, trace)))
	attach := startupNew
	if phase == "restart" || phase == "rollback" {
		attach = startupResume
	}
	if !reflect.DeepEqual(rpcs, []string{"launch", startupInitialize, attach, "session/prompt"}) {
		t.Fatalf("unexpected RPC sequence: %v", rpcs)
	}
	t.Logf("%s: %v", phase, rpcs)
}

func readTransitionFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// The subprocess recognizes distinct IDs on either side of the upgrade and
// refuses all requests containing a binding belonging to the other version.
func TestACPTransitionAgent(t *testing.T) {
	if len(os.Args) < 3 || os.Args[len(os.Args)-2] != "--" {
		t.Skip("ACP subprocess fixture")
	}
	dir := os.Args[len(os.Args)-1]
	phase := strings.TrimSpace(string(readTransitionFile(t, filepath.Join(dir, "phase"))))
	id := "v3-active"
	if phase == "seed" || phase == "rollback" {
		id = "v2-active"
	}
	log, err := os.OpenFile(filepath.Join(dir, phase+".log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		os.Exit(1)
	}
	if _, err := fmt.Fprintln(log, "launch"); err != nil {
		os.Exit(1)
	}
	model := json.RawMessage(`[{"id":"model","category":"model","name":"Model","type":"select","currentValue":"fixture-model","options":[{"value":"fixture-model","name":"Fixture"}]}]`)
	in, out := json.NewDecoder(os.Stdin), json.NewEncoder(os.Stdout)
	instruction := false
	for {
		var req struct {
			ID     json.RawMessage
			Method string
			Params json.RawMessage
		}
		if err := in.Decode(&req); err != nil {
			os.Exit(0)
		}
		if _, err := fmt.Fprintln(log, req.Method); err != nil {
			os.Exit(1)
		}
		if id == "v3-active" && (bytes.Contains(req.Params, []byte("v2-active")) || bytes.Contains(req.Params, []byte("v2-parked"))) {
			os.Exit(2)
		}
		var params struct{ SessionID string }
		if err := json.Unmarshal(req.Params, &params); err != nil || (params.SessionID != "" && params.SessionID != id) {
			os.Exit(3)
		}
		instruction = instruction || bytes.Contains(req.Params, []byte("verified-provider-instruction"))
		var result any
		switch req.Method {
		case startupInitialize:
			result = json.RawMessage(`{"protocolVersion":1,"agentCapabilities":{"sessionCapabilities":{"resume":{}}}}`)
		case startupNew:
			result = map[string]any{"sessionId": id, "configOptions": model}
		case startupResume:
			if params.SessionID != id {
				os.Exit(4)
			}
			result = map[string]any{"configOptions": model}
		case "session/prompt":
			if params.SessionID != id || (phase == "upgrade" && !instruction) {
				os.Exit(5)
			}
			_ = out.Encode(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": id, "update": map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "native ACP response"}}}})
			result = map[string]any{"stopReason": "end_turn"}
		default:
			os.Exit(6)
		}
		if err := out.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result}); err != nil {
			os.Exit(7)
		}
	}
}
