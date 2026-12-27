package agent

import (
	"context"
	"errors"
	"io"
	"iter"
	"sync"
	"time"

	"github.com/baldaworks/runtime/v2/agentproduct"
	acpagent "github.com/metalagman/go-adk-acpagent/v3"
	adkagent "google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/session"
)

var (
	errSSHClosed      = errors.New("SSH agent closed")
	errSSHUnavailable = errors.New("SSH agent unavailable")
)

type sshBuildFunc func(lifetime context.Context, cwd string, remaining time.Duration, wrapDial func(acpagent.DialFunc) acpagent.DialFunc, confirmedModel string) (*RuntimeProduct, error)

// sshProduct belongs to one pinned provider. Passive operations only see the
// outer agent. A turn and the model controls share the same live ACP product.
type sshProduct struct {
	name      string
	timeout   time.Duration
	verify    func(context.Context) error
	directory func(context.Context) (string, error)
	build     sshBuildFunc

	mu             sync.Mutex
	current        *sshInstance
	confirmedModel string
	closed         bool
}

// Each attempt owns its cancellation. A late disconnect must never invalidate
// the next attempt. Closing ready publishes the result to all current callers.
type sshInstance struct {
	confirmedModel string
	cancel         context.CancelFunc
	lifetime       context.Context
	ready          chan struct{}
	product        *RuntimeProduct
	cwd            string
	err            error
}

func newSSHProduct(
	name, description string,
	startupTimeout time.Duration,
	verify func(context.Context) error,
	workingDirectory func(context.Context) (string, error),
	build sshBuildFunc,
) (*RuntimeProduct, error) {
	if startupTimeout <= 0 || verify == nil || workingDirectory == nil || build == nil {
		return nil, errSSHUnavailable
	}
	p := &sshProduct{name: name, timeout: startupTimeout, verify: verify, directory: workingDirectory, build: build}
	ag, err := adkagent.New(adkagent.Config{Name: name, Description: description, Run: p.run})
	if err != nil {
		return nil, err
	}
	return NewRuntimeProduct(ag, p, p.close)
}

func (p *sshProduct) close() error {
	p.mu.Lock()
	p.closed = true
	s := p.current
	p.current = nil
	p.mu.Unlock()
	if s == nil {
		return nil
	}
	s.cancel()
	<-s.ready
	return closeRuntimeProduct(s.product)
}

func (p *sshProduct) acquire(ctx context.Context, sess session.Session) (*sshInstance, error) {
	if ctx == nil || sess == nil {
		return nil, errSSHUnavailable
	}
	// Check the persisted ADK session again on every turn and control call.
	// Legacy sessions can still carry a branch after workspace mode changes.
	branch, err := sess.State().Get(BaldaSessionBranchStateKey)
	if err != nil && !errors.Is(err, session.ErrStateKeyNotExist) {
		return nil, ErrSSHWorkspace
	}
	if err == nil && branch != "" && branch != workspaceBranchNA {
		return nil, ErrSSHWorkspace
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil, errSSHClosed
	}
	s := p.current
	if s == nil || s.lifetime.Err() != nil {
		// The first request owns startup only. Keep no request data or
		// deadline in the stream lifetime.
		lifetime, cancel := context.WithCancel(context.Background())
		s = &sshInstance{confirmedModel: p.confirmedModel, ready: make(chan struct{}), lifetime: lifetime, cancel: cancel}
		p.current = s
		p.mu.Unlock()
		s.err = p.open(ctx, s)
		if s.err != nil {
			cancel()
		}
		close(s.ready)
	} else {
		p.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-s.ready:
		}
		if s.err == nil {
			if err := p.verify(ctx); err != nil {
				return nil, err
			}
		}
	}
	if s.err != nil {
		return nil, s.err
	}
	if s.lifetime.Err() != nil {
		return nil, errSSHClosed
	}
	return s, ctx.Err()
}

func (p *sshProduct) open(ctx context.Context, s *sshInstance) error {
	startup, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	stop := context.AfterFunc(s.lifetime, cancel)
	defer stop()

	if err := p.verify(startup); err != nil {
		return err
	}
	cwd, err := p.directory(startup)
	if err != nil {
		return err
	}
	deadline, _ := startup.Deadline()
	remaining := time.Until(deadline)
	if err := startup.Err(); err != nil {
		return err
	}
	if remaining <= 0 {
		return context.DeadlineExceeded
	}

	s.cwd = cwd
	stopBuild := context.AfterFunc(startup, s.cancel)
	s.product, err = p.build(s.lifetime, cwd, remaining, s.wrapDial, s.confirmedModel)
	stopBuild()
	// The ACP client closes its owned stream on EOF, including while idle.
	// Close asynchronously to avoid re-entering the client's shutdown lock.
	context.AfterFunc(s.lifetime, func() { _ = closeRuntimeProduct(s.product) })
	if err != nil || s.product == nil || s.product.Control == nil {
		return errSSHUnavailable
	}
	return startup.Err()
}

func (s *sshInstance) wrapDial(dial acpagent.DialFunc) acpagent.DialFunc {
	return func(ctx context.Context) (io.ReadWriteCloser, error) {
		if dial == nil {
			s.cancel()
			return nil, errSSHUnavailable
		}
		stream, err := dial(ctx)
		if err != nil {
			s.cancel()
			return nil, err
		}
		if stream == nil {
			s.cancel()
			return nil, errSSHUnavailable
		}
		return &sshStream{ReadWriteCloser: stream, cancel: s.cancel}, nil
	}
}

type sshStream struct {
	io.ReadWriteCloser
	cancel context.CancelFunc
}

func (s *sshStream) Close() error {
	s.cancel()
	return s.ReadWriteCloser.Close()
}

func (p *sshProduct) run(ctx adkagent.InvocationContext) iter.Seq2[*session.Event, error] {
	return func(yield func(*session.Event, error) bool) {
		s, err := p.acquire(ctx, ctx.Session())
		if err != nil {
			yield(nil, err)
			return
		}
		// ACP permission callbacks inherit the prompt context. Invalidate
		// pending reviews on disconnect even if the caller stays alive.
		turn, cancel := context.WithCancel(ctx)
		defer cancel()
		stop := context.AfterFunc(s.lifetime, cancel)
		defer stop()
		view := sshInvocation{InvocationContext: ctx.WithContext(turn), cwd: s.cwd, owner: p.name}
		for event, err := range s.product.Agent.Run(view) {
			if event != nil {
				delete(event.Actions.StateDelta, acpagent.CWDStateKey)
			}
			if err != nil && ctx.Err() == nil && s.lifetime.Err() != nil {
				err = errSSHUnavailable
			}
			if !yield(event, err) || err != nil {
				return
			}
		}
	}
}

func (p *sshProduct) Inspect(ctx context.Context, sess session.Session) agentproduct.SessionControlSnapshot {
	s, err := p.acquire(ctx, sess)
	if errors.Is(err, errSSHClosed) {
		return agentproduct.SessionControlSnapshot{Status: agentproduct.ControlClosed, Reason: agentproduct.ReasonClosed}
	}
	if err != nil {
		return agentproduct.SessionControlSnapshot{Status: agentproduct.ControlFailed, Reason: agentproduct.ReasonPreDispatch}
	}
	return s.product.Control.Inspect(ctx, sshSession{Session: sshModelSessionView(sess), cwd: s.cwd, owner: p.name})
}

func (p *sshProduct) ValidateModel(ctx context.Context, sess session.Session, model string) agentproduct.ModelValidation {
	s, err := p.acquire(ctx, sess)
	if errors.Is(err, errSSHClosed) {
		return agentproduct.ModelValidation{Status: agentproduct.ModelClosed, Reason: agentproduct.ReasonClosed}
	}
	if err != nil {
		return agentproduct.ModelValidation{Status: agentproduct.ModelFailed, Reason: agentproduct.ReasonPreDispatch}
	}
	return s.product.Control.ValidateModel(ctx, sshSession{Session: sshModelSessionView(sess), cwd: s.cwd, owner: p.name}, model)
}

func (p *sshProduct) ChangeModel(ctx context.Context, sess session.Session, model string) agentproduct.ModelChange {
	s, err := p.acquire(ctx, sess)
	if errors.Is(err, errSSHClosed) {
		return agentproduct.ModelChange{Status: agentproduct.ModelChangeClosed, Reason: agentproduct.ReasonClosed}
	}
	if err != nil {
		return agentproduct.ModelChange{Status: agentproduct.ModelChangeFailed, Reason: agentproduct.ReasonPreDispatch}
	}
	change := s.product.Control.ChangeModel(ctx, sshSession{Session: sshModelSessionView(sess), cwd: s.cwd, owner: p.name}, model)
	if change.Status == agentproduct.ModelApplied {
		p.mu.Lock()
		if p.current == s {
			p.confirmedModel = model
		}
		p.mu.Unlock()
	}
	return change
}

func (*sshProduct) FastForwardUnsupported() bool { return true }

func (*sshProduct) FastForward(context.Context, session.Session, agentproduct.ContextPackage) agentproduct.ContextChange {
	return agentproduct.UnsupportedFastForward()
}
