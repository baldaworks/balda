package catalogapp

import (
	"context"
	"slices"
	"strings"
	"time"

	baldaagent "github.com/baldaworks/balda/core/internal/apps/balda/agent"
	"github.com/baldaworks/balda/core/internal/apps/balda/hookcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/runtimecatalogcmd"
	"github.com/baldaworks/runtime/v2/agentconfig"
	"github.com/baldaworks/runtime/v2/agentfactory"
	"github.com/baldaworks/runtime/v2/mcpregistry"
)

// CheckSSHPolicy checks the live hook policy without allocating native helpers.
func (f *ProviderFactory) CheckSSHPolicy(ctx context.Context, providerID string) error {
	if f.nativeHooks == nil {
		return baldaagent.ErrSSHLocalPolicy
	}
	required, err := f.nativeHooks.Required(ctx, providerID)
	if err != nil || required {
		return baldaagent.ErrSSHLocalPolicy
	}
	return nil
}

// BuildSSHProduct builds a single pre-installed driver. It has its own empty
// registry and inherits permission review from the application factory.
func (f *ProviderFactory) BuildSSHProduct(ctx context.Context, request agentfactory.BuildRequest, driver string, remaining time.Duration) (*baldaagent.RuntimeProduct, error) {
	if request.ACPDial == nil || remaining <= 0 || len(request.MCPServerIDs) > 0 {
		return nil, baldaagent.ErrProviderUnavailable
	}
	cfg := agentconfig.Config{Type: driver}
	switch driver {
	case agentconfig.AgentTypeCodexACP:
		cfg.CodexACP = &agentconfig.ACPConfig{}
	case agentconfig.AgentTypeOpenCodeACP:
		cfg.OpenCodeACP = &agentconfig.ACPConfig{}
	default:
		return nil, baldaagent.ErrProviderUnavailable
	}
	// Policy is checked before directory discovery and again by ACPDial.
	// Do not block on the database between the budget calculation and New.
	opts := append(slices.Clone(f.options), agentfactory.WithACPInitializeTimeout(remaining))
	factory := agentfactory.New(map[string]agentconfig.Config{request.AgentID: cfg}, mcpregistry.New(nil), opts...)
	product, err := factory.BuildProduct(ctx, request)
	if err != nil {
		return nil, baldaagent.ErrProviderUnavailable
	}
	return adaptCatalogProduct(product)
}

// checkSSHCapabilities reads the exact catalog without opening MCP connections
// or granting the agent access to the local registry. Automatic capabilities
// drop out. Explicit requirements must be satisfied or stop construction.
func (b *sessionCapabilityBinder) checkSSHCapabilities(ctx context.Context, id string, snapshot runtimecatalogcmd.Snapshot) error {
	for _, name := range b.extra {
		if name = strings.TrimSpace(name); name != "" && name != "balda" {
			return baldaagent.ErrSSHLocalPolicy
		}
	}
	for _, h := range snapshot.Hooks {
		if hookcmd.EventName(h.Event).ToolEvent() && (len(h.Providers) == 0 || slices.Contains(h.Providers, id)) {
			return baldaagent.ErrSSHLocalPolicy
		}
	}
	_, selected, err := b.catalog.selectProviderMCPServerIDs(ctx, snapshot, map[string][]string{id: nil})
	if err != nil {
		return baldaagent.ErrSSHLocalPolicy
	}
	for _, descriptor := range selected {
		if descriptor.ID.Source.Kind != runtimecatalogcmd.SourceKindPlugin {
			return baldaagent.ErrSSHLocalPolicy
		}
	}
	return nil
}
