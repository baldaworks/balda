package webhook

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sort"
	"sync"

	webhookapi "github.com/baldaworks/balda/api/webhook"
	"github.com/baldaworks/balda/core/internal/apps/balda/webhookcmd"
	gateway "github.com/baldaworks/balda/gateway/webhook"
	"github.com/rs/zerolog"
)

// Ingress is the consuming port for route policy and durable admission.
type Ingress interface {
	PrepareExternal(ctx context.Context, path string, headers map[string]string) (webhookcmd.PreparedRoute, error)
	Admit(ctx context.Context, route webhookcmd.PreparedRoute, inbound webhookcmd.Inbound) (webhookapi.Result, error)
}

type DeliveryReceipts = gateway.DeliveryReceipts

// Receiver receives inbound HTTP webhook events and dispatches normalized input.
type Receiver struct {
	listenAddr string
	routes     map[string]route
	handler    gateway.Handler
	logger     zerolog.Logger

	mu       sync.Mutex
	server   *http.Server
	listener net.Listener
	started  bool
}

// SetDeliveryReceipts supplies the outbox used by ack_on_delivery routes.
func (r *Receiver) SetDeliveryReceipts(store DeliveryReceipts) {
	r.handler.Receipts = store
}

// NewReceiver creates a new inbound webhook HTTP receiver.
func NewReceiver(cfg Config, ingress Ingress, logger zerolog.Logger) (*Receiver, error) {
	normalized, err := normalizeConfig(cfg)
	if err != nil {
		return nil, err
	}

	receiver := &Receiver{
		listenAddr: normalized.ListenAddr,
		routes:     normalized.Routes,

		logger: logger.With().Str("component", "balda.channel.webhook").Logger(),
	}

	if ingress == nil {
		return nil, fmt.Errorf("webhook application ingress is required")
	}

	receiver.handler.Logger = receiver.logger
	receiver.handler.Prepare = func(ctx context.Context, path string, headers map[string]string) (gateway.Route, error) {
		rt, err := ingress.PrepareExternal(ctx, path, headers)
		if err != nil {
			return gateway.Route{}, err
		}
		return gateway.Route{
			Name: rt.Name, Path: rt.Path, AuthHeader: rt.AuthHeader, AckOnDelivery: rt.AckOnDelivery,
			Admit: func(ctx context.Context, requestID, body string) (webhookapi.Result, error) {
				return ingress.Admit(ctx, rt, webhookcmd.Inbound{RequestID: requestID, Path: path, Method: http.MethodPost, RawBody: body, Headers: headers})
			},
		}, nil
	}
	return receiver, nil
}

// Start begins accepting configured inbound webhook requests.
func (r *Receiver) Start(ctx context.Context) error {
	return r.start(ctx)
}

// Stop gracefully shuts down the inbound webhook receiver.
func (r *Receiver) Stop(ctx context.Context) error {
	return r.stop(ctx)
}

// Handler serves webhook requests through the receiver's existing checks without binding a socket.
func (r *Receiver) Handler() http.Handler {
	return &r.handler
}

func (r *Receiver) start(_ context.Context) error {
	if r == nil {
		return nil
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.started {
		return nil
	}

	listener, err := net.Listen("tcp", r.listenAddr)
	if err != nil {
		return fmt.Errorf("inbound webhook listen on %q: %w", r.listenAddr, err)
	}

	mux := http.NewServeMux()
	mux.Handle("/", r.Handler())

	server := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: ReadHeaderTimeout,
		ReadTimeout:       ReadTimeout,
		WriteTimeout:      WriteTimeout,
		IdleTimeout:       IdleTimeout,
	}

	r.listener = listener
	r.server = server
	r.started = true

	go func() {
		if serveErr := server.Serve(listener); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			r.logger.Error().Err(serveErr).Msg("inbound webhook server terminated with error")
		}
	}()

	r.logger.Info().
		Str("listen_addr", listener.Addr().String()).
		Strs("routes", r.RoutePaths()).
		Msg("inbound webhook server started")
	return nil
}

func (r *Receiver) stop(ctx context.Context) error {
	if r == nil {
		return nil
	}

	r.mu.Lock()
	if !r.started || r.server == nil {
		r.mu.Unlock()
		return nil
	}
	server := r.server
	r.started = false
	r.server = nil
	r.listener = nil
	r.mu.Unlock()

	shutdownCtx, cancel := context.WithTimeout(ctx, WriteTimeout)
	defer cancel()

	err := server.Shutdown(shutdownCtx)
	if err != nil {
		r.logger.Warn().Err(err).Msg("inbound webhook server graceful shutdown failed")
		return fmt.Errorf("inbound webhook shutdown: %w", err)
	}
	r.logger.Info().Msg("inbound webhook server stopped")
	return nil
}

// RoutePaths returns sorted registered paths for this receiver.
func (r *Receiver) RoutePaths() []string {
	if r == nil || len(r.routes) == 0 {
		return nil
	}
	paths := make([]string, 0, len(r.routes))
	for path := range r.routes {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	return paths
}
