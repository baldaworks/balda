// Package hooknativeapp composes native policy, bindings, and registered adapters.
package hooknativeapp

import (
	"context"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"

	"github.com/baldaworks/balda/core/internal/apps/balda/hookcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/hooknative"
	"github.com/baldaworks/balda/core/internal/apps/balda/hooknativehost"
	"github.com/baldaworks/balda/core/internal/apps/balda/hookprovider"
	"github.com/baldaworks/runtime/v2/agentconfig"
)

type Configuration interface {
	LoadExecutionSnapshot(ctx context.Context) (hookcmd.ExecutionSnapshot, error)
}
type AdapterFactory func(hooknativehost.Host) hooknative.Adapter

type sessionKey struct{ session, provider string }

type Service struct {
	bindings   *hookprovider.Service
	records    Configuration
	resolve    func(context.Context) (string, agentconfig.Config, error)
	root       string
	providers  map[string]agentconfig.Config
	executable string
	registry   *hooknative.Registry
	mu         sync.Mutex
	sessions   map[sessionKey]int
}

func New(runner hookprovider.Runner, records Configuration, root string, providers map[string]agentconfig.Config, factories ...AdapterFactory) (*Service, error) {
	if records == nil {
		return nil, hookcmd.ErrUnavailable
	}
	bindings, err := hookprovider.New(runner)
	if err != nil {
		return nil, err
	}
	executable, err := os.Executable()
	if err != nil {
		_ = bindings.Close()
		return nil, err
	}
	s := &Service{bindings: bindings, records: records, root: root, providers: maps.Clone(providers), executable: executable, sessions: make(map[sessionKey]int)}
	adapters := make([]hooknative.Adapter, 0, len(factories))
	for _, factory := range factories {
		adapters = append(adapters, factory(s))
	}
	s.registry, err = hooknative.NewRegistry(adapters...)
	if err != nil {
		_ = bindings.Close()
		return nil, err
	}
	return s, nil
}

func (s *Service) Bind(ctx context.Context, scope hookprovider.BindingScope) (*hookprovider.Binding, error) {
	return s.bindings.Bind(ctx, scope)
}
func (s *Service) Executable() string { return s.executable }

// ConfigureDefault installs the lazy selection reader before the service starts.
func (s *Service) ConfigureDefault(resolve func(context.Context) (string, agentconfig.Config, error)) {
	s.resolve = resolve
}

func (s *Service) DefaultProvider(ctx context.Context) (string, agentconfig.Config, error) {
	if s.resolve != nil {
		return s.resolve(ctx)
	}
	return s.root, s.providers[s.root], nil
}

func (s *Service) ValidateDefinition(ctx context.Context, definition hookcmd.Definition) error {
	if !definition.Event.ToolEvent() || !definition.Enabled {
		return nil
	}
	id, config, err := s.DefaultProvider(ctx)
	if err != nil || definition.Provider != "" && definition.Provider != id {
		return hookcmd.ErrUnsupported
	}
	return s.validateConfig(config)
}

func (s *Service) validateConfig(config agentconfig.Config) error {
	if !hookprovider.NativePlatformSupported() {
		return hookcmd.ErrUnsupported
	}
	if !agentconfig.IsPoolType(config.Type) && !agentconfig.IsACPType(config.Type) {
		return hookcmd.ErrUnsupported
	}
	if !agentconfig.IsPoolType(config.Type) && s.registry.Validate(config) != nil {
		return hookcmd.ErrUnsupported
	}
	return nil
}

func (s *Service) Required(ctx context.Context, providerID string) (bool, error) {
	snapshot, err := s.records.LoadExecutionSnapshot(ctx)
	if err != nil {
		return false, hookcmd.ErrUnavailable
	}
	for _, item := range snapshot.Definitions {
		d := item.Definition
		if d.Enabled && d.Event.ToolEvent() && (d.Provider == "" || d.Provider == providerID) &&
			(len(item.Providers) == 0 || slices.Contains(item.Providers, providerID)) {
			return true, nil
		}
	}
	return false, nil
}

func (s *Service) Prepare(ctx context.Context, request hooknative.LeafRequest) (hooknative.PreparedLeaf, error) {
	prepared, err := s.registry.Prepare(ctx, request)
	if err != nil {
		return prepared, err
	}
	prepared.Release = s.track(sessionKey{request.SessionID, request.ProviderID}, prepared.Release)
	return prepared, nil
}

// TrackHosted records a runtime whose entire selected tree executes via ADK.
func (s *Service) TrackHosted(sessionID, providerID string) func() error {
	return s.track(sessionKey{sessionID, providerID}, nil)
}

func (s *Service) track(key sessionKey, underlying func() error) func() error {
	s.mu.Lock()
	s.sessions[key]++
	s.mu.Unlock()
	var once sync.Once
	var releaseErr error
	return func() error {
		once.Do(func() {
			if underlying != nil {
				releaseErr = underlying()
			}
			s.mu.Lock()
			s.sessions[key]--
			if s.sessions[key] <= 0 {
				delete(s.sessions, key)
			}
			s.mu.Unlock()
		})
		return releaseErr
	}
}

func (s *Service) CapabilityDescription() string {
	id, config, err := s.DefaultProvider(context.Background())
	if err != nil || s.validateConfig(config) != nil {
		return "Native tool hooks are unavailable for the configured provider. Lifecycle hooks remain available."
	}
	return fmt.Sprintf("Native PreToolUse and PostToolUse adapters are configured for provider %s. Activation requires a new session: use /reset for an existing session. In-flight tool calls are unaffected. Native engine deadlines still apply; Claude's outer timer is about 24.8 days. Unsupported native versions fail explicitly.", id)
}

func (s *Service) VerifySession(ctx context.Context, sessionID, providerID string) error {
	required, err := s.Required(ctx, providerID)
	if err != nil {
		return err
	}
	if !required {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sessions[sessionKey{sessionID, providerID}] > 0 {
		return nil
	}
	return hookcmd.ErrSessionReset
}

func (s *Service) Close() error { return s.bindings.Close() }

func ValidateRequest(request hooknative.LeafRequest) error {
	if request.SessionID == "" || strings.TrimSpace(request.CWD) == "" || request.LeafID == "" {
		return hookcmd.ErrInvalid
	}
	if !hookprovider.NativePlatformSupported() {
		return hookcmd.ErrUnsupported
	}
	return nil
}
