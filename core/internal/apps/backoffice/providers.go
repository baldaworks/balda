package backoffice

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/backoffice/internal/projection"
	"github.com/baldaworks/balda/core/internal/apps/backoffice/security"
	"github.com/baldaworks/balda/core/internal/apps/balda/providers"
	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
	"github.com/baldaworks/runtime/v2/agentconfig"
	"github.com/google/uuid"
)

// ProvidersOperations is Backoffice's consuming port for provider management.
type ProvidersOperations interface {
	InventoryByFilter(ctx context.Context, filter providers.InventoryFilter) (providers.Inventory, error)
	Get(ctx context.Context, id string) (providers.Item, providers.StateVersion, error)
	Create(ctx context.Context, change providers.Change) (providers.State, error)
	Update(ctx context.Context, change providers.Change) (providers.State, error)
	SetDefault(ctx context.Context, expected providers.StateVersion, id string, audit usercmd.AuditEvent) (providers.State, error)
	SetEnabled(ctx context.Context, expected providers.StateVersion, id string, enabled bool, audit usercmd.AuditEvent) (providers.State, error)
	Delete(ctx context.Context, expected providers.StateVersion, id string, audit usercmd.AuditEvent) (providers.State, error)
}

// ProviderInspector only reads active runtimes for the current provider revision.
type ProviderInspector interface {
	ProviderCapabilities(ctx context.Context, entry providers.Entry) providers.Capabilities
}

func (r *Runtime) ConfigureProviderInspector(inspector ProviderInspector) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.handlerStarted || inspector == nil {
		return fmt.Errorf("provider inspection must be configured before Backoffice start")
	}
	r.inspector = inspector
	return nil
}

const protectedActionReplace = "replace"
const protectedActionClear = "clear"

func (r *Runtime) ConfigureProvidersOperations(operations ProvidersOperations) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.handlerStarted || operations == nil {
		return fmt.Errorf("provider operations must be configured before Backoffice start")
	}
	r.providers = operations
	return nil
}

func providerVersion(form url.Values) (providers.StateVersion, error) {
	value, err := strconv.ParseUint(strings.TrimSpace(form.Get("expected_version")), 10, 64)
	if err != nil {
		return 0, providers.ErrInvalid
	}
	return providers.StateVersion(value), nil
}

func providerChange(form url.Values, current *projection.ProviderEditor, audit usercmd.AuditEvent) (providers.Change, error) {
	version, err := providerVersion(form)
	if err != nil {
		return providers.Change{}, err
	}
	id := strings.TrimSpace(form.Get("id"))
	if current != nil {
		id = current.Row.ID
	}
	cfg, err := providerConfig(form)
	if err != nil {
		return providers.Change{ExpectedVersion: version, ID: id, Audit: audit}, err
	}
	protected, err := providerProtectedEdit(form, current, cfg.Type)
	if err != nil {
		return providers.Change{ExpectedVersion: version, ID: id, Config: cfg, Audit: audit}, err
	}
	if isChatCompletionsProvider(cfg.Type) {
		hasAPIKey := current != nil && current.HasAPIKey
		if protected.APIKey != nil {
			hasAPIKey = *protected.APIKey != ""
		}
		if !hasAPIKey {
			return providers.Change{ExpectedVersion: version, ID: id, Config: cfg, Audit: audit}, providers.ErrInvalid
		}
	}
	return providers.Change{ExpectedVersion: version, ID: id, Config: cfg, Protected: protected, Audit: audit}, nil
}

func isChatCompletionsProvider(name string) bool {
	return name == agentconfig.AgentTypeOpenAI || name == agentconfig.AgentTypeDeepSeek
}

func providerConfig(form url.Values) (agentconfig.Config, error) {
	typeName := strings.TrimSpace(form.Get("type"))
	descriptor, ok := agentconfig.BuiltinDriverRegistry().Lookup(typeName)
	if !ok || descriptor.Type != typeName || descriptor.Deprecated {
		return agentconfig.Config{}, providers.ErrInvalid
	}
	if err := rejectInapplicableProviderFields(form, descriptor); err != nil {
		return agentconfig.Config{}, err
	}
	cfg := agentconfig.Config{Type: typeName, MCPServers: providerList(form.Get("mcp_servers")), SystemInstructions: strings.TrimSpace(form.Get("system_instructions"))}
	switch typeName {
	case agentconfig.AgentTypeOpenAI, agentconfig.AgentTypeDeepSeek, agentconfig.AgentTypeAIStudio:
		block := &agentconfig.LocalAPIConfig{Model: strings.TrimSpace(form.Get("model")), Timeout: strings.TrimSpace(form.Get("timeout")), ReasoningEffort: strings.TrimSpace(form.Get("reasoning_effort"))}
		if block.Model == "" {
			return agentconfig.Config{}, providers.ErrInvalid
		}
		switch typeName {
		case agentconfig.AgentTypeOpenAI:
			cfg.OpenAI = block
		case agentconfig.AgentTypeDeepSeek:
			cfg.DeepSeek = &agentconfig.DeepSeekConfig{LocalAPIConfig: *block}
		case agentconfig.AgentTypeAIStudio:
			cfg.AIStudio = block
		}
	case agentconfig.AgentTypePool:
		cfg.PoolConfig = &agentconfig.PoolConfig{Members: providerList(form.Get("pool_members"))}
	default:
		if descriptor.Class != agentconfig.DriverClassACP {
			return agentconfig.Config{}, providers.ErrInvalid
		}
		block := &agentconfig.ACPConfig{ExtraArgs: providerList(form.Get("extra_args")), Model: strings.TrimSpace(form.Get("model")),
			ModelConfigID: strings.TrimSpace(form.Get("model_config_id")), ReasoningEffort: strings.TrimSpace(form.Get("reasoning_effort")),
			ReasoningEffortConfigID: strings.TrimSpace(form.Get("reasoning_effort_config_id")), Mode: strings.TrimSpace(form.Get("mode")),
			BridgeVersion: strings.TrimSpace(form.Get("bridge_version")), RegistryID: strings.TrimSpace(form.Get("registry_id"))}
		switch form.Get("inherit_env") {
		case "yes":
			value := true
			block.InheritEnv = &value
		case "no":
			value := false
			block.InheritEnv = &value
		case "default", "":
		default:
			return agentconfig.Config{}, providers.ErrInvalid
		}
		setProviderACPBlock(&cfg, descriptor.Type, block)
	}
	return cfg, nil
}

func rejectInapplicableProviderFields(form url.Values, descriptor agentconfig.DriverDescriptor) error {
	allowed := map[string]bool{"mcp_servers": true, "system_instructions": true}
	switch descriptor.Class {
	case agentconfig.DriverClassHosted:
		allowed["model"] = true
		if isChatCompletionsProvider(descriptor.Type) {
			allowed["timeout"] = true
			allowed["reasoning_effort"] = true
		}
	case agentconfig.DriverClassPool:
		allowed["pool_members"] = true
	case agentconfig.DriverClassACP:
		for _, field := range []string{"model", "reasoning_effort", "mode", "model_config_id", "reasoning_effort_config_id", "extra_args", "inherit_env"} {
			allowed[field] = true
		}
		if descriptor.Type == agentconfig.AgentTypeCodexACP || descriptor.Type == agentconfig.AgentTypeRegistryACP || descriptor.Type == agentconfig.AgentTypeAgyACP {
			allowed["bridge_version"] = true
		}
		if descriptor.Type == agentconfig.AgentTypeRegistryACP {
			allowed["registry_id"] = true
		}
	default:
		return providers.ErrInvalid
	}
	for _, field := range []string{"model", "reasoning_effort", "mode", "timeout", "bridge_version", "registry_id", "model_config_id", "reasoning_effort_config_id", "extra_args", "inherit_env", "pool_members"} {
		if !allowed[field] && strings.TrimSpace(form.Get(field)) != "" {
			return providers.ErrInvalid
		}
	}
	return nil
}

func setProviderACPBlock(cfg *agentconfig.Config, typeName string, block *agentconfig.ACPConfig) {
	switch typeName {
	case agentconfig.AgentTypeGeminiACP:
		cfg.GeminiACP = block
	case agentconfig.AgentTypeGenericACP:
		cfg.GenericACP = block
	case agentconfig.AgentTypeCodexACP:
		cfg.CodexACP = block
	case agentconfig.AgentTypeOpenCodeACP:
		cfg.OpenCodeACP = block
	case agentconfig.AgentTypeCopilotACP:
		cfg.CopilotACP = block
	case agentconfig.AgentTypeClaudeCodeACP:
		cfg.ClaudeCodeACP = block
	case agentconfig.AgentTypeGrokACP:
		cfg.GrokACP = block
	case agentconfig.AgentTypeRegistryACP:
		cfg.RegistryACP = block
	case agentconfig.AgentTypeAgyACP:
		cfg.AgyACP = block
	}
}

func providerProtectedEdit(form url.Values, current *projection.ProviderEditor, typeName string) (providers.ProtectedEdit, error) {
	descriptor, ok := agentconfig.BuiltinDriverRegistry().Lookup(typeName)
	if !ok || descriptor.Deprecated {
		return providers.ProtectedEdit{}, providers.ErrInvalid
	}
	edit := providers.ProtectedEdit{}
	_, hasAPIKeyAction := form["api_key_action"]
	_, hasAPIKey := form["api_key"]
	if descriptor.Class != agentconfig.DriverClassHosted && (hasAPIKeyAction || hasAPIKey) {
		return providers.ProtectedEdit{}, providers.ErrInvalid
	}
	switch form.Get("api_key_action") {
	case "", "keep":
		if form.Get("api_key") != "" {
			return providers.ProtectedEdit{}, providers.ErrInvalid
		}
	case protectedActionReplace:
		value := form.Get("api_key")
		edit.APIKey = &value
	case protectedActionClear:
		if form.Get("api_key") != "" {
			return providers.ProtectedEdit{}, providers.ErrInvalid
		}
		value := ""
		edit.APIKey = &value
	default:
		return providers.ProtectedEdit{}, providers.ErrInvalid
	}
	_, hasEnvironmentAction := form["environment_action"]
	_, hasEnvironment := form["environment"]
	if descriptor.Class != agentconfig.DriverClassACP && (hasEnvironmentAction || hasEnvironment) {
		return providers.ProtectedEdit{}, providers.ErrInvalid
	}
	switch form.Get("environment_action") {
	case "", "keep":
		if form.Get("environment") != "" {
			return providers.ProtectedEdit{}, providers.ErrInvalid
		}
	case protectedActionClear, protectedActionReplace:
		if form.Get("environment_action") == protectedActionClear && form.Get("environment") != "" {
			return providers.ProtectedEdit{}, providers.ErrInvalid
		}
		edit.Environment = make(map[string]*string)
		if current != nil {
			for _, name := range current.EnvironmentNames {
				edit.Environment[name] = nil
			}
		}
		if form.Get("environment_action") == protectedActionReplace {
			for _, line := range strings.Split(strings.ReplaceAll(form.Get("environment"), "\r\n", "\n"), "\n") {
				line = strings.TrimSpace(line)
				if line == "" {
					continue
				}
				name, value, ok := strings.Cut(line, "=")
				name = strings.TrimSpace(name)
				if !ok || name == "" {
					return providers.ProtectedEdit{}, providers.ErrInvalid
				}
				copyValue := value
				edit.Environment[name] = &copyValue
			}
		}
	default:
		return providers.ProtectedEdit{}, providers.ErrInvalid
	}
	return edit, nil
}

func providerList(raw string) []string {
	return strings.FieldsFunc(raw, func(r rune) bool { return r == '\n' || r == '\r' || r == ',' })
}

func providerAudit(p security.Principal) usercmd.AuditEvent {
	return usercmd.AuditEvent{ID: uuid.NewString(), ActorUserID: p.User.ID, ActorSessionID: p.FamilyID,
		Source: "backoffice", OccurredAt: time.Now().UTC()}
}
