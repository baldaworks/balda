// Package sshtransport authenticates pinned SSH endpoints and runs the two
// supported remote ACP commands without a local SSH executable.
package sshtransport

import (
	"context"
	"errors"
	"io"
	"net"
	"path"
	"strconv"
	"strings"

	"github.com/baldaworks/balda/core/internal/apps/balda/sshconnections"
	"github.com/baldaworks/runtime/v2/agentconfig"
	"golang.org/x/crypto/ssh"
)

// Client owns no shared sessions. Each operation makes a new SSH connection.
type Client struct{}

// Check authenticates without requesting a session or running a command.
func (Client) Check(ctx context.Context, conn sshconnections.Connection, signer ssh.Signer) error {
	c, err := connect(ctx, conn, signer)
	if err != nil {
		return err
	}
	c.close()
	return ctx.Err()
}

// WorkingDirectory returns the physical directory seen by a login command.
func (Client) WorkingDirectory(ctx context.Context, conn sshconnections.Connection, signer ssh.Signer) (string, error) {
	c, err := connect(ctx, conn, signer)
	if err != nil {
		return "", err
	}
	defer c.close()
	return c.directory(ctx)
}

// Dial starts one ACP agent after reconfirming the prepared directory. The
// opening context stops governing the connection when ownership transfers.
func (Client) Dial(ctx context.Context, conn sshconnections.Connection, signer ssh.Signer, driver, cwd, binary string) (io.ReadWriteCloser, error) {
	var command string
	switch driver {
	case agentconfig.AgentTypeOpenCodeACP:
		command = "opencode acp"
	case agentconfig.AgentTypeCodexACP:
		command = "codex-acp"
	default:
		return nil, sshconnections.ErrInvalid
	}
	name, suffix, _ := strings.Cut(command, " ")
	if binary != "" && binary != name {
		if !path.IsAbs(binary) || path.Clean(binary) != binary || path.Base(binary) != name || strings.ContainsAny(binary, "\x00\r\n") {
			return nil, sshconnections.ErrInvalid
		}
		command = "'" + strings.ReplaceAll(binary, "'", `'"'"'`) + "'"
		if suffix != "" {
			command += " " + suffix
		}
	}
	if !validDirectory(cwd) {
		return nil, sshconnections.ErrInvalid
	}
	c, err := connect(ctx, conn, signer)
	if err != nil {
		return nil, err
	}
	actual, err := c.directory(ctx)
	if err != nil || actual != cwd {
		c.close()
		return nil, unavailable(ctx)
	}
	stream, err := c.start(command)
	if err != nil {
		c.close()
		return nil, unavailable(ctx)
	}
	if !c.stop() || ctx.Err() != nil {
		_ = stream.Close()
		return nil, ctx.Err()
	}
	c.stop = nil // Drop the opening context before handing over the stream.
	return stream, nil
}

type connection struct {
	*ssh.Client
	stop func() bool
}

func (c *connection) close() {
	c.stop()
	_ = c.Close()
}

func connect(ctx context.Context, conn sshconnections.Connection, signer ssh.Signer) (*connection, error) {
	if conn.Fingerprint == "" {
		return nil, sshconnections.ErrHostKeyMismatch
	}
	if signer == nil {
		return nil, sshconnections.ErrAuthFailed
	}
	keys := []ssh.Signer{signer}
	config := &ssh.ClientConfig{
		User: conn.User,
		Auth: []ssh.AuthMethod{ssh.PublicKeysCallback(func() ([]ssh.Signer, error) {
			return keys, nil
		})},
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			if ssh.FingerprintSHA256(key) != conn.Fingerprint {
				return sshconnections.ErrHostKeyMismatch
			}
			return nil
		},
	}
	addr := net.JoinHostPort(conn.Host, strconv.Itoa(conn.Port))
	raw, err := (&net.Dialer{}).DialContext(ctx, "tcp", addr)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, context.DeadlineExceeded
		}
		return nil, unavailable(ctx)
	}
	// SSH has no context-aware handshake or exec. Closing the socket also
	// interrupts blocked reads and writes while opening a channel.
	stop := context.AfterFunc(ctx, func() { _ = raw.Close() })
	client, chans, requests, err := ssh.NewClientConn(raw, addr, config)
	// Release the login key without mutating the configuration retained for rekey.
	keys = nil
	if err != nil {
		stop()
		// NewClientConn owns raw and closes it on failure.
		switch {
		case ctx.Err() != nil:
			return nil, ctx.Err()
		case errors.Is(err, sshconnections.ErrHostKeyMismatch):
			return nil, sshconnections.ErrHostKeyMismatch
		// x/crypto/ssh does not export an authentication rejection type.
		case strings.HasPrefix(err.Error(), "ssh: handshake failed: ssh: unable to authenticate,"):
			return nil, sshconnections.ErrAuthFailed
		default:
			return nil, sshconnections.ErrUnavailable
		}
	}
	return &connection{Client: ssh.NewClient(client, chans, requests), stop: stop}, nil
}

func unavailable(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return sshconnections.ErrUnavailable
}
