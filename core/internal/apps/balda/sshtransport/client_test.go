//go:build integration

package sshtransport_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/acplaunch"
	"github.com/baldaworks/balda/core/internal/apps/balda/sshconnections"
	"github.com/baldaworks/balda/core/internal/apps/balda/sshtransport"
	"github.com/baldaworks/runtime/v2/agentconfig"
	"golang.org/x/crypto/ssh"
)

func checkFailure(t *testing.T, err, want error) {
	t.Helper()
	if err == nil || (want != nil && !errors.Is(err, want)) {
		t.Fatalf("got %v, want %v", err, want)
	}
	for _, secret := range []string{remoteSecret, "test-worker", "127.0.0.1", "SHA256:", testDir, "ssh:", "PRIVATE KEY"} {
		if strings.Contains(err.Error(), secret) {
			t.Fatal("SSH failure exposed private diagnostics")
		}
	}
}

func (s *testServer) expect(t *testing.T, commands ...string) {
	t.Helper()
	waitFor(t, s.done, "SSH disconnect")
	if !slices.Equal(s.commands, commands) || s.sessions != len(commands) {
		t.Fatalf("got %d sessions and commands %q, want %q", s.sessions, s.commands, commands)
	}
}

func TestCheck(t *testing.T) {
	client := &sshtransport.Client{}
	for _, tc := range []struct {
		name   string
		reject string
		want   error
	}{
		{name: "login"},
		{name: "bad handshake", reject: "handshake", want: sshconnections.ErrUnavailable},
		{name: "bad key", want: sshconnections.ErrAuthFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := startServer(t, script{reject: tc.reject})
			key := s.key
			if tc.want == sshconnections.ErrAuthFailed {
				key = signer(t)
			}
			err := client.Check(t.Context(), s.endpoint, key)
			if tc.want != nil {
				checkFailure(t, err, tc.want)
			} else if err != nil {
				t.Fatal(err)
			}
			s.expect(t)
			if tc.reject == "" && s.auth.Load() == 0 {
				t.Fatal("no authentication attempt")
			}
		})
	}
}

func TestHostPinPrecedesUserAuthentication(t *testing.T) {
	client := &sshtransport.Client{}
	for _, operation := range []string{"check", "working directory", "dial", "missing pin"} {
		t.Run(operation, func(t *testing.T) {
			s := startServer(t, script{})
			endpoint := s.endpoint
			endpoint.Fingerprint = ssh.FingerprintSHA256(s.key.PublicKey())
			var err error
			switch operation {
			case "check":
				err = client.Check(t.Context(), endpoint, s.key)
			case "working directory":
				_, err = client.WorkingDirectory(t.Context(), endpoint, s.key)
			case "dial":
				_, err = client.Dial(t.Context(), endpoint, s.key, testDir, acplaunch.Target{Driver: agentconfig.AgentTypeCodexACP, BinaryPath: "codex-acp"})
			case "missing pin":
				endpoint.Fingerprint = ""
				err = client.Check(t.Context(), endpoint, s.key)
			}
			checkFailure(t, err, sshconnections.ErrHostKeyMismatch)
			if operation != "missing pin" {
				s.expect(t)
			}
			if s.auth.Load() != 0 {
				t.Fatal("untrusted host received a user authentication request")
			}
		})
	}
}

func TestWorkingDirectory(t *testing.T) {
	client := &sshtransport.Client{}
	limit := "/" + strings.Repeat("x", 4095)
	for _, tc := range []struct {
		name, output, want string
		status             uint32
	}{
		{"preserve spaces", testDir + "\n", testDir, 0},
		{"limit", limit + "\n", limit, 0},
		{"missing newline", "/dir", "", 0},
		{"empty", "", "", 0},
		{"relative", "dir\n", "", 0},
		{"two lines", "/one\n/two\n", "", 0},
		{"extra line", "/one\n\n", "", 0},
		{"carriage return", "/one\rtwo\n", "", 0},
		{"nul", "/one\x00two\n", "", 0},
		{"invalid UTF-8", "/one\xff\n", "", 0},
		{"overflow", limit + "x\n", "", 0},
		{"nonzero exit", testDir + "\n", "", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := startServer(t, script{pwd: tc.output, pwdExit: tc.status})
			got, err := client.WorkingDirectory(t.Context(), s.endpoint, s.key)
			if tc.want == "" {
				checkFailure(t, err, sshconnections.ErrUnavailable)
			} else if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatal("incorrect or partially accepted pwd output")
			}
			s.expect(t, "pwd -P")
		})
	}
}

func TestOversizedDirectoryDoesNotWaitForProcessExit(t *testing.T) {
	s := startServer(t, script{pwd: "/" + strings.Repeat("x", 4097), pause: "pwd exit"})
	client := &sshtransport.Client{}
	result := make(chan error, 1)
	go func() {
		_, err := client.WorkingDirectory(t.Context(), s.endpoint, s.key)
		result <- err
	}()
	waitFor(t, s.paused, "oversized output")
	checkFailure(t, waitFor(t, result, "directory limit"), sshconnections.ErrUnavailable)
	close(s.resume)
	s.expect(t, "pwd -P")
}

func TestDialBeforeExec(t *testing.T) {
	client := &sshtransport.Client{}
	const driver = agentconfig.AgentTypeCodexACP
	for _, tc := range []struct {
		name, driver, cwd, reject string
		want                      error
		commands                  []string
	}{
		{"unsupported driver", "not-a-driver", testDir, "", sshconnections.ErrInvalid, nil},
		{"bad cwd", driver, "relative", "", sshconnections.ErrInvalid, nil},
		{"changed cwd", driver, "/other", "", sshconnections.ErrUnavailable, []string{"pwd -P"}},
		{"channel", driver, testDir, "channel", sshconnections.ErrUnavailable, nil},
		{"pwd rejected", driver, testDir, "pwd -P", sshconnections.ErrUnavailable, []string{"pwd -P"}},
		{"agent channel", driver, testDir, "agent channel", sshconnections.ErrUnavailable, []string{"pwd -P"}},
		{"exec rejected", driver, testDir, "codex-acp", sshconnections.ErrUnavailable, []string{"pwd -P", "codex-acp"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := startServer(t, script{pwd: testDir + "\n", reject: tc.reject})
			stream, err := client.Dial(t.Context(), s.endpoint, s.key, tc.cwd, acplaunch.Target{Driver: tc.driver, BinaryPath: "codex-acp"})
			if stream != nil {
				_ = stream.Close()
				t.Fatal("unexpected SSH stream")
			}
			checkFailure(t, err, tc.want)
			if tc.want == sshconnections.ErrInvalid {
				if s.auth.Load() != 0 {
					t.Fatal("invalid request reached authentication")
				}
				return
			}
			s.expect(t, tc.commands...)
		})
	}
}

func TestDialCancellation(t *testing.T) {
	client := &sshtransport.Client{}
	for _, stage := range []string{"handshake", "auth", "channel", "pwd -P", "pwd output", "pwd exit", "agent channel", "codex-acp"} {
		t.Run(stage, func(t *testing.T) {
			s := startServer(t, script{pwd: testDir + "\n", pause: stage})
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			result := make(chan error, 1)
			go func() {
				stream, err := client.Dial(ctx, s.endpoint, s.key, testDir, acplaunch.Target{Driver: agentconfig.AgentTypeCodexACP, BinaryPath: "codex-acp"})
				if stream != nil {
					_ = stream.Close()
					t.Error("canceled dial produced a stream")
				}
				result <- err
			}()
			waitFor(t, s.paused, stage)
			cancel()
			checkFailure(t, waitFor(t, result, "dial cancellation"), context.Canceled)
			close(s.resume)
			waitFor(t, s.done, "canceled connection cleanup")
		})
	}
}

func TestCheckTimeout(t *testing.T) {
	s := startServer(t, script{pause: "handshake"})
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	client := &sshtransport.Client{}
	checkFailure(t, client.Check(ctx, s.endpoint, s.key), context.DeadlineExceeded)
	close(s.resume)
	waitFor(t, s.done, "handshake timeout cleanup")
}

func TestDialDetachesFromOpeningContext(t *testing.T) {
	t.Setenv("PATH", "")
	t.Setenv("BALDA_ACP_CUSTOM_BINARIES", "/opt/custom")
	for _, tc := range []struct{ driver, command, binary, registry string }{
		{agentconfig.AgentTypeOpenCodeACP, "opencode acp", "", ""},
		{agentconfig.AgentTypeCodexACP, "npx -y codex-acp@1.11.0", "", ""},
		{agentconfig.AgentTypeCopilotACP, "copilot --acp --stdio", "", ""},
		{agentconfig.AgentTypeClaudeCodeACP, "npx -y @zed-industries/claude-code-acp@latest", "", ""},
		{agentconfig.AgentTypeAgyACP, "npx -y @baldaworks/acprun@0.2.1 run antigravity-acp", "", ""},
		{agentconfig.AgentTypeGrokACP, "grok agent stdio", "", ""},
		{agentconfig.AgentTypeRegistryACP, "npx -y @baldaworks/acprun@0.2.1 run example-acp", "", "example-acp"},
		{agentconfig.AgentTypeRegistryACP, "acprun run example-acp", "acprun", "example-acp"},
		{agentconfig.AgentTypeRegistryACP, "npx -y @baldaworks/acprun@0.2.1 run acp/codex-acp", "", "acp/codex-acp"},
		{agentconfig.AgentTypeRegistryACP, "acprun run team/codex-acp", "acprun", "team/codex-acp"},
		{agentconfig.AgentTypeGenericACP, "'/opt/custom'", "/opt/custom", ""},
		{agentconfig.AgentTypeOpenCodeACP, `'/srv/a b'"'"'s/opencode' acp`, "/srv/a b's/opencode", ""},
	} {
		t.Run(tc.driver, func(t *testing.T) {
			s := startServer(t, script{pwd: testDir + "\n", run: func(ch ssh.Channel) {
				// Exceed the SSH channel window before sending any stdout.
				if _, err := ch.Stderr().Write(bytes.Repeat([]byte("x"), 3<<20)); err != nil {
					t.Errorf("write stderr: %v", err)
					return
				}
				_, _ = io.Copy(ch, ch)
			}})
			client := &sshtransport.Client{}
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			stream, err := client.Dial(ctx, s.endpoint, s.key, testDir, acplaunch.Target{Driver: tc.driver, BinaryPath: tc.binary, RegistryID: tc.registry})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = stream.Close() }()
			if tc.driver == agentconfig.AgentTypeCodexACP {
				<-ctx.Done() // ensure that the TCP deadline has also been cleared
			} else {
				cancel()
			}
			message := []byte("{\"id\":1}\n")
			got := make([]byte, len(message))
			read := make(chan error, 1)
			go func() { _, err := io.ReadFull(stream, got); read <- err }()
			if _, err := stream.Write(message); err != nil {
				t.Fatal(err)
			}
			if err := waitFor(t, read, "echo"); err != nil || !bytes.Equal(got, message) {
				t.Fatalf("SSH stdout did not contain only the echo: %v", err)
			}
			if err := stream.Close(); err != nil {
				t.Fatal(err)
			}
			s.expect(t, "pwd -P", tc.command)
		})
	}
}

func TestConcurrentCloseInterruptsReadAndWrite(t *testing.T) {
	started := make(chan struct{})
	resume := make(chan struct{})
	s := startServer(t, script{pwd: testDir + "\n", run: func(ch ssh.Channel) {
		var first [1]byte
		if _, err := io.ReadFull(ch, first[:]); err != nil {
			return
		}
		close(started)
		// Leave the SSH window full and the client waiting for stdout.
		select {
		case <-resume:
		case <-t.Context().Done():
		}
	}})
	client := &sshtransport.Client{}
	stream, err := client.Dial(t.Context(), s.endpoint, s.key, testDir, acplaunch.Target{Driver: agentconfig.AgentTypeCodexACP, BinaryPath: "codex-acp"})
	if err != nil {
		t.Fatal(err)
	}
	ioDone := make(chan error, 2)
	go func() { _, err := stream.Read(make([]byte, 1)); ioDone <- err }()
	go func() { _, err := stream.Write(make([]byte, 4<<20)); ioDone <- err }()
	waitFor(t, started, "blocked writer")
	closed := make(chan error, 4)
	for range cap(closed) {
		go func() { closed <- stream.Close() }()
	}
	for range cap(closed) {
		if err := waitFor(t, closed, "concurrent Close"); err != nil {
			t.Fatal(err)
		}
	}
	for range cap(ioDone) {
		if err := waitFor(t, ioDone, "blocked SSH I/O"); err == nil {
			t.Fatal("blocked I/O completed successfully")
		}
	}
	close(resume)
	s.expect(t, "pwd -P", "codex-acp")
}

func TestRemoteDisconnectInterruptsRead(t *testing.T) {
	drop := make(chan struct{})
	s := startServer(t, script{pwd: testDir + "\n", disconnect: true, run: func(ch ssh.Channel) {
		select {
		case <-drop:
		case <-t.Context().Done():
		}
	}})
	client := &sshtransport.Client{}
	stream, err := client.Dial(t.Context(), s.endpoint, s.key, testDir, acplaunch.Target{Driver: agentconfig.AgentTypeOpenCodeACP, BinaryPath: ""})
	if err != nil {
		t.Fatal(err)
	}
	read := make(chan error, 1)
	go func() { _, err := stream.Read(make([]byte, 1)); read <- err }()
	close(drop)
	checkFailure(t, waitFor(t, read, "remote disconnect"), nil)
	if err := stream.Close(); err != nil {
		t.Fatal(err)
	}
	s.expect(t, "pwd -P", "opencode acp")
}
