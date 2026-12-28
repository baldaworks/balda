//go:build e2e

package sessionturnapp

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/deliverycmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/turncmd"
	"github.com/baldaworks/go-actorlayer"
	acpagent "github.com/metalagman/go-adk-acpagent/v3"
	"github.com/metalagman/go-adk-acpagent/v3/stdio"
	"github.com/rs/zerolog"
)

func TestAuthLossProbe(t *testing.T) {
	bin := os.Getenv("BALDA_AUTH_PROBE_BIN")
	if bin == "" {
		t.Skip("isolated Codex binaries required")
	}
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/responses" {
			http.NotFound(w, r)
			return
		}
		n := calls.Add(1)
		if n > 2 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = fmt.Fprint(w, `{"error":{"message":"synthetic auth expired","code":"invalid_api_key"}}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		item := `{"id":"m1","type":"message","role":"assistant","content":[{"type":"output_text","text":"ok"}]}`
		if n == 2 {
			item = `{"id":"fc1","type":"function_call","name":"unavailable_fixture","arguments":"{}","call_id":"probe"}`
		}
		_, _ = fmt.Fprint(w, "data: "+`{"type":"response.created","response":{"id":"r1"}}`+"\n\n")
		_, _ = fmt.Fprint(w, "data: "+`{"type":"response.output_item.done","item":`+item+"}\n\n")
		_, _ = fmt.Fprint(w, "data: "+`{"type":"response.completed","response":{"id":"r1","status":"completed"}}`+"\n\n")
	}))
	defer srv.Close()
	home := t.TempDir()
	config := fmt.Sprintf(`model="gpt-5"
model_provider="localtest"
[model_providers.localtest]
name="Local"
base_url="%s/v1"
env_key="TEST_TOKEN"
wire_api="responses"
request_max_retries=0
stream_max_retries=0
`, srv.URL)
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	command := []string{"/usr/bin/env", "-i", "PATH="+bin+":/usr/bin:/bin", "HOME="+home, "CODEX_HOME="+home, "TEST_TOKEN=synthetic", "OPENAI_API_KEY=synthetic", "OPENAI_BASE_URL="+srv.URL+"/v1", "HTTPS_PROXY=http://127.0.0.1:1", "NO_PROXY=127.0.0.1", "CI=1", "codex-acp"}
	cmd := stdio.Command{Args: command, Dir: home}
	ag, err := acpagent.New(t.Context(), acpagent.Config{Name: "auth-probe", Dial: cmd.Dial, WorkingDir: home})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ag.Close() }()
	runner, id := newCaptureTestRunnerForAgent(t, ag)
	bus := &captureDispatcher{}
	capture := &captureHook{}
	service := NewTurnExecutionServiceWithJobEventsAndCapture(bus, nil, nil, zerolog.Nop(), 1, capture)
	service.structuredRegistry = &testTurnFailureRegistry{}
	for i := range 2 {
		err = service.Execute(t.Context(), ExecutionRequest{
			Text: "question", Runner: runner, UserID: "tg-101", AgentSessionID: id,
			SessionID: "session", DedupeKey: fmt.Sprint(i), Deliver: true, TurnSource: turncmd.SourceTelegram,
			Locator: deliverycmd.Locator{SessionID: "session", ChannelType: "telegram", AddressKey: "101:0"},
		})
		if i == 0 && (err != nil || calls.Load() != 1) {
			t.Fatal("first turn did not succeed")
		}
		t.Logf("turn=%d failed=%v calls=%d envelopes=%d captures=%d", i, err != nil, calls.Load(), len(bus.envelopes), len(capture.turns))
	}
	if calls.Load() != 3 || err == nil || len(bus.envelopes) < 2 || len(capture.turns) != 2 || capture.turns[1].TerminalStatus != TerminalStatusFailed {
		t.Fatal("unexpected terminal result")
	}
	var payload deliverycmd.Payload
	if err := actorlayer.UnmarshalPayload(bus.envelopes[len(bus.envelopes)-1].Payload, &payload); err != nil || !strings.Contains(payload.Text, "401") {
		t.Fatal("missing terminal error")
	}
}
