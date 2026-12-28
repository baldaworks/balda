// Package integrationruntime owns the live clients for managed connections.
// Adapters own protocol negotiation, callback verification and SDK cleanup.
package integrationruntime

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"

	"github.com/baldaworks/balda/core/internal/apps/balda/deliverycmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/integrationcmd"
	"github.com/google/uuid"
)

// Records supplies only committed configurations. Factories receive their
// own credential readers through composition.
type Records interface {
	OriginalRoutes(ctx context.Context) ([]integrationcmd.OriginalRoute, error)
	ConfirmCallback(ctx context.Context, id integrationcmd.ID, endpoint string) error
	List(ctx context.Context) ([]integrationcmd.Record, error)
	Get(ctx context.Context, id integrationcmd.ID) (integrationcmd.Record, error)
}

// Factory is installed once per transport. Open uses the lifetime context,
// not a management request. Event loops wait for ready before accepting work.
type Factory struct {
	// PreviousEndpoints maps a fixed legacy suffix to its current endpoint.
	PreviousEndpoints map[string]string
	ChannelType       string
	Gateway           string
	Open              func(ctx context.Context, record integrationcmd.Record, ready <-chan struct{}) (Client, error)
}

// Client owns one activation. Its callbacks are keyed by a single path
// segment, or the empty string for a callback directly on the UUID.
type Client struct {
	OnStartup func(context.Context)
	// These optional operations share the same admission and drain as delivery.
	CreateTopic  func(context.Context, int64, string) (deliverycmd.Locator, error)
	CloseTopic   func(context.Context, deliverycmd.Locator) error
	CloseSession func(context.Context, deliverycmd.Locator) error
	// Done closes if a long-lived event receiver exits unexpectedly.
	Done      <-chan struct{}
	Adapter   deliverycmd.Adapter
	Callbacks map[string]http.Handler
	Close     func()
}

type activation struct {
	startup     bool
	failureCode string
	record      integrationcmd.Record
	phase       integrationcmd.Phase
	client      Client
	cancel      context.CancelFunc
	done        <-chan struct{}
	inflight    sync.WaitGroup
}

// Manager publishes one activation per UUID for both directions. The mutex
// protects admission and revision changes only. No SDK call runs under it.
type Manager struct {
	origins   map[string]integrationcmd.ID
	confirmed map[callbackKey]bool
	records   Records
	factories map[string]Factory
	gateways  map[string]string
	mu        sync.Mutex
	entries   map[integrationcmd.ID]*activation
	started   bool
	stopped   bool
	workers   sync.WaitGroup
}

func New(records Records, factories []Factory) (*Manager, error) {
	if records == nil {
		return nil, integrationcmd.ErrUnavailable
	}
	m := &Manager{records: records, factories: make(map[string]Factory), gateways: make(map[string]string)}
	if err := m.Configure(factories); err != nil {
		return nil, err
	}
	return m, nil
}

// Configure installs the composition root's factories before Prepare. This
// allows their own delivery dependencies to use the same router.
func (m *Manager) Configure(factories []Factory) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.entries != nil || len(m.factories) != 0 || m.stopped {
		return integrationcmd.ErrConflict
	}
	byType := make(map[string]Factory)
	gateways := make(map[string]string)
	for _, f := range factories {
		if f.Open == nil || f.ChannelType == "" || f.Gateway == "" || strings.ContainsAny(f.Gateway, "/\\?#%") || gateways[f.Gateway] != "" || byType[f.ChannelType].Open != nil {
			return errors.New("invalid or duplicate transport factory")
		}
		byType[f.ChannelType] = f
		gateways[f.Gateway] = f.ChannelType
	}
	m.factories, m.gateways = byType, gateways
	return nil
}

func pending(r integrationcmd.Record) (*activation, error) {
	id, err := uuid.Parse(string(r.ID))
	if err != nil || id == uuid.Nil || id.String() != string(r.ID) || r.Version == 0 || r.ChannelType == "" || r.Enabled && r.Deleted {
		return nil, integrationcmd.ErrConflict
	}
	a := &activation{record: r, phase: integrationcmd.Disabled}
	if r.Enabled {
		a.phase = integrationcmd.Connecting
	}
	return a, nil
}

// Prepare publishes the complete desired set before recovery, without
// starting any transport or waiting for external services.
func (m *Manager) Prepare(ctx context.Context) error {
	records, err := m.records.List(ctx)
	if err != nil {
		return err
	}
	entries := make(map[integrationcmd.ID]*activation, len(records))
	for _, r := range records {
		a, err := pending(r)
		if err != nil || entries[r.ID] != nil {
			return integrationcmd.ErrConflict
		}
		entries[r.ID] = a
	}
	routes, err := m.records.OriginalRoutes(ctx)
	if err != nil {
		return err
	}
	origins := make(map[string]integrationcmd.ID)
	confirmed := make(map[callbackKey]bool)
	for _, route := range routes {
		entry := entries[route.ID]
		if entry == nil || entry.record.ChannelType != route.ChannelType || origins[route.ChannelType] != "" && origins[route.ChannelType] != route.ID {
			return integrationcmd.ErrConflict
		}
		origins[route.ChannelType] = route.ID
		if route.ConfirmedEndpoint != "" {
			confirmed[callbackKey{route.ID, route.ConfirmedEndpoint}] = true
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.entries != nil || m.stopped {
		return integrationcmd.ErrConflict
	}
	m.entries = entries
	m.origins = origins
	m.confirmed = confirmed
	return nil
}

// Configured reports whether the composition root supplied managed factories.
func (m *Manager) Configured() bool { return m != nil && len(m.factories) > 0 }

// Managed switches the outbound router away from static singletons.
func (m *Manager) Managed() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.entries != nil
}

// Start is called after the shared HTTP listener is ready.
func (m *Manager) Start(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.entries == nil || m.started || m.stopped {
		return integrationcmd.ErrConflict
	}
	m.started = true
	for _, a := range m.entries {
		a.startup = true
		m.launch(a, nil)
	}
	return nil
}

// Disable closes admission using the revision returned by the successful
// write. A subsequent database failure must not leave the old client active.
func (m *Manager) Disable(rev integrationcmd.Revision) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.entries == nil || m.stopped {
		return integrationcmd.ErrUnavailable
	}
	old := m.entries[rev.ID]
	if old == nil {
		// An immediate disable can overtake first publication. Keep the
		// revision even though no client has supplied a channel type yet.
		m.entries[rev.ID] = &activation{record: integrationcmd.Record{Revision: rev}, phase: integrationcmd.Disabled}
		return nil
	}
	if old.record.Version > rev.Version || old.record.Deleted {
		return integrationcmd.ErrConflict
	}
	if old.record.Version == rev.Version {
		if old.record.Enabled {
			return integrationcmd.ErrConflict
		}
		return nil
	}
	if old.cancel != nil {
		old.cancel()
	}
	r := old.record
	r.Revision, r.Enabled = rev, false
	m.entries[rev.ID] = &activation{record: r, phase: integrationcmd.Disabled, done: old.done}
	return nil
}

// Apply fences the previous revision immediately. Only a failed activation
// may be retried at the same revision.
func (m *Manager) Apply(ctx context.Context, rev integrationcmd.Revision) error {
	r, err := m.records.Get(ctx, rev.ID)
	if err != nil {
		return err
	}
	if r.Revision != rev {
		return integrationcmd.ErrConflict
	}
	return m.Publish(r)
}

// Publish fences the previous client directly from a committed snapshot.
// No second read or request context can prevent the handoff after commit.
func (m *Manager) Publish(r integrationcmd.Record) error {
	rev := r.Revision
	a, err := pending(r)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.entries == nil || m.stopped {
		return integrationcmd.ErrUnavailable
	}
	var previous <-chan struct{}
	if old := m.entries[rev.ID]; old != nil {
		if old.record.ChannelType != "" && old.record.ChannelType != r.ChannelType || old.record.Deleted || old.record.Version > rev.Version ||
			old.record.AccountKey != "" && old.record.AccountKey != r.AccountKey {
			return integrationcmd.ErrConflict
		}
		if old.record.Version == rev.Version && old.phase != integrationcmd.Failed {
			return nil
		}
		if old.cancel != nil {
			old.cancel()
		}
		previous = old.done
	}
	m.entries[rev.ID] = a
	if m.started {
		m.launch(a, previous)
	}
	return nil
}

// launch is called with the manager locked. Chaining completion per ID
// prevents overlap even when an SDK ignores cancellation during Open.
func (m *Manager) launch(a *activation, previous <-chan struct{}) {
	a.done = previous
	if !a.record.Enabled {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	a.cancel, a.done = cancel, done
	m.workers.Add(1)
	go func() {
		defer m.workers.Done()
		defer close(done)
		defer cancel()
		if previous != nil {
			<-previous
		}
		if ctx.Err() != nil {
			return
		}
		m.run(ctx, a)
	}()
}

func (m *Manager) run(ctx context.Context, a *activation) {
	ready := make(chan struct{})
	factory := m.factories[a.record.ChannelType]
	var client Client
	var err error
	if factory.Open != nil {
		client, err = factory.Open(ctx, a.record, ready)
	}
	if client.Close != nil {
		defer client.Close()
	}
	defer a.cancel()
	m.mu.Lock()
	if m.stopped || m.entries[a.record.ID] != a || ctx.Err() != nil {
		m.mu.Unlock()
		return
	}
	if err != nil || client.Adapter == nil {
		a.phase = integrationcmd.Failed
		switch {
		case errors.Is(err, integrationcmd.ErrIdentity):
			a.failureCode = "identity"
		case errors.Is(err, integrationcmd.ErrRegistration):
			a.failureCode = "registration"
		default:
			a.failureCode = "activation"
		}
		m.mu.Unlock()
		return
	}
	a.client, a.phase = client, integrationcmd.Connected
	close(ready)
	if a.startup && client.OnStartup != nil {
		a.inflight.Add(1)
		go func() {
			defer a.inflight.Done()
			client.OnStartup(ctx)
		}()
	}
	m.mu.Unlock()
	select {
	case <-ctx.Done():
	case <-client.Done:
		m.mu.Lock()
		if m.entries[a.record.ID] == a && !m.stopped {
			a.phase, a.failureCode = integrationcmd.Failed, "receiver"
		}
		m.mu.Unlock()
		a.cancel()
	}
	a.inflight.Wait()
	a.client = Client{}
}

// Status projects only safe metadata for the selected instance.
func (m *Manager) Status(id integrationcmd.ID) (integrationcmd.Status, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a := m.entries[id]
	if m.stopped || a == nil || a.record.Deleted {
		return integrationcmd.Status{}, false
	}
	return integrationcmd.Status{Revision: a.record.Revision, ChannelType: a.record.ChannelType, Phase: a.phase, FailureCode: a.failureCode}, true
}

// Stop closes admission before canceling all clients. The caller bounds
// waiting without allowing a late start to republish its client.
func (m *Manager) Stop(ctx context.Context) error {
	m.mu.Lock()
	m.stopped = true
	for _, a := range m.entries {
		if a.cancel != nil {
			a.cancel()
		}
	}
	m.mu.Unlock()
	done := make(chan struct{})
	go func() { m.workers.Wait(); close(done) }()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
