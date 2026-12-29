//go:build unit || (!integration && !e2e)

package mcpfx

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/mcpcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/mcpruntime"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type diagnosticInstance struct {
	closed chan struct{}
	tools  []mcpruntime.Tool
}

func (i diagnosticInstance) Tools() []mcpruntime.Tool { return i.tools }

func (i diagnosticInstance) Close(ctx context.Context) error {
	close(i.closed)
	<-ctx.Done()
	return errors.New("private close failure")
}

type diagnosticLauncherFixture struct{ instance mcpruntime.Instance }

func (l diagnosticLauncherFixture) StartDiagnostic(context.Context, mcpruntime.InstanceKey, mcpruntime.LaunchConfig, time.Duration) (mcpruntime.Instance, error) {
	return l.instance, nil
}

type cancelingCloseSession struct {
	cancel context.CancelFunc
}

func (*cancelingCloseSession) ListTools(context.Context, *mcp.ListToolsParams) (*mcp.ListToolsResult, error) {
	return &mcp.ListToolsResult{}, nil
}

func (s *cancelingCloseSession) Close() error {
	s.cancel()
	return nil
}

type blockingDiagnosticConnection struct {
	started  chan struct{}
	release  chan struct{}
	finished chan struct{}
}

func (*blockingDiagnosticConnection) Read(context.Context) (jsonrpc.Message, error) {
	return nil, io.EOF
}

func (*blockingDiagnosticConnection) Write(context.Context, jsonrpc.Message) error { return nil }

func (c *blockingDiagnosticConnection) Close() error {
	close(c.started)
	<-c.release
	close(c.finished)
	return nil
}

func (*blockingDiagnosticConnection) SessionID() string { return "diagnostic-session" }

func TestDiagnosticHTTPClientInstanceJoinsCancellationLifecycle(t *testing.T) {
	requestCtx, cancelRequest := context.WithCancel(t.Context())
	connectionCtx, cancelConnection := context.WithCancel(t.Context())
	session := &cancelingCloseSession{cancel: func() {
		cancelRequest()
		cancelConnection()
	}}
	requests := newDiagnosticRequestLifecycle()
	finishRequest := requests.begin()
	requestStarted := make(chan struct{})
	requestRelease := make(chan struct{})
	requestFinished := make(chan struct{})
	go func() {
		<-requestCtx.Done()
		close(requestStarted)
		<-requestRelease
		finishRequest()
		close(requestFinished)
	}()
	connection := &blockingDiagnosticConnection{started: make(chan struct{}), release: make(chan struct{}), finished: make(chan struct{})}
	connectionClose := newDiagnosticConnectionClose()
	connectionClose.bind(connectionCtx, connection)
	instance := &clientInstance{session: session, connectionClose: connectionClose, requests: requests}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	returned := make(chan error, 1)
	go func() { returned <- instance.Close(ctx) }()
	for name, started := range map[string]<-chan struct{}{"connection callback": connection.started, "request drain": requestStarted} {
		select {
		case <-started:
		case <-time.After(time.Second):
			t.Fatalf("%s did not start", name)
		}
	}
	select {
	case err := <-returned:
		close(connection.release)
		close(requestRelease)
		<-connection.finished
		<-requestFinished
		t.Fatalf("diagnostic close returned before cancellation cleanup: %v", err)
	default:
	}
	close(connection.release)
	<-connection.finished
	select {
	case err := <-returned:
		close(requestRelease)
		<-requestFinished
		t.Fatalf("diagnostic close returned before request drain: %v", err)
	default:
	}
	close(requestRelease)
	if err := <-returned; err != nil {
		t.Fatalf("joined diagnostic close failed: %v", err)
	}
	for name, finished := range map[string]<-chan struct{}{"connection callback": connection.finished, "request drain": requestFinished} {
		select {
		case <-finished:
		default:
			t.Fatalf("diagnostic close returned with %s active", name)
		}
	}
	if finish := requests.begin(); finish != nil {
		finish()
		t.Fatal("request lifecycle accepted work after diagnostic close")
	}
}

func TestDiagnosticProbeBoundsCleanupAndDiscardsToolCountOnCloseFailure(t *testing.T) {
	closed := make(chan struct{})
	probe, err := NewDiagnosticProbe(
		diagnosticValues{},
		diagnosticTokens{},
		diagnosticLauncherFixture{instance: diagnosticInstance{closed: closed, tools: []mcpruntime.Tool{{Name: "one"}, {Name: "two"}}}},
	)
	if err != nil {
		t.Fatal(err)
	}
	probe.closeTimeout = 25 * time.Millisecond
	started := time.Now()
	result := probe.DiagnoseMCP(t.Context(), mcpcmd.Revision{ConnectionID: "worker", ID: "exact-revision", Definition: mcpcmd.Definition{Transport: mcpcmd.TransportHTTP, URL: "https://worker.example/mcp"}})
	if result.Outcome != mcpcmd.DiagnosticFailed || result.ToolCount != 0 {
		t.Fatalf("close failure diagnostic = %+v", result)
	}
	select {
	case <-closed:
	default:
		t.Fatal("diagnostic did not close its instance")
	}
	if elapsed := time.Since(started); elapsed > 250*time.Millisecond {
		t.Fatalf("cleanup returned after %v", elapsed)
	}
}
