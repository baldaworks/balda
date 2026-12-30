package providers

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
	acpagent "github.com/metalagman/go-adk-acpagent/v3"
)

var (
	ErrProbeExpired = errors.New("ACP check expired")
	ErrProbeLimit   = errors.New("ACP check limit reached")
)

type ProbeOwner struct{ Operator, Session string }

type probe struct {
	mu             sync.Mutex
	id             string
	owner          ProbeOwner
	target         ProbeTarget
	sshVersion     int64
	session        *acpagent.ConfigProbe
	offset         uint64
	selected       []ACPOption
	idle, deadline time.Time
	timer          *time.Timer
	closed         bool
}

func (p *probe) expiry() time.Time {
	if p.idle.Before(p.deadline) {
		return p.idle
	}
	return p.deadline
}

type Probes struct {
	service *Service
	ssh     ProbeSSH
	cwd     string
	mu      sync.Mutex
	active  map[string]*probe
	stopped bool
}

func NewProbes(service *Service, ssh ProbeSSH, cwd string) *Probes {
	m := &Probes{service: service, ssh: ssh, cwd: cwd, active: map[string]*probe{}}
	return m
}

func (m *Probes) reserve(p *probe) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stopped {
		return ErrUnavailable
	}
	count := 0
	for _, other := range m.active {
		if other.owner.Operator == p.owner.Operator {
			count++
		}
	}
	if count >= 2 || len(m.active) >= 16 {
		return ErrProbeLimit
	}
	m.active[p.id] = p
	return nil
}

// release is called with p.mu held. Never hold the registry lock across I/O.
func (m *Probes) release(p *probe) {
	if p.closed {
		return
	}
	p.closed = true
	if p.timer != nil {
		p.timer.Stop()
	}
	if p.session != nil {
		_ = p.session.Close()
	}
	m.mu.Lock()
	delete(m.active, p.id)
	m.mu.Unlock()
}

func (m *Probes) watch(p *probe) {
	if p.timer == nil {
		p.timer = time.AfterFunc(time.Until(p.expiry()), func() {
			p.mu.Lock()
			defer p.mu.Unlock()
			if !p.closed && !time.Now().Before(p.expiry()) {
				m.release(p)
			}
		})
	}
	session := p.session
	go func() {
		<-session.Done()
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.session == session {
			m.release(p)
		}
	}()
}

func (m *Probes) Connect(ctx context.Context, owner ProbeOwner, target ProbeTarget) (ProbeView, error) {
	if ctx.Err() != nil {
		return ProbeView{}, ctx.Err()
	}
	if owner.Operator == "" || owner.Session == "" {
		return ProbeView{}, ErrInvalid
	}
	now := time.Now()
	p := &probe{id: uuid.NewString(), owner: owner, target: target, idle: now.Add(5 * time.Minute), deadline: now.Add(15 * time.Minute)}
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := m.reserve(p); err != nil {
		return ProbeView{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := m.restart(ctx, p, true); err != nil {
		m.release(p)
		return ProbeView{}, err
	}
	v, err := p.view()
	if err != nil || ctx.Err() != nil {
		m.release(p)
		return ProbeView{}, ErrUnavailable
	}
	m.watch(p)
	return v, nil
}

func (m *Probes) lookup(owner ProbeOwner, id string) (*probe, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.active[id]
	if p == nil {
		return nil, ErrProbeExpired
	}
	if p.owner != owner {
		return nil, ErrNotFound
	}
	return p, nil
}

func (m *Probes) lock(ctx context.Context, owner ProbeOwner, id string) (*probe, error) {
	p, err := m.lookup(owner, id)
	if err != nil {
		return nil, err
	}
	if !p.mu.TryLock() {
		return nil, ErrConflict
	}
	if p.closed || !time.Now().Before(p.expiry()) {
		m.release(p)
		p.mu.Unlock()
		return nil, ErrProbeExpired
	}
	if p.sshVersion != 0 {
		version, err := m.ssh.ProbeVersion(ctx, p.target.ConnectionID)
		if err != nil || version != p.sshVersion {
			m.release(p)
			p.mu.Unlock()
			return nil, ErrConflict
		}
	}
	return p, nil
}

func (m *Probes) Read(ctx context.Context, owner ProbeOwner, id string) (ProbeView, error) {
	p, err := m.lock(ctx, owner, id)
	if err != nil {
		return ProbeView{}, err
	}
	defer p.mu.Unlock()
	v, err := p.view()
	if err != nil {
		m.release(p)
	}
	return v, err
}

func (m *Probes) Change(ctx context.Context, owner ProbeOwner, id string, revision uint64, o ACPOption, reset bool) (ProbeView, error) {
	p, err := m.lock(ctx, owner, id)
	if err != nil {
		return ProbeView{}, err
	}
	defer p.mu.Unlock()
	v, err := p.view()
	if err != nil {
		m.release(p)
		return ProbeView{}, err
	}
	if v.Revision != revision {
		return ProbeView{}, ErrConflict
	}
	index := slices.IndexFunc(p.selected, func(old ACPOption) bool { return old.ID == o.ID })
	ctx, cancel := context.WithTimeout(ctx, min(30*time.Second, time.Until(p.expiry())))
	defer cancel()
	if reset {
		if index < 0 {
			return ProbeView{}, ErrInvalid
		}
		p.selected = slices.Delete(p.selected, index, index+1)
		if err := m.restart(ctx, p, false); err != nil {
			m.release(p)
			return ProbeView{}, err
		}
		m.watch(p)
	} else {
		if index < 0 && len(p.selected) >= 128 || validateOptions(p.target.Driver, []ACPOption{o}) != nil || !available(v.Fields, o, false) {
			return ProbeView{}, ErrInvalid
		}
		if _, err := p.session.Set(ctx, revision-p.offset, optionValue(o)); err != nil {
			if ctx.Err() == nil && p.session.Snapshot().Revision != revision-p.offset {
				return ProbeView{}, ErrConflict
			}
			m.release(p)
			return ProbeView{}, ErrUnavailable
		}
		if index >= 0 {
			p.selected[index] = o
		} else {
			model := slices.ContainsFunc(v.Fields, func(f ProbeField) bool { return f.ID == o.ID && f.Category == "model" })
			if model {
				p.selected = slices.Insert(p.selected, 0, o)
			} else {
				p.selected = append(p.selected, o)
			}
		}
	}
	if ctx.Err() != nil {
		m.release(p)
		return ProbeView{}, ErrUnavailable
	}
	p.idle = time.Now().Add(5 * time.Minute)
	p.timer.Reset(time.Until(p.expiry()))
	v, err = p.view()
	if err != nil {
		m.release(p)
	}
	return v, err
}

func (m *Probes) Disconnect(owner ProbeOwner, id string) error {
	p, err := m.lookup(owner, id)
	if errors.Is(err, ErrProbeExpired) {
		return nil
	}
	if err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	m.release(p)
	return nil
}

func (m *Probes) Close() {
	m.mu.Lock()
	m.stopped = true
	var active []*probe
	for _, p := range m.active {
		active = append(active, p)
	}
	m.mu.Unlock()
	var wg sync.WaitGroup
	for _, p := range active {
		wg.Go(func() { p.mu.Lock(); defer p.mu.Unlock(); m.release(p) })
	}
	wg.Wait()
}
