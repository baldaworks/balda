//go:build unit || (!integration && !e2e)

package agent

import (
	"context"
	"errors"
	"io"
	"iter"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/baldaworks/runtime/v2/agentproduct"
	acpagent "github.com/metalagman/go-adk-acpagent/v3"
	adkagent "google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/runner"
	"google.golang.org/adk/v2/session"
	"google.golang.org/genai"
)

const remoteTestDir = "/srv/remote dir "

func testSSHProduct(t *testing.T, directory func(context.Context) (string, error), build sshBuildFunc) *RuntimeProduct {
	t.Helper()
	p, err := newSSHProduct("remote", "", 10*time.Second, func(context.Context) error { return nil }, directory, build)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := p.Close(); err != nil {
			t.Error(err)
		}
	})
	return p
}

func sshTestSession(t *testing.T) (session.Service, session.Session) {
	t.Helper()
	service := session.InMemoryService()
	created, err := service.Create(t.Context(), &session.CreateRequest{
		AppName: "test", UserID: "user", SessionID: "session",
		State: map[string]any{acpagent.CWDStateKey: "/local", "other": "kept"},
	})
	if err != nil {
		t.Fatal(err)
	}
	return service, created.Session
}

type sshTestControl struct {
	productTestControl
	check func(session.Session)
}

func (c *sshTestControl) Inspect(_ context.Context, sess session.Session) agentproduct.SessionControlSnapshot {
	c.check(sess)
	return agentproduct.SessionControlSnapshot{Status: agentproduct.ControlReady}
}

func (c *sshTestControl) ValidateModel(_ context.Context, sess session.Session, model string) agentproduct.ModelValidation {
	c.check(sess)
	return agentproduct.ModelValidation{Status: agentproduct.ModelSupported, Model: model}
}

func (c *sshTestControl) ChangeModel(_ context.Context, sess session.Session, model string) agentproduct.ModelChange {
	c.check(sess)
	return agentproduct.ModelChange{Status: agentproduct.ModelApplied, EffectiveModel: model}
}

func TestSSHSessionFiltersForeignACPMetadata(t *testing.T) {
	for _, owner := range []string{"", "local", "remote"} {
		_, sess := sshTestSession(t)
		meta := map[string]any{"codex": map[string]any{"baseInstructions": "private-marker"}}
		data := map[string]any{"owner": owner, "session_id": "current", "meta": meta, "pending_prompt_instructions": "private-marker",
			"parked": map[string]any{"remote": map[string]any{"session_id": "previous"}}}
		if err := sess.State().Set(acpagent.SessionStateKey, data); err != nil {
			t.Fatal(err)
		}
		state := sshSession{Session: sess, owner: "remote", cwd: remoteTestDir}.State()
		read, err := state.Get(acpagent.SessionStateKey)
		if err != nil {
			t.Fatal(err)
		}
		var enumerated any
		for key, v := range state.All() {
			if key == acpagent.SessionStateKey {
				enumerated = v
			}
		}
		for _, raw := range []any{read, enumerated} {
			m := raw.(map[string]any)
			if (m["meta"] != nil) != (owner == "remote") || (m["pending_prompt_instructions"] != nil) != (owner == "remote") ||
				m["owner"] != owner || m["session_id"] != "current" || m["parked"].(map[string]any)["remote"].(map[string]any)["session_id"] != "previous" {
				t.Fatal("incorrect projection of another provider's ACP state")
			}
		}
		original, err := sess.State().Get(acpagent.SessionStateKey)
		if err != nil || original.(map[string]any)["pending_prompt_instructions"] != "private-marker" || original.(map[string]any)["meta"] == nil {
			t.Fatal("source ACP state mutated")
		}
	}
}

func TestSSHProductRemoteStateForControlsAndTurn(t *testing.T) {
	service, original := sshTestSession(t)
	checks, builds := 0, 0
	check := func(sess session.Session) {
		checks++
		if checks == 1 {
			if err := sess.State().Set(acpagent.SessionStateKey, "control-write"); err != nil {
				t.Error(err)
			}
			if value, err := original.State().Get(acpagent.SessionStateKey); err != nil || value != "control-write" {
				t.Errorf("missing control write: %v, %v", value, err)
			}
		}
		if cwd, err := sess.State().Get(acpagent.CWDStateKey); err != nil || cwd != remoteTestDir {
			t.Errorf("remote cwd = %q, %v", cwd, err)
		}
		if err := sess.State().Set(acpagent.CWDStateKey, "/overwrite"); err != nil {
			t.Error(err)
		}
		if cwd, err := original.State().Get(acpagent.CWDStateKey); err != nil || cwd != "/local" {
			t.Errorf("local cwd during operation = %q, %v", cwd, err)
		}
		cwds, kept := 0, false
		for k, v := range sess.State().All() {
			switch k {
			case acpagent.CWDStateKey:
				cwds++
				if v != remoteTestDir {
					t.Errorf("listed cwd = %q", v)
				}
			case "other":
				kept = v == "kept"
			}
		}
		if cwds != 1 || !kept {
			t.Errorf("cwd count = %d, kept other state = %t", cwds, kept)
		}
	}
	control := &sshTestControl{check: check}
	inner, err := adkagent.New(adkagent.Config{Name: "remote", Run: func(ctx adkagent.InvocationContext) iter.Seq2[*session.Event, error] {
		return func(yield func(*session.Event, error) bool) {
			check(ctx.Session())
			if ctx.Session().Events().Len() == 0 {
				t.Error("missing user event")
			}
			ev := session.NewEvent(ctx, ctx.InvocationID())
			ev.Actions.StateDelta = map[string]any{
				acpagent.CWDStateKey: "/leak", acpagent.SessionStateKey: map[string]any{"session_id": "remote-id"},
			}
			ev.Content = genai.NewContentFromText("reply", genai.RoleModel)
			yield(ev, nil)
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	p := testSSHProduct(t, func(context.Context) (string, error) { return remoteTestDir, nil },
		func(_ context.Context, cwd string, _ time.Duration, _ func(acpagent.DialFunc) acpagent.DialFunc, _ string) (*RuntimeProduct, error) {
			builds++
			if cwd != remoteTestDir {
				t.Errorf("build cwd = %q", cwd)
			}
			return NewRuntimeProduct(inner, control, nil)
		})
	r, err := runner.New(runner.Config{AppName: original.AppName(), SessionService: service, Agent: p.Agent})
	if err != nil {
		t.Fatal(err)
	}
	p.Control.FastForward(t.Context(), original, agentproduct.ContextPackage{})
	if builds != 0 {
		t.Fatal("passive construction opened SSH")
	}
	if got := p.Control.Inspect(t.Context(), original); got.Status != agentproduct.ControlReady {
		t.Fatal(got)
	}
	if got := p.Control.ValidateModel(t.Context(), original, "next"); got.Model != "next" {
		t.Fatal(got)
	}
	if got := p.Control.ChangeModel(t.Context(), original, "next"); got.EffectiveModel != "next" {
		t.Fatal(got)
	}
	reply := false
	for event, err := range r.Run(t.Context(), original.UserID(), original.ID(), genai.NewContentFromText("hello", genai.RoleUser), adkagent.RunConfig{}) {
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := event.Actions.StateDelta[acpagent.CWDStateKey]; ok {
			t.Error("remote cwd in event")
		}
		if event.Content != nil && len(event.Content.Parts) > 0 && event.Content.Parts[0].Text == "reply" {
			reply = true
		}
	}
	if !reply || checks != 4 || builds != 1 {
		t.Fatalf("reply = %v, calls = %d, builds = %d", reply, checks, builds)
	}
	got, err := service.Get(t.Context(), &session.GetRequest{AppName: original.AppName(), UserID: original.UserID(), SessionID: original.ID()})
	if err != nil {
		t.Fatal(err)
	}
	if cwd, err := got.Session.State().Get(acpagent.CWDStateKey); err != nil || cwd != "/local" {
		t.Errorf("persisted cwd = %q, %v", cwd, err)
	}
	if state, err := got.Session.State().Get(acpagent.SessionStateKey); err != nil || state.(map[string]any)["session_id"] != "remote-id" {
		t.Errorf("persisted ACP state = %v, %v", state, err)
	}
}

func TestSSHProductConcurrentOpenAndDisconnect(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, sess := sshTestSession(t)
		ag := mustProductTestAgent(t, "remote")
		var lookups, builds, closes atomic.Int32
		release := make(chan struct{})
		var stream io.ReadWriteCloser
		p := testSSHProduct(t, func(context.Context) (string, error) {
			lookups.Add(1)
			<-release
			return remoteTestDir, nil
		}, func(lifetime context.Context, _ string, _ time.Duration, wrap func(acpagent.DialFunc) acpagent.DialFunc, _ string) (*RuntimeProduct, error) {
			builds.Add(1)
			var err error
			stream, err = wrap(func(context.Context) (io.ReadWriteCloser, error) { return sshTestStream{}, nil })(lifetime)
			if err != nil {
				return nil, err
			}
			return NewRuntimeProduct(ag, &productTestControl{}, func() error {
				closes.Add(1)
				return nil
			})
		})
		var wg sync.WaitGroup
		for range 16 {
			wg.Go(func() {
				if result := p.Control.Inspect(t.Context(), sess); result.Status != agentproduct.ControlReady {
					t.Errorf("Inspect = %+v", result)
				}
			})
		}
		synctest.Wait()
		ctx, cancel := context.WithCancel(t.Context())
		wg.Go(func() {
			if got := p.Control.ValidateModel(ctx, sess, "next"); got.Status != agentproduct.ModelFailed {
				t.Errorf("cancelled waiter = %+v", got)
			}
		})
		synctest.Wait()
		cancel()
		synctest.Wait()
		close(release)
		wg.Wait()
		if lookups.Load() != 1 || builds.Load() != 1 {
			t.Fatalf("concurrent lookups/builds = %d/%d", lookups.Load(), builds.Load())
		}
		if err := stream.Close(); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if closes.Load() != 1 || builds.Load() != 1 {
			t.Fatalf("disconnect closes/builds = %d/%d", closes.Load(), builds.Load())
		}
		if result := p.Control.Inspect(t.Context(), sess); result.Status != agentproduct.ControlReady || builds.Load() != 2 {
			t.Fatalf("next operation = %+v, builds = %d", result, builds.Load())
		}
		if err := p.Close(); err != nil {
			t.Fatal(err)
		}
		if got := p.Control.ChangeModel(t.Context(), sess, "next"); got.Status != agentproduct.ModelChangeClosed || closes.Load() != 2 {
			t.Fatalf("after close = %+v, closes = %d", got, closes.Load())
		}
	})
}

type sshTestStream struct{}

func (sshTestStream) Read([]byte) (int, error)    { return 0, io.EOF }
func (sshTestStream) Write(p []byte) (int, error) { return len(p), nil }
func (sshTestStream) Close() error                { return nil }

func TestSSHProductStartupBudgetAndLifetime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, sess := sshTestSession(t)
		var life context.Context
		attempt := 0
		p := testSSHProduct(t, func(ctx context.Context) (string, error) {
			attempt++
			if attempt == 1 {
				<-ctx.Done()
				return "", ctx.Err()
			}
			time.Sleep(3 * time.Second)
			return remoteTestDir, nil
		}, func(lifetime context.Context, _ string, remaining time.Duration, _ func(acpagent.DialFunc) acpagent.DialFunc, _ string) (*RuntimeProduct, error) {
			if remaining != 7*time.Second {
				t.Errorf("remaining initialize timeout = %v", remaining)
			}
			life = lifetime
			return NewRuntimeProduct(mustProductTestAgent(t, "remote"), &productTestControl{}, nil)
		})
		if got := p.Control.ValidateModel(t.Context(), sess, "next"); got.Status != agentproduct.ModelFailed || life != nil {
			t.Fatalf("expired discovery = %+v, built = %v", got, life != nil)
		}
		request, cancel := context.WithCancel(t.Context())
		if got := p.Control.ValidateModel(request, sess, "next"); got.Status != agentproduct.ModelSupported {
			t.Fatal(got)
		}
		cancel()
		time.Sleep(time.Minute)
		if err := life.Err(); err != nil {
			t.Errorf("startup budget or request ended stream lifetime: %v", err)
		}
		if err := p.Close(); err != nil || !errors.Is(life.Err(), context.Canceled) {
			t.Errorf("Close = %v, lifetime = %v", err, life.Err())
		}
	})
}

func TestSSHProductChecksBindingBeforeOpenAndReuse(t *testing.T) {
	_, sess := sshTestSession(t)
	allowed := false
	var lookups, calls int
	verify := func(ctx context.Context) error {
		if !allowed {
			return ErrProviderUnavailable
		}
		return ctx.Err()
	}
	p, err := newSSHProduct("remote", "", time.Minute, verify, func(context.Context) (string, error) {
		lookups++
		return remoteTestDir, nil
	}, func(context.Context, string, time.Duration, func(acpagent.DialFunc) acpagent.DialFunc, string) (*RuntimeProduct, error) {
		return NewRuntimeProduct(mustProductTestAgent(t, "remote"), &sshTestControl{check: func(session.Session) { calls++ }}, nil)
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	for _, allow := range []bool{false, true, false} {
		allowed = allow
		if got := p.Control.Inspect(t.Context(), sess); (got.Status == agentproduct.ControlReady) != allow {
			t.Errorf("allowed=%t, result=%+v", allow, got)
		}
	}
	if lookups != 1 || calls != 1 {
		t.Errorf("lookups=%d, calls=%d, want only the allowed request", lookups, calls)
	}
}

func TestSSHProductCloseCancelsOpen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, sess := sshTestSession(t)
		p := testSSHProduct(t, func(ctx context.Context) (string, error) {
			<-ctx.Done()
			return "", ctx.Err()
		}, func(context.Context, string, time.Duration, func(acpagent.DialFunc) acpagent.DialFunc, string) (*RuntimeProduct, error) {
			t.Error("built after shutdown")
			return nil, errSSHClosed
		})
		result := make(chan agentproduct.ModelChange, 1)
		go func() { result <- p.Control.ChangeModel(t.Context(), sess, "next") }()
		synctest.Wait()
		if err := p.Close(); err != nil {
			t.Fatal(err)
		}
		if got := <-result; got.Status != agentproduct.ModelChangeFailed {
			t.Errorf("close during discovery = %+v", got)
		}
	})
}
