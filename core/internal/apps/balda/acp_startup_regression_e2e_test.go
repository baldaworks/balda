//go:build e2e

package balda

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime/debug"
	"strings"
	"sync"
	"testing"
	"time"

	baldaagent "github.com/baldaworks/balda/core/internal/apps/balda/agent"
	"github.com/baldaworks/balda/core/internal/apps/balda/catalogapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/channel/telegram"
	"github.com/baldaworks/balda/core/internal/apps/balda/internalmcp"
	"github.com/baldaworks/balda/core/internal/apps/balda/providers"
	baldasession "github.com/baldaworks/balda/core/internal/apps/balda/session"
	"github.com/baldaworks/balda/core/internal/apps/balda/state"
	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
	runtimeconfig "github.com/baldaworks/runtime/v2/appconfig"
	acpagent "github.com/metalagman/go-adk-acpagent/v3"
	"go.uber.org/fx"
	adkagent "google.golang.org/adk/v2/agent"
	adksession "google.golang.org/adk/v2/session"
	"google.golang.org/genai"
)

const (
	startupUserAuthor     = "user"
	startupParentDeadline = "parent-deadline"
	startupInitialize     = "initialize"
	startupResume         = "session/resume"
	startupNew            = "session/new"
)

// These fixtures use the production Module and lifecycle owners, without starting
// credential-dependent channel ingress. Every ACP request crosses native stdio.
type startupComposition struct {
	selection *providers.Service
	sessions  *baldasession.Manager
	runtime   *baldaagent.RuntimeManager
	provider  state.Provider
	bundled   *internalmcp.InternalMCPManager
	catalog   *catalogapp.Lifecycle
}

func newStartupComposition(t *testing.T, cfg Config, norma runtimeconfig.RuntimeConfig) *startupComposition {
	t.Helper()
	f := new(startupComposition)
	app := fx.New(Module(cfg, norma, "", runtimeconfig.RuntimeLoadOptions{}, nil), fx.NopLogger,
		fx.Populate(&f.selection, &f.sessions, &f.runtime, &f.provider, &f.bundled, &f.catalog))
	if err := app.Err(); err != nil {
		t.Fatal(err)
	}
	for _, start := range []func(context.Context) error{f.bundled.EnsureStarted, f.catalog.Start, f.runtime.EnsureRuntime, f.sessions.Start} {
		if err := start(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { f.close(t) })
	return f
}

func (f *startupComposition) close(t *testing.T) {
	t.Helper()
	if f.provider == nil {
		return
	}
	for _, stop := range []func(context.Context) error{f.sessions.Stop, f.runtime.Stop, f.catalog.Stop, f.bundled.Stop} {
		if err := stop(context.Background()); err != nil {
			t.Errorf("stop startup fixture: %v", err)
		}
	}
	if err := f.provider.Close(); err != nil {
		t.Errorf("close startup fixture: %v", err)
	}
	f.provider = nil
}

// Build once per package before the subtests replace HOME and start their
// clocks. Each process still gets its own home and trace.
var startupFixtureDir string

var startupFixture = sync.OnceValues(func() (string, error) {
	dir, err := os.MkdirTemp("", "balda-acp-fixture-*")
	if err != nil {
		return "", err
	}
	startupFixtureDir = dir
	path := filepath.Join(dir, "acp-fixture.exe")
	args := []string{"build", "-o", path}
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, setting := range info.Settings {
			if setting.Key == "-race" && setting.Value == "true" {
				args = append(args, "-race")
			}
		}
	}
	cmd := exec.CommandContext(context.Background(), "go", append(args, "./testdata/acpfixture")...)
	if output, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("build ACP fixture: %w: %s", err, output)
	}
	return path, nil
})

func buildStartupFixture(t *testing.T) string {
	t.Helper()
	path, err := startupFixture()
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func startupRegressionConfig(t *testing.T, binary, budget, mode string) (Config, runtimeconfig.RuntimeConfig, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CODEX_HOME", home)
	cfg, norma, trace := acpWiringConfig(t, budget, "0s")
	cfg.Balda.Sessions.Persistence = "sqlite"
	provider := norma.Providers["fixture"]
	provider.GenericACP.Cmd = []string{binary, "--", mode, trace, "literal startup argument"}
	norma.Providers["fixture"] = provider
	return cfg, norma, trace
}

func TestACPColdRestoredFirstTurn(t *testing.T) {
	binary := buildStartupFixture(t)
	t.Run("default-switch", func(t *testing.T) {
		cfg, norma, _ := startupRegressionConfig(t, binary, "60s", "20ms")
		norma.Providers["alternate"] = norma.Providers["fixture"]
		f := newStartupComposition(t, cfg, norma)
		ctx := t.Context()
		if err := f.selection.ImportDefault(ctx, cfg.Balda.Provider); err != nil {
			t.Fatal(err)
		}
		turn := func(topic int, want string) {
			t.Helper()
			loc := telegram.NewLocator(101, topic)
			sess, err := f.sessions.EnsureSession(ctx, baldasession.SessionContext{Locator: loc, UserID: "fixture-user"}, "fixture")
			if err != nil {
				t.Fatal(err)
			}
			if err := startupSessionTurn(ctx, sess, "hello"); err != nil {
				t.Fatal(err)
			}
			record, found, err := f.provider.Sessions().GetByAddress(ctx, loc.IntegrationID, loc.ChannelType, loc.AddressKey)
			var binding providers.Binding
			if err != nil || !found || json.Unmarshal([]byte(record.ProviderBindingJSON), &binding) != nil || binding.RootProviderID != want {
				t.Fatalf("topic %d provider %q, want %q: %v", topic, binding.RootProviderID, want, err)
			}
		}
		turn(77, "fixture")
		inventory, err := f.selection.Inventory(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.selection.SetDefault(ctx, inventory.Version, "alternate", usercmd.AuditEvent{ID: "switch", Source: "bootstrap", OccurredAt: time.Now().UTC()}); err != nil {
			t.Fatal(err)
		}
		turn(78, "alternate")
		turn(77, "fixture")
		f.close(t)
		f = newStartupComposition(t, cfg, norma)
		if err := f.selection.ImportDefault(ctx, cfg.Balda.Provider); err != nil {
			t.Fatal(err)
		}
		turn(77, "fixture")
		turn(79, "alternate")
	})
	for _, tt := range []struct{ name, budget, delay string }{
		{"explicit", "60s", "11s"}, {"omitted-default", "", "10.88s"}, {"healthy", "60s", "20ms"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg, norma, trace := startupRegressionConfig(t, binary, tt.budget, tt.delay)
			first := newStartupComposition(t, cfg, norma)
			locator := telegram.NewLocator(101, 77)
			original, err := first.sessions.EnsureSession(t.Context(), baldasession.SessionContext{Locator: locator, UserID: "saved-user"}, "saved-label")
			if err != nil {
				t.Fatal(err)
			}
			record, found, err := first.provider.Sessions().GetByAddress(t.Context(), locator.IntegrationID, locator.ChannelType, locator.AddressKey)
			if err != nil || !found {
				t.Fatalf("saved metadata: %v, %v", found, err)
			}
			saved, err := first.provider.RuntimeSessions().Get(t.Context(), &adksession.GetRequest{AppName: "norma-balda", UserID: original.GetUserID(), SessionID: original.GetAgentSessionID()})
			if err != nil {
				t.Fatal(err)
			}
			event := adksession.NewEvent(t.Context(), "persisted-turn")
			event.Author = startupUserAuthor
			event.Content = genai.NewContentFromText("exact saved history", genai.RoleUser)
			event.Actions.StateDelta = map[string]any{"saved_value": "keep", acpagent.SessionStateKey: map[string]any{"session_id": "fixture-session", "owner": cfg.Balda.Provider}}
			if err := first.provider.RuntimeSessions().AppendEvent(t.Context(), saved.Session, event); err != nil {
				t.Fatal(err)
			}
			first.close(t)
			second := newStartupComposition(t, cfg, norma)
			inbound := locator
			inbound.SessionID = "different-inbound-id"
			restored, err := second.sessions.RestoreSession(t.Context(), baldasession.SessionContext{Locator: inbound, UserID: "requester"})
			if err != nil {
				t.Fatal(err)
			}
			if restored.GetSessionID() != record.SessionID || restored.GetUserID() != record.UserID || restored.GetRuntimeSnapshotID() != record.RuntimeSnapshotID || restored.GetArchiveID() != record.ArchiveID {
				t.Fatalf("exact restore changed identity or pin: %+v", record)
			}
			assertStartupHistory(t, second.provider, restored, event)
			if _, err := os.Stat(trace); !os.IsNotExist(err) {
				t.Fatalf("startup/metadata restore launched ACP: %v", err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			if err := startupSessionTurn(ctx, restored, "first restored message"); err != nil {
				t.Fatalf("first provider attempt: %v", err)
			}
			if err := startupSessionTurn(ctx, restored, "warm message"); err != nil {
				t.Fatalf("warm provider attempt: %v", err)
			}
			assertStartupHistory(t, second.provider, restored, event)
			after, _, err := second.provider.Sessions().GetByAddress(t.Context(), locator.IntegrationID, locator.ChannelType, locator.AddressKey)
			if err != nil || !reflect.DeepEqual(after, record) {
				t.Fatalf("turn replaced saved metadata: %+v, %v", after, err)
			}
			records := readStartupTrace(t, trace)
			counts := make(map[string]int)
			for _, r := range records {
				counts[r.Method]++
			}
			if counts["launch"] != 1 || counts[startupInitialize] != 1 || counts[startupNew] != 0 || counts[startupResume] != 0 || counts["session/prompt"] != 2 {
				t.Fatalf("cold/warm method counts = %v", counts)
			}
			wantArgs := norma.Providers["fixture"].GenericACP.Cmd[1:]
			if !reflect.DeepEqual(records[0].Args, wantArgs) {
				t.Fatalf("backend argv changed: %q, want %q", records[0].Args, wantArgs)
			}
			pid := records[0].PID
			second.close(t)
			assertStartupReaped(t, pid, time.Now())
		})
	}
}

func assertStartupHistory(t *testing.T, provider state.Provider, sess *baldasession.TopicSession, expected *adksession.Event) {
	t.Helper()
	current, err := provider.RuntimeSessions().Get(t.Context(), &adksession.GetRequest{AppName: "norma-balda", UserID: sess.GetUserID(), SessionID: sess.GetAgentSessionID()})
	if err != nil {
		t.Fatal(err)
	}
	if current.Session.Events().Len() == 0 {
		t.Fatal("saved history was reset")
	}
	for event := range current.Session.Events().All() {
		if event.ID != expected.ID {
			continue
		}
		if !reflect.DeepEqual(event.Content, expected.Content) {
			t.Fatalf("saved history changed: %+v", event.Content)
		}
		value, err := current.Session.State().Get("saved_value")
		if err != nil || value != "keep" {
			t.Fatalf("saved state changed: %v, %v", value, err)
		}
		return
	}
	t.Fatal("saved event disappeared")
}

func startupSessionTurn(ctx context.Context, sess *baldasession.TopicSession, text string) error {
	var response strings.Builder
	for event, err := range sess.GetRunner().Run(ctx, sess.GetUserID(), sess.GetAgentSessionID(), genai.NewContentFromText(text, genai.RoleUser), adkagent.RunConfig{}) {
		if err != nil {
			return err
		}
		if event != nil && event.Content != nil {
			for _, part := range event.Content.Parts {
				response.WriteString(part.Text)
			}
		}
	}
	if !strings.Contains(response.String(), "native ACP response") {
		return fmt.Errorf("missing native response: %q", response.String())
	}
	return nil
}

type startupTrace struct {
	At     time.Time `json:"at"`
	Method string    `json:"method"`
	PID    int       `json:"pid,omitempty"`
	Args   []string  `json:"args,omitempty"`
}

func readStartupTrace(t *testing.T, path string) []startupTrace {
	t.Helper()
	file, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	var records []startupTrace
	decoder := json.NewDecoder(file)
	for {
		var r startupTrace
		if err := decoder.Decode(&r); errors.Is(err, io.EOF) {
			return records
		} else if err != nil {
			t.Fatal(err)
		}
		records = append(records, r)
	}
}

func awaitStartupMethod(t *testing.T, path, method string) (int, time.Time) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		records := readStartupTrace(t, path)
		for _, r := range records {
			if r.Method == method {
				return records[0].PID, r.At
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("ACP never reached %s", method)
	return 0, time.Time{}
}

func assertStartupReaped(t *testing.T, pid int, signal time.Time) {
	t.Helper()
	deadline := signal.Add(6200 * time.Millisecond)
	for {
		alive, err := startupProcessAlive(pid)
		if err != nil {
			t.Fatal(err)
		}
		if !alive {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("owned child %d still exists after cleanup bound", pid)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestACPStartupLifecycle(t *testing.T) {
	binary := buildStartupFixture(t)
	for _, tt := range []struct{ name, budget string }{
		{"timeout-short", "400ms"}, {"timeout-long", "800ms"}, {"cancel", "60s"}, {startupParentDeadline, "60s"}, {"shutdown", "60s"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg, norma, trace := startupRegressionConfig(t, binary, tt.budget, "hang-initialize")
			f := newStartupComposition(t, cfg, norma)
			sess, err := f.sessions.EnsureSession(t.Context(), baldasession.SessionContext{Locator: telegram.NewLocator(101, 0), UserID: "fixture-user"}, "fixture")
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			if tt.name == startupParentDeadline {
				ctx, cancel = context.WithTimeout(t.Context(), time.Second)
			}
			defer cancel()
			done := make(chan error, 1)
			started := time.Now()
			go func() { done <- startupSessionTurn(ctx, sess, "hello") }()
			pid, _ := awaitStartupMethod(t, trace, startupInitialize)
			signal := time.Now()
			want := context.DeadlineExceeded
			switch tt.name {
			case "cancel":
				cancel()
				want = context.Canceled
			case "shutdown":
				stopped := make(chan error, 1)
				go func() {
					stopped <- errors.Join(f.sessions.Stop(context.Background()), f.runtime.Stop(context.Background()))
				}()
				select {
				case err := <-stopped:
					if err != nil {
						t.Fatal(err)
					}
				case <-time.After(time.Until(signal.Add(6200 * time.Millisecond))):
					t.Fatal("shutdown waited beyond independent cleanup bound")
				}
				want = context.Canceled
			default:
				budget, _ := time.ParseDuration(tt.budget)
				if tt.name == startupParentDeadline {
					budget = time.Second
				}
				signal = started.Add(budget)
			}
			select {
			case err := <-done:
				if !errors.Is(err, want) {
					t.Fatalf("startup cause = %v; want %v", err, want)
				}
			case <-time.After(time.Until(signal.Add(6200 * time.Millisecond))):
				t.Fatal("startup did not return within cleanup bound")
			}
			if tt.name == "timeout-short" || tt.name == "timeout-long" || tt.name == startupParentDeadline {
				if now := time.Now(); now.Before(signal.Add(-50*time.Millisecond)) || now.After(signal.Add(1200*time.Millisecond)) {
					t.Fatalf("startup ignored selected budget: return offset %s", now.Sub(signal))
				}
			}
			assertStartupReaped(t, pid, signal)
			counts := make(map[string]int)
			for _, r := range readStartupTrace(t, trace) {
				counts[r.Method]++
			}
			if counts["launch"] != 1 || counts[startupInitialize] != 1 || counts[startupNew] != 0 {
				t.Fatalf("failed startup retried or attached: %v", counts)
			}
		})
	}
}

func TestACPAttachmentKeepsShortBudget(t *testing.T) {
	binary := buildStartupFixture(t)
	for _, method := range []string{startupNew, startupResume} {
		for _, caller := range []time.Duration{30 * time.Second, time.Second} {
			t.Run(method+"/"+caller.String(), func(t *testing.T) {
				cfg, norma, trace := startupRegressionConfig(t, binary, "60s", "hang-"+method)
				f := newStartupComposition(t, cfg, norma)
				sess, err := f.sessions.EnsureSession(t.Context(), baldasession.SessionContext{Locator: telegram.NewLocator(101, 0), UserID: "fixture-user"}, "fixture")
				if err != nil {
					t.Fatal(err)
				}
				if method == startupResume {
					runtime, err := f.provider.RuntimeSessions().Get(t.Context(), &adksession.GetRequest{AppName: "norma-balda", UserID: sess.GetUserID(), SessionID: sess.GetAgentSessionID()})
					if err != nil {
						t.Fatal(err)
					}
					event := adksession.NewEvent(t.Context(), "remote-session")
					event.Author = startupUserAuthor
					event.Actions.StateDelta = map[string]any{acpagent.SessionStateKey: map[string]any{"session_id": "fixture-session", "owner": cfg.Balda.Provider}}
					if err := f.provider.RuntimeSessions().AppendEvent(t.Context(), runtime.Session, event); err != nil {
						t.Fatal(err)
					}
				}
				ctx, cancel := context.WithTimeout(t.Context(), caller)
				defer cancel()
				type outcome struct {
					err          error
					failedFinals int
				}
				done := make(chan outcome, 1)
				started := time.Now()
				go func() {
					var result outcome
					for event, err := range sess.GetRunner().Run(ctx, sess.GetUserID(), sess.GetAgentSessionID(), genai.NewContentFromText("hello", genai.RoleUser), adkagent.RunConfig{}) {
						if err != nil {
							result.err = err
						}
						if event != nil && event.TurnComplete && event.ErrorMessage != "" {
							result.failedFinals++
						}
					}
					done <- result
				}()
				pid, attached := awaitStartupMethod(t, trace, method)
				// The caller's deadline is known exactly. The RPC timer starts
				// between Run and the child's read, which scheduling can delay.
				callerDeadline, _ := ctx.Deadline()
				earliest, latest := callerDeadline, callerDeadline
				if caller > 10*time.Second {
					earliest = started.Add(10 * time.Second)
					latest = attached.Add(10 * time.Second)
				}
				select {
				case result := <-done:
					if method == startupNew && caller > 10*time.Second {
						if result.err != nil || result.failedFinals != 1 {
							t.Fatalf("protected attachment outcome=%+v", result)
						}
					} else if !errors.Is(result.err, context.DeadlineExceeded) || result.failedFinals != 0 {
						t.Fatalf("attachment cause/finals=%v/%d", result.err, result.failedFinals)
					}
				case <-time.After(time.Until(latest.Add(time.Second))):
					t.Fatal("attachment exceeded its short deadline plus scheduling tolerance")
				}
				if now := time.Now(); now.Before(earliest.Add(-50*time.Millisecond)) || now.After(latest.Add(time.Second)) {
					t.Fatalf("attachment returned after %s, expected deadline between %s and %s", now.Sub(started), earliest.Sub(started), latest.Sub(started))
				}
				// Attachment timeout preserves the initialized process; the owner
				// closes it during shutdown, independently of the startup budget.
				shutdown := time.Now()
				f.close(t)
				assertStartupReaped(t, pid, shutdown)
				counts := make(map[string]int)
				for _, r := range readStartupTrace(t, trace) {
					counts[r.Method]++
				}
				wantPrompts := 0
				if method == startupResume {
					wantPrompts = 1
				}
				if counts[method] != 1 || counts["session/prompt"] != wantPrompts {
					t.Fatalf("attachment retried or prompted: %v", counts)
				}
			})
		}
	}
}

func TestBaldaACPRegressionChild(t *testing.T) {
	binary := buildStartupFixture(t)
	trace := filepath.Join(t.TempDir(), "acp.jsonl")
	args := []string{"--", "0s", trace, "literal startup argument"}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	// A nil Stdin sends immediate EOF, before any JSON-RPC request.
	cmd := exec.CommandContext(ctx, binary, args...)
	if output, err := cmd.CombinedOutput(); err != nil || len(output) != 0 {
		t.Fatalf("ACP fixture on EOF: %v, output %q", err, output)
	}
	records := readStartupTrace(t, trace)
	if len(records) != 1 || records[0].Method != "launch" || records[0].PID != cmd.Process.Pid || !reflect.DeepEqual(records[0].Args, args) {
		t.Fatalf("unexpected launch trace on EOF: %+v", records)
	}
}
