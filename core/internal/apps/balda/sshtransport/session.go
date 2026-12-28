package sshtransport

import (
	"context"
	"io"
	"path"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/baldaworks/balda/core/internal/apps/balda/sshconnections"
)

const maxDirectoryBytes = 4096

func validDirectory(dir string) bool {
	return len(dir) <= maxDirectoryBytes && path.IsAbs(dir) && utf8.ValidString(dir) && !strings.ContainsAny(dir, "\x00\r\n")
}

func (c *connection) directory(ctx context.Context) (string, error) {
	session, err := c.NewSession()
	if err != nil {
		return "", unavailable(ctx)
	}
	session.Stderr = io.Discard
	stdout, err := session.StdoutPipe()
	if err != nil || session.Start("pwd -P") != nil {
		return "", unavailable(ctx)
	}
	// Read one byte beyond the maximum plus LF. A producer that never
	// stops writing cannot block Wait after exceeding the limit.
	output, err := io.ReadAll(io.LimitReader(stdout, maxDirectoryBytes+2))
	if err != nil || len(output) > maxDirectoryBytes+1 {
		_ = c.Close()
	}
	if waitErr := session.Wait(); err != nil || waitErr != nil || ctx.Err() != nil {
		return "", unavailable(ctx)
	}
	dir, ok := strings.CutSuffix(string(output), "\n")
	if !ok || !validDirectory(dir) {
		return "", sshconnections.ErrUnavailable
	}
	return dir, nil
}

func (c *connection) start(command string) (*agentStream, error) {
	session, err := c.NewSession()
	if err != nil {
		return nil, sshconnections.ErrUnavailable
	}
	session.Stderr = io.Discard
	in, err := session.StdinPipe()
	if err != nil {
		return nil, sshconnections.ErrUnavailable
	}
	out, err := session.StdoutPipe()
	if err != nil || session.Start(command) != nil {
		return nil, sshconnections.ErrUnavailable
	}
	return &agentStream{
		in:  in,
		out: out,
		close: sync.OnceFunc(func() {
			// Close the socket before waiting. A peer need not read a
			// channel close message or report an exit status.
			_ = c.Close()
			_ = session.Wait()
		}),
	}, nil
}

type agentStream struct {
	in    io.Writer
	out   io.Reader
	close func()
}

func (s *agentStream) Read(p []byte) (int, error) {
	n, err := s.out.Read(p)
	if err != nil && err != io.EOF {
		return n, io.ErrClosedPipe
	}
	return n, err
}

func (s *agentStream) Write(p []byte) (int, error) {
	n, err := s.in.Write(p)
	if err != nil {
		return n, io.ErrClosedPipe
	}
	return n, nil
}

func (s *agentStream) Close() error {
	s.close()
	return nil
}
