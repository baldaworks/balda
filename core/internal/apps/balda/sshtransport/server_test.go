//go:build integration

package sshtransport_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"io"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/sshconnections"
	"golang.org/x/crypto/ssh"
)

const (
	testDir      = "/srv/An agent/'$HOME; echo fake' "
	remoteSecret = "private-remote-diagnostic"
)

type script struct {
	pwd        string
	pwdExit    uint32
	reject     string
	pause      string
	run        func(ssh.Channel)
	disconnect bool
}

// One TCP connection per fixture makes reuse of the pwd connection for exec
// observable. It accepts only a session channel with a single exec request.
type testServer struct {
	endpoint sshconnections.Connection
	key      ssh.Signer
	auth     atomic.Int32
	paused   chan struct{}
	resume   chan struct{}
	done     chan struct{}
	sessions int
	commands []string // inspected only after done
}

func signer(t *testing.T) ssh.Signer {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func startServer(t *testing.T, plan script) *testServer {
	t.Helper()
	host, key := signer(t), signer(t)
	ln, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	s := &testServer{
		endpoint: sshconnections.Connection{Host: "127.0.0.1", Port: ln.Addr().(*net.TCPAddr).Port,
			User: "test-worker", Fingerprint: ssh.FingerprintSHA256(host.PublicKey())},
		key: key, paused: make(chan struct{}), resume: make(chan struct{}), done: make(chan struct{}),
	}
	pause := func(stage string) {
		if plan.pause != stage {
			return
		}
		close(s.paused)
		select {
		case <-s.resume:
		case <-t.Context().Done():
		}
	}
	cfg := &ssh.ServerConfig{
		AuthLogCallback: func(ssh.ConnMetadata, string, error) { s.auth.Add(1) },
		PublicKeyCallback: func(meta ssh.ConnMetadata, pub ssh.PublicKey) (*ssh.Permissions, error) {
			pause("auth")
			if meta.User() != s.endpoint.User || !bytes.Equal(pub.Marshal(), key.PublicKey().Marshal()) {
				return nil, errors.New(remoteSecret)
			}
			return nil, nil
		},
	}
	cfg.AddHostKey(host)
	t.Cleanup(func() {
		_ = ln.Close()
		waitFor(t, s.done, "SSH fixture shutdown")
	})
	go func() {
		defer close(s.done)
		raw, err := ln.AcceptTCP()
		if err != nil {
			return
		}
		_ = ln.Close()
		defer func() { _ = raw.Close() }()
		stop := context.AfterFunc(t.Context(), func() { _ = raw.Close() })
		defer stop()
		_ = raw.SetDeadline(time.Now().Add(10 * time.Second))
		pause("handshake")
		if plan.reject == "handshake" {
			_, _ = io.WriteString(raw, "SSH-1.0-"+remoteSecret+"\r\n")
			return
		}
		conn, channels, global, err := ssh.NewServerConn(raw, cfg)
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		for {
			select {
			case req, ok := <-global:
				if !ok {
					return
				}
				t.Errorf("unexpected global request %q", req.Type)
				_ = req.Reply(false, nil)
			case next, ok := <-channels:
				if !ok {
					return
				}
				if next.ChannelType() != "session" {
					t.Errorf("unexpected channel %q", next.ChannelType())
					return
				}
				stage := "channel"
				if s.sessions > 0 {
					stage = "agent channel"
				}
				pause(stage)
				if plan.reject == stage {
					_ = next.Reject(ssh.Prohibited, remoteSecret)
					continue
				}
				ch, requests, err := next.Accept()
				if err != nil {
					return
				}
				s.sessions++
				req, ok := <-requests
				if !ok {
					_ = ch.Close()
					continue
				}
				var payload struct{ Command string }
				if req.Type != "exec" || ssh.Unmarshal(req.Payload, &payload) != nil {
					t.Errorf("unexpected SSH request %q", req.Type)
					return
				}
				cmd := payload.Command
				s.commands = append(s.commands, cmd)
				pause(cmd)
				if plan.pause == cmd {
					_ = ch.Close()
					continue
				}
				if plan.reject == cmd {
					_ = req.Reply(false, nil)
				} else if req.Reply(true, nil) == nil {
					switch {
					case cmd == "pwd -P":
						pause("pwd output")
						_, _ = io.WriteString(ch.Stderr(), remoteSecret)
						_, _ = io.WriteString(ch, plan.pwd)
						pause("pwd exit")
						_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{plan.pwdExit}))
					case plan.run != nil:
						plan.run(ch)
						if plan.disconnect {
							return // close TCP without a channel close or exit status
						}
					default:
						t.Errorf("unexpected agent exec %q", cmd)
					}
				}
				_ = ch.Close()
			}
		}
	}()
	return s
}

func waitFor[T any](t *testing.T, done <-chan T, operation string) T {
	t.Helper()
	select {
	case result := <-done:
		return result
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for %s", operation)
		var zero T
		return zero
	}
}
