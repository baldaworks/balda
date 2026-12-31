package backoffice

import (
	"context"
	"fmt"
	"net/http"
	"sync"

	"github.com/baldaworks/balda/core/internal/apps/balda/providers"
	"github.com/baldaworks/balda/core/internal/apps/balda/state"
)

// Runtime composes Backoffice operations over the selected Balda database only.
type Runtime struct {
	integrations      IntegrationOperations
	config            ResolvedConfig
	provider          state.Provider
	state             *StateService
	bootstrap         *BootstrapService
	owned             bool
	mu                sync.Mutex
	handlerStarted    bool
	mcp               MCPOperations
	providers         ProvidersOperations
	probes            *providers.Probes
	sshConnections    SSHConnectionsOperations
	sshChecks         sshCheckLimit
	inspector         ProviderInspector
	schedules         SchedulesOperations
	webhooks          WebhooksOperations
	aliases           AliasesOperations
	factMemory        FactMemoryOperations
	chatArchive       ChatArchiveOperations
	hooks             HookOperations
	plugins           PluginsOperations
	skills            SkillsOperations
	mcpAuthorizations MCPAuthorizations
	invitations       BindingInvitations
	bindingChannels   BindingChannels

	mcpBrowserHandoffs mcpBrowserHandoffs
}

// NewRuntime constructs Backoffice over a provider owned by its host.
func NewRuntime(config ResolvedConfig, provider state.Provider) (*Runtime, error) {
	if provider == nil {
		return nil, fmt.Errorf("backoffice state provider is required")
	}
	stateService, err := NewStateService(provider.Users())
	if err != nil {
		return nil, err
	}
	bootstrap, err := NewBootstrapService(provider.Users())
	if err != nil {
		return nil, err
	}
	return &Runtime{config: config, provider: provider, state: stateService, bootstrap: bootstrap}, nil
}

// OpenRuntime opens the selected backend for standalone maintenance operations.
func OpenRuntime(ctx context.Context, config ResolvedConfig) (*Runtime, error) {
	provider, err := state.Open(ctx, config.Database)
	if err != nil {
		return nil, fmt.Errorf("open Backoffice state: %w", err)
	}
	runtime, err := NewRuntime(config, provider)
	if err != nil {
		_ = provider.Close()
		return nil, err
	}
	runtime.owned = true
	return runtime, nil
}

// Close releases a provider opened by OpenRuntime, but never a host provider.
func (r *Runtime) Close() error {
	if r == nil || !r.owned {
		return nil
	}
	return r.provider.Close()
}

// ValidateReady checks canonical administrator bootstrap state.
func (r *Runtime) ValidateReady(ctx context.Context) error {
	return r.state.ValidateReady(ctx)
}

// BootstrapAdmin establishes credentials after provider migrations have completed.
func (r *Runtime) BootstrapAdmin(ctx context.Context, input BootstrapInput) (BootstrapResult, error) {
	return r.bootstrap.Bootstrap(ctx, input)
}

// Recover2FA performs confirmed offline recovery without starting HTTP or ingress.
func (r *Runtime) Recover2FA(ctx context.Context, input RecoveryInput) (RecoveryResult, error) {
	service, err := NewRecoveryService(r.provider.Users())
	if err != nil {
		return RecoveryResult{}, err
	}
	return service.Recover(ctx, input)
}

// Handler serves Backoffice compatibility redirects and OAuth callbacks.
func (r *Runtime) Handler(ctx context.Context, browserConfig ResolvedServerConfig) (http.Handler, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.ValidateReady(ctx); err != nil {
		return nil, err
	}
	handler, err := r.handler(browserConfig)
	if err == nil {
		r.handlerStarted = true
	}
	return handler, err
}

func (r *Runtime) handler(browserConfig ResolvedServerConfig) (http.Handler, error) {
	store := r.provider.Users()
	service, err := newSecurityService(store, browserConfig)
	if err != nil {
		return nil, err
	}
	callbacks := oauthCallback{
		basePath: browserConfig.BasePath, store: store, security: service,
		authorizations: r.mcpAuthorizations, handoffs: &r.mcpBrowserHandoffs,
	}
	return callbacks.handler(), nil
}

func healthHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Cache-Control", "no-store")
		writer.Header().Set("Content-Type", "text/plain; charset=utf-8")
		writer.WriteHeader(http.StatusOK)
		_, _ = writer.Write([]byte("ok\n"))
	})
	return mux
}

// ConfigureBindingInvitations wires host-owned services before the HTTP listener starts.
func (r *Runtime) ConfigureBindingInvitations(invitations BindingInvitations, channels BindingChannels) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.handlerStarted || invitations == nil || channels == nil {
		return fmt.Errorf("binding services must be configured before Backoffice start")
	}
	r.invitations = invitations
	r.bindingChannels = channels
	return nil
}
