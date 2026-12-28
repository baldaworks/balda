//go:build unit || (!integration && !e2e)

package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/permissioncmd"
	acpagent "github.com/metalagman/go-adk-acpagent/v3"
	"github.com/rs/zerolog"
	adkagent "google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/runner"
	"google.golang.org/genai"
)

// A dropped connection after dispatch is not a reason to replay a prompt.
// Keep the caller alive while waiting for the permission review to terminate.
func TestSSHProductDisconnectDuringPermission(t *testing.T) {
	service, sess := sshTestSession(t)
	asked, released := make(chan struct{}), make(chan struct{})
	reviewer := permissionReviewerFunc(func(ctx context.Context, req permissioncmd.Request) (permissioncmd.Decision, error) {
		if req.ToolCall.ID != "write" {
			t.Errorf("unexpected tool call: %q", req.ToolCall.ID)
		}
		close(asked)
		<-ctx.Done()
		close(released)
		return permissioncmd.Decision{Canceled: true}, nil
	})

	var dials atomic.Int32
	peers := make(chan net.Conn, 2)
	p := testSSHProduct(t, func(context.Context) (string, error) { return remoteTestDir, nil },
		func(lifetime context.Context, cwd string, remaining time.Duration, wrap func(acpagent.DialFunc) acpagent.DialFunc, _ string) (*RuntimeProduct, error) {
			dial := wrap(func(context.Context) (io.ReadWriteCloser, error) {
				dials.Add(1)
				client, peer := net.Pipe()
				peers <- peer
				return client, nil
			})
			ag, err := acpagent.New(lifetime, acpagent.Config{
				Name: "remote", WorkingDir: cwd, Dial: dial, LazyInitialization: true, InitializeTimeout: remaining,
				PermissionHandler: NewPermissionHandler(reviewer, zerolog.Nop()),
			})
			if err != nil {
				return nil, err
			}
			return NewRuntimeProduct(ag, &productTestControl{}, ag.Close)
		})
	r, err := runner.New(runner.Config{AppName: sess.AppName(), SessionService: service, Agent: p.Agent})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	run := func() (net.Conn, <-chan error) {
		t.Helper()
		done := make(chan error, 1)
		go func() {
			for _, err := range r.Run(ctx, sess.UserID(), sess.ID(), genai.NewContentFromText("go", genai.RoleUser), adkagent.RunConfig{}) {
				if err != nil {
					done <- err
					return
				}
			}
			done <- nil
		}()
		select {
		case peer := <-peers:
			t.Cleanup(func() { _ = peer.Close() })
			deadline, _ := ctx.Deadline()
			if err := peer.SetDeadline(deadline); err != nil {
				t.Fatal(err)
			}
			return peer, done
		case err := <-done:
			t.Fatalf("run returned before dial: %v", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		return nil, nil
	}
	peer, done := run()
	input := json.NewDecoder(peer)
	respond := func(method, result string) {
		t.Helper()
		var request struct {
			ID     json.RawMessage
			Method string
		}
		if err := input.Decode(&request); err != nil || request.Method != method {
			t.Fatalf("expected %s, got %s, err %v", method, request.Method, err)
		}
		if result != "" {
			if _, err := fmt.Fprintf(peer, "{\"jsonrpc\":\"2.0\",\"id\":%s,\"result\":%s}\n", request.ID, result); err != nil {
				t.Fatal(err)
			}
		}
	}
	respond("initialize", `{"protocolVersion":1,"agentCapabilities":{}}`)
	respond("session/new", `{"sessionId":"one"}`)
	respond("session/prompt", "")
	if _, err := fmt.Fprintln(peer, `{"jsonrpc":"2.0","id":8,"method":"session/request_permission","params":{"sessionId":"one","toolCall":{"toolCallId":"write","title":"Write"},"options":[{"optionId":"ok","name":"OK","kind":"allow_once"}]}}`); err != nil {
		t.Fatal(err)
	}
	select {
	case <-asked:
	case <-ctx.Done():
		t.Fatal("no permission request")
	}
	if err := peer.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-released:
	case <-ctx.Done():
		t.Fatal("disconnect left permission pending")
	}
	select {
	case err := <-done:
		if err == nil || ctx.Err() != nil || dials.Load() != 1 {
			t.Fatalf("unexpected retry or success: err=%v caller=%v dials=%d", err, ctx.Err(), dials.Load())
		}
	case <-ctx.Done():
		t.Fatal("disconnect left prompt pending")
	}
	peer, done = run()
	if err := peer.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("closed stream unexpectedly completed the second turn")
		}
		if dials.Load() != 2 {
			t.Fatalf("dials after next explicit turn = %d", dials.Load())
		}
	case <-ctx.Done():
		t.Fatal("second turn stuck")
	}
}
