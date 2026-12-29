//go:build integration

package zulip

import (
	"context"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
)

func TestServerOnStartFailsWhenListenAddressInUse(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen() error = %v", err)
	}
	defer func() { _ = ln.Close() }()

	addr := ln.Addr().String()
	handler := &Server{
		listenAddr:   addr,
		webhookPath:  "/zulip/webhook",
		webhookToken: "token",
		enabled:      true,
		logger:       zerolog.Nop(),
	}

	startErr := handler.Start(context.Background())
	if startErr == nil {
		t.Fatal("Start() error = nil, want bind failure")
	}
	if !strings.Contains(startErr.Error(), addr) {
		t.Fatalf("Start() error = %v, want address %q mentioned", startErr, addr)
	}
}

func TestServerOnStopReturnsShutdownError(t *testing.T) {
	block := make(chan struct{})
	entered := make(chan struct{})
	server := &http.Server{
		Handler: http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			close(entered)
			<-block
		}),
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen() error = %v", err)
	}
	go func() { _ = server.Serve(ln) }()
	t.Cleanup(func() {
		close(block)
		_ = server.Close()
		_ = ln.Close()
	})

	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://"+ln.Addr().String(), nil)
	if err != nil {
		t.Fatalf("NewRequestWithContext() error = %v", err)
	}
	go func() {
		resp, err := http.DefaultClient.Do(req)
		if err == nil {
			_ = resp.Body.Close()
		}
	}()
	<-entered

	handler := &Server{
		server: server,
		logger: zerolog.Nop(),
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err = handler.onStop(ctx)
	if err == nil {
		t.Fatal("Stop() error = nil, want context error")
	}
	if !strings.Contains(err.Error(), "shutdown zulip webhook server") {
		t.Fatalf("Stop() error = %v, want shutdown context error", err)
	}
}

func TestServerOnStartConfiguresHTTPTimeouts(t *testing.T) {
	handler := &Server{
		listenAddr:   "127.0.0.1:0",
		webhookPath:  "/zulip/webhook",
		webhookToken: "token",
		enabled:      true,
		logger:       zerolog.Nop(),
	}

	if err := handler.Start(context.Background()); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	defer func() { _ = handler.Stop(context.Background()) }()

	if handler.server == nil {
		t.Fatal("server = nil, want active http.Server")
	}
	if handler.server.ReadHeaderTimeout != zulipWebhookReadHeaderTimeout {
		t.Fatalf("ReadHeaderTimeout = %v, want %v", handler.server.ReadHeaderTimeout, zulipWebhookReadHeaderTimeout)
	}
	if handler.server.ReadTimeout != zulipWebhookReadTimeout {
		t.Fatalf("ReadTimeout = %v, want %v", handler.server.ReadTimeout, zulipWebhookReadTimeout)
	}
	if handler.server.WriteTimeout != zulipWebhookWriteTimeout {
		t.Fatalf("WriteTimeout = %v, want %v", handler.server.WriteTimeout, zulipWebhookWriteTimeout)
	}
	if handler.server.IdleTimeout != zulipWebhookIdleTimeout {
		t.Fatalf("IdleTimeout = %v, want %v", handler.server.IdleTimeout, zulipWebhookIdleTimeout)
	}
}

func TestServerOnStopWaitsForWebhookProcessing(t *testing.T) {
	handler := &Server{
		listenAddr:   "127.0.0.1:0",
		webhookPath:  "/zulip/webhook",
		webhookToken: "token",
		enabled:      true,
		logger:       zerolog.Nop(),
	}

	if err := handler.Start(context.Background()); err != nil {
		t.Fatalf("Start() error = %v", err)
	}

	unblock := make(chan struct{})
	done := make(chan struct{})
	handler.processWG.Add(1)
	go func() {
		defer handler.processWG.Done()
		<-unblock
		close(done)
	}()

	stopDone := make(chan error, 1)
	go func() {
		stopDone <- handler.Stop(context.Background())
	}()

	select {
	case <-done:
		t.Fatal("processing completed before unblock signal")
	case <-time.After(50 * time.Millisecond):
	}

	close(unblock)
	select {
	case err := <-stopDone:
		if err != nil {
			t.Fatalf("Stop() error = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Stop() timed out waiting for webhook processing")
	}
}

func TestServerOnStopReturnsProcessingWaitError(t *testing.T) {
	handler := &Server{
		listenAddr:   "127.0.0.1:0",
		webhookPath:  "/zulip/webhook",
		webhookToken: "token",
		enabled:      true,
		logger:       zerolog.Nop(),
	}

	if err := handler.Start(context.Background()); err != nil {
		t.Fatalf("Start() error = %v", err)
	}

	block := make(chan struct{})
	t.Cleanup(func() { close(block) })
	handler.processWG.Add(1)
	go func() {
		defer handler.processWG.Done()
		<-block
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()

	err := handler.Stop(ctx)
	if err == nil {
		t.Fatal("Stop() error = nil, want wait timeout error")
	}
	if !strings.Contains(err.Error(), "wait for zulip webhook processing") {
		t.Fatalf("Stop() error = %v, want wait error", err)
	}
}
