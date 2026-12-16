package integrationruntime

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/baldaworks/balda/internal/apps/balda/deliverycmd"
	"github.com/baldaworks/balda/internal/apps/balda/integrationcmd"
)

var errInactive = errors.New("integration is inactive")
var errPending = errors.New("integration is not ready")

func (m *Manager) acquire(channel, id string) (*activation, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a := m.entries[integrationcmd.ID(id)]
	if m.stopped || a == nil || a.record.ChannelType != channel || !a.record.Enabled {
		return nil, errInactive
	}
	if a.phase != integrationcmd.Connected {
		return nil, errPending
	}
	a.inflight.Add(1)
	return a, nil
}

// Deliver performs selection on every attempt, including edits and retries.
func (m *Manager) Deliver(ctx context.Context, loc deliverycmd.Locator, op deliverycmd.Operation) (deliverycmd.Result, error) {
	a, err := m.acquire(loc.ChannelType, loc.IntegrationID)
	if err == errPending {
		return deliverycmd.Result{}, deliverycmd.RetryableError(err)
	}
	if err != nil {
		return deliverycmd.Result{}, deliverycmd.PermanentError(err)
	}
	defer a.inflight.Done()
	return a.client.Adapter.Deliver(ctx, loc, op)
}

// ServeHTTP receives paths relative to /gateway. Unknown paths never reach
// a client. The selected transport still authenticates the callback.
func (m *Manager) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	gateway, tail, ok := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	channel := m.gateways[gateway]
	id, endpoint, suffix := strings.Cut(tail, "/")
	if !ok || channel == "" || r.URL.RawPath != "" || suffix && (endpoint == "" || strings.Contains(endpoint, "/")) {
		http.NotFound(w, r)
		return
	}
	a, err := m.acquire(channel, id)
	if err == errPending {
		http.Error(w, "integration unavailable", http.StatusServiceUnavailable)
		return
	}
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer a.inflight.Done()
	handler := a.client.Callbacks[endpoint]
	if handler == nil {
		http.NotFound(w, r)
		return
	}
	handler.ServeHTTP(w, r)
}
