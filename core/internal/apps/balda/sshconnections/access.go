package sshconnections

import (
	"context"
	"errors"
	"io"
	"sync"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/acplaunch"
	"golang.org/x/crypto/ssh"
)

// Transport authenticates a new connection with the supplied signer for each
// operation. It returns only public errors and never retains the credentials.
type Transport interface {
	Check(ctx context.Context, conn Connection, signer ssh.Signer) error
	WorkingDirectory(ctx context.Context, conn Connection, signer ssh.Signer) (string, error)
	Dial(ctx context.Context, conn Connection, signer ssh.Signer, cwd string, target acplaunch.Target) (io.ReadWriteCloser, error)
}

// Check verifies login for the version the administrator requested.
func (s *Service) Check(ctx context.Context, id string, expectedVersion int64) error {
	if expectedVersion < 1 {
		return ErrInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	a, err := s.acquire(ctx, id, expectedVersion)
	if err != nil {
		return err
	}
	defer a.release()
	return s.transport.Check(ctx, a.conn, a.signer)
}

// WorkingDirectory discovers the remote login directory before preparing ACP.
func (s *Service) WorkingDirectory(ctx context.Context, id string) (string, error) {
	a, err := s.acquire(ctx, id, 0)
	if err != nil {
		return "", err
	}
	defer a.release()
	return s.transport.WorkingDirectory(ctx, a.conn, a.signer)
}

// Dial opens one ACP attempt. The caller must close the stream even after EOF.
func (s *Service) Dial(ctx context.Context, id, cwd string, target acplaunch.Target) (io.ReadWriteCloser, error) {
	return s.dialVersion(ctx, id, cwd, target, 0)
}

// ProbeVersion reads only the public SSH revision.
func (s *Service) ProbeVersion(ctx context.Context, id string) (int64, error) {
	c, err := s.Get(ctx, id)
	return c.Version, err
}

// ProbeDirectory and ProbeDial reject a key or host change during setup.
func (s *Service) ProbeDirectory(ctx context.Context, id string, version int64) (string, error) {
	if version < 1 {
		return "", ErrInvalid
	}
	a, err := s.acquire(ctx, id, version)
	if err != nil {
		return "", err
	}
	defer a.release()
	return s.transport.WorkingDirectory(ctx, a.conn, a.signer)
}

func (s *Service) ProbeDial(ctx context.Context, id, cwd string, target acplaunch.Target, version int64) (io.ReadWriteCloser, error) {
	if version < 1 {
		return nil, ErrInvalid
	}
	return s.dialVersion(ctx, id, cwd, target, version)
}

func (s *Service) dialVersion(ctx context.Context, id, cwd string, target acplaunch.Target, version int64) (io.ReadWriteCloser, error) {
	a, err := s.acquire(ctx, id, version)
	if err != nil {
		return nil, err
	}
	stream, err := s.transport.Dial(ctx, a.conn, a.signer, cwd, target)
	if err != nil {
		a.release()
		return nil, err
	}
	release := a.release
	return &leasedStream{
		ReadWriteCloser: stream,
		close: sync.OnceValue(func() error {
			defer release()
			return stream.Close()
		}),
	}, nil
}

type leasedStream struct {
	io.ReadWriteCloser
	close func() error
}

func (s *leasedStream) Close() error { return s.close() }

type access struct {
	conn    Connection
	signer  ssh.Signer
	release func()
}

func (s *Service) acquire(ctx context.Context, id string, expected int64) (access, error) {
	if err := ctx.Err(); err != nil {
		return access{}, err
	}
	if s.transport == nil {
		return access{}, ErrUnavailable
	}
	r, release, err := s.store.Acquire(ctx, id)
	if err != nil {
		// Only the versioned administration check distinguishes a retired
		// connection. Runtime key acquisition intentionally hides this detail.
		if expected > 0 && errors.Is(err, ErrUnavailable) && ctx.Err() == nil {
			if _, lookupErr := s.Get(ctx, id); errors.Is(lookupErr, ErrNotFound) {
				return access{}, ErrNotFound
			}
		}
		if ctx.Err() != nil {
			return access{}, ctx.Err()
		}
		return access{}, err
	}
	if r.ID != id || (expected != 0 && expected != r.Version) {
		release()
		return access{}, ErrConflict
	}
	signer, err := s.signer(r)
	if err != nil {
		release()
		return access{}, err
	}
	return access{conn: r.Connection, signer: signer, release: release}, nil
}
