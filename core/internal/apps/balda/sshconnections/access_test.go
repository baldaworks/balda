//go:build unit || (!integration && !e2e)

package sshconnections

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"
	"testing/synctest"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/acplaunch"
	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
	"golang.org/x/crypto/ssh"
)

type accessStore struct {
	memoryStore
	held int
}

func (s *accessStore) Acquire(ctx context.Context, id string) (Record, func(), error) {
	r, err := s.Get(ctx, id)
	if err != nil {
		return Record{}, nil, err
	}
	s.held++
	return r, func() { s.held-- }, nil
}

type testTransport struct {
	login      func(Connection, ssh.Signer) error
	closeCount int
}

func (tr *testTransport) Check(ctx context.Context, c Connection, key ssh.Signer) error {
	if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > 10*time.Second {
		return errors.New("missing check deadline")
	}
	return tr.login(c, key)
}

func (tr *testTransport) WorkingDirectory(_ context.Context, c Connection, key ssh.Signer) (string, error) {
	return "/remote", tr.login(c, key)
}

func (tr *testTransport) Dial(_ context.Context, c Connection, key ssh.Signer, dir string, target acplaunch.Target) (io.ReadWriteCloser, error) {
	if target.Driver != "codex_acp" || dir != "/remote" {
		return nil, ErrInvalid
	}
	if err := tr.login(c, key); err != nil {
		return nil, err
	}
	return &testStream{transport: tr}, nil
}

type testStream struct {
	bytes.Buffer
	transport *testTransport
}

func (stream *testStream) Close() error {
	stream.transport.closeCount++
	return nil
}

func TestAccessKeyRotationAndLifetime(t *testing.T) {
	ctx := t.Context()
	store := new(accessStore)
	service := testService(t, store, 1)
	audit := usercmd.AuditEvent{ID: "event", Source: "test", OccurredAt: time.Now()}
	input := testInput(t, 2)
	want, err := ssh.ParsePrivateKey(input.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := service.Create(ctx, input, audit)
	if err != nil {
		t.Fatal(err)
	}
	logins := 0
	tr := &testTransport{login: func(c Connection, key ssh.Signer) error {
		logins++
		if c != store.Connection || !bytes.Equal(key.PublicKey().Marshal(), want.PublicKey().Marshal()) {
			t.Fatal("did not authenticate the current connection and key")
		}
		if store.held < 1 {
			t.Fatal("authenticated without holding access")
		}
		return nil
	}}
	service.transport = tr
	if err := service.Check(ctx, conn.ID, conn.Version); err != nil || store.held != 0 {
		t.Fatalf("Check: %v, held: %d", err, store.held)
	}
	dir, err := service.WorkingDirectory(ctx, conn.ID)
	if err != nil || store.held != 0 {
		t.Fatalf("WorkingDirectory: %v, held: %d", err, store.held)
	}
	stream, err := service.Dial(ctx, conn.ID, dir, acplaunch.Target{Driver: "codex_acp"})
	if err != nil || store.held != 1 {
		t.Fatalf("Dial: %v, held: %d", err, store.held)
	}
	defer func() { _ = stream.Close() }()

	rotated := testInput(t, 3)
	want, err = ssh.ParsePrivateKey(rotated.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	next, err := service.Update(ctx, conn.ID, conn.Version, UpdateInput{Name: conn.Name, PrivateKey: rotated.PrivateKey}, audit)
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Check(ctx, next.ID, next.Version); err != nil || logins != 4 || store.held != 1 {
		t.Fatalf("Check after rotation: %v, logins: %d, held: %d", err, logins, store.held)
	}
	for range 2 {
		if err := stream.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if store.held != 0 || tr.closeCount != 1 {
		t.Fatalf("closed %d times, held: %d", tr.closeCount, store.held)
	}
}

type blockingStore struct{ memoryStore }

func (*blockingStore) Acquire(ctx context.Context, _ string) (Record, func(), error) {
	<-ctx.Done()
	return Record{}, nil, ErrUnavailable
}

func TestCheckTimeoutWhileAcquiringAccess(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		service := NewService(new(blockingStore), nil, &testTransport{})
		start := time.Now()
		err := service.Check(t.Context(), "id", 1)
		if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) != 10*time.Second {
			t.Fatalf("Check after %v: %v", time.Since(start), err)
		}
	})
}

func TestAccessFailureReleasesConnection(t *testing.T) {
	ctx := t.Context()
	store := new(accessStore)
	service := testService(t, store, 1)
	audit := usercmd.AuditEvent{ID: "event", Source: "test", OccurredAt: time.Now()}
	c, err := service.Create(ctx, testInput(t, 2), audit)
	if err != nil {
		t.Fatal(err)
	}
	logins := 0
	service.transport = &testTransport{login: func(Connection, ssh.Signer) error {
		logins++
		return ErrAuthFailed
	}}
	if _, err := service.Dial(ctx, c.ID, "/remote", acplaunch.Target{Driver: "codex_acp"}); !errors.Is(err, ErrAuthFailed) {
		t.Fatalf("Dial error = %v", err)
	}
	if err := service.Check(ctx, c.ID, c.Version+1); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale Check error = %v", err)
	}
	if err := service.Check(ctx, c.ID, 0); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unversioned Check error = %v", err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := service.Check(canceled, c.ID, c.Version); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled Check error = %v", err)
	}
	store.Host = "other.example.org"
	if _, err := service.WorkingDirectory(ctx, c.ID); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("retargeted WorkingDirectory error = %v", err)
	}
	if logins != 1 || store.held != 0 {
		t.Fatalf("logins = %d, held = %d", logins, store.held)
	}
}
