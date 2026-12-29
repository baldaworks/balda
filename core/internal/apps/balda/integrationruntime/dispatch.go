package integrationruntime

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/deliverycmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/integrationcmd"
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
	a, err := m.acquireLocator(&loc)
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
	previous := m.factories[channel].PreviousEndpoints
	var confirm callbackKey
	m.mu.Lock()
	origin := m.origins[channel]
	if mapped, old := previous[id]; old && !suffix {
		if origin == "" || m.confirmed[callbackKey{origin, id}] {
			m.mu.Unlock()
			http.NotFound(w, r)
			return
		}
		id, endpoint = string(origin), mapped
	} else if origin != "" && string(origin) == id {
		for old, current := range previous {
			key := callbackKey{origin, old}
			if current == endpoint && !m.confirmed[key] {
				confirm = key
			}
		}
	}
	m.mu.Unlock()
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
	if confirm.id == "" {
		handler.ServeHTTP(w, r)
		return
	}
	response := &observedResponse{ResponseWriter: w}
	handler.ServeHTTP(response, r)
	if r.Method != http.MethodPost || response.status < 200 || response.status >= 300 {
		return
	}
	// The provider has reached its UUID with valid credentials. Persist
	// each endpoint separately. Retry a failed write on the next success.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 3*time.Second)
	defer cancel()
	if m.records.ConfirmCallback(ctx, confirm.id, confirm.endpoint) == nil {
		m.mu.Lock()
		m.confirmed[confirm] = true
		m.mu.Unlock()
	}
}

type callbackKey struct {
	id       integrationcmd.ID
	endpoint string
}

type observedResponse struct {
	http.ResponseWriter
	status int
}

func (w *observedResponse) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (w *observedResponse) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}
func (w *observedResponse) Write(body []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(body)
}

func (m *Manager) acquireLocator(loc *deliverycmd.Locator) (*activation, error) {
	if loc.IntegrationID == "" {
		m.mu.Lock()
		loc.IntegrationID = string(m.origins[loc.ChannelType])
		m.mu.Unlock()
	}
	return m.acquire(loc.ChannelType, loc.IntegrationID)
}

func (m *Manager) CreateTopicLocator(ctx context.Context, origin deliverycmd.Locator, chatID int64, name string) (deliverycmd.Locator, error) {
	a, err := m.acquireLocator(&origin)
	if err != nil {
		return deliverycmd.Locator{}, err
	}
	defer a.inflight.Done()
	if a.client.CreateTopic == nil {
		return deliverycmd.Locator{}, errInactive
	}
	loc, err := a.client.CreateTopic(ctx, chatID, name)
	if err != nil {
		return deliverycmd.Locator{}, err
	}
	loc.IntegrationID = origin.IntegrationID
	return loc, nil
}

func (m *Manager) CloseTopic(ctx context.Context, loc deliverycmd.Locator) error {
	a, err := m.acquireLocator(&loc)
	if err != nil {
		return err
	}
	defer a.inflight.Done()
	if a.client.CloseTopic == nil {
		return errInactive
	}
	return a.client.CloseTopic(ctx, loc)
}

func (m *Manager) CloseSession(ctx context.Context, loc deliverycmd.Locator) error {
	a, err := m.acquireLocator(&loc)
	if err != nil {
		return err
	}
	defer a.inflight.Done()
	if a.client.CloseSession == nil {
		return errInactive
	}
	return a.client.CloseSession(ctx, loc)
}
