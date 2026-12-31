package backoffice

import (
	"net/url"
	"slices"
	"strings"

	"github.com/baldaworks/balda/core/internal/apps/backoffice/internal/projection"
	"github.com/baldaworks/balda/core/internal/apps/balda/acplaunch"
	"github.com/baldaworks/balda/core/internal/apps/balda/providers"
	"github.com/baldaworks/runtime/v2/agentconfig"
)

func projectProviderRow(item providers.Item, version providers.StateVersion) projection.ProviderRow {
	row := projection.ProviderRow{ID: item.Record.ID, Source: string(item.Source), Type: item.Revision.DriverType,
		SSHConnectionID: item.Revision.Definition.SSHConnectionID,
		Revision:        item.Revision.ID, Reproducible: item.Revision.Definition.Reproducible,
		ReadOnly: item.Source == providers.SourceConfigured, Deleted: item.Record.Deleted,
		Enabled: item.Record.Enabled, DetailPath: "/providers/" + url.PathEscape(item.Record.ID), Version: uint64(version)}
	switch {
	case row.Deleted:
		row.State = deletedLabel
	case row.Enabled:
		row.State = "Enabled"
	default:
		row.State = "Disabled"
	}
	if row.SSHConnectionID != "" {
		return row
	}
	resolved, err := agentconfig.NormalizeConfig(item.Revision.Definition.Config, "")
	if err == nil {
		row.ModelOrMode = resolved.Model
		if row.ModelOrMode == "" {
			row.ModelOrMode = resolved.Mode
		}
		row.Members = strings.Join(resolved.PoolMembers, ", ")
	}
	return row
}

func projectProviderEditor(item providers.Item, version providers.StateVersion, create bool) *projection.ProviderEditor {
	return projectProviderEditorForType(item, version, create, "")
}

func projectProviderEditorForType(item providers.Item, version providers.StateVersion, create bool, selectedType string) *projection.ProviderEditor {
	row := projectProviderRow(item, version)
	editor := &projection.ProviderEditor{Row: row, New: create, Action: row.DetailPath,
		ID:               row.ID,
		HasAPIKey:        item.Revision.Definition.HasAPIKey,
		EnvironmentNames: append([]string(nil), item.Revision.Definition.EnvironmentNames...)}
	if create {
		editor.Action = "/providers"
		editor.Row.Version = uint64(version)
	}
	cfg := item.Revision.Definition.Config
	if create {
		cfg.Type = selectedType
	}
	editor.Type = cfg.Type
	if row.SSHConnectionID != "" {
		// The installed agent owns its model and launch settings.
		if cfg.RegistryACP != nil {
			editor.RegistryID = cfg.RegistryACP.RegistryID
			editor.ShowRegistryID = true
		}
		editor.DriverClass = string(agentconfig.DriverClassACP)
		return editor
	}
	editor.SystemInstructions = cfg.SystemInstructions
	editor.MCPServers = strings.Join(cfg.MCPServers, "\n")
	if cfg.PoolConfig != nil {
		editor.PoolMembers = strings.Join(cfg.PoolConfig.Members, "\n")
	}
	if cfg.OpenAI != nil {
		editor.Model, editor.Timeout, editor.ReasoningEffort = cfg.OpenAI.Model, cfg.OpenAI.Timeout, cfg.OpenAI.ReasoningEffort
	}
	if cfg.DeepSeek != nil {
		editor.Model, editor.Timeout, editor.ReasoningEffort = cfg.DeepSeek.Model, cfg.DeepSeek.Timeout, cfg.DeepSeek.ReasoningEffort
	}
	if cfg.AIStudio != nil {
		editor.Model, editor.Timeout, editor.ReasoningEffort = cfg.AIStudio.Model, cfg.AIStudio.Timeout, cfg.AIStudio.ReasoningEffort
	}
	if block := providerACPBlock(cfg); block != nil {
		editor.Model, editor.ReasoningEffort, editor.Mode = block.Model, block.ReasoningEffort, block.Mode
		editor.BridgeVersion, editor.RegistryID = block.BridgeVersion, block.RegistryID
		editor.ModelConfigID, editor.ReasoningEffortConfigID = block.ModelConfigID, block.ReasoningEffortConfigID
		editor.ExtraArgs = strings.Join(block.ExtraArgs, "\n")
		switch {
		case block.InheritEnv == nil:
			editor.InheritEnv = "default"
		case *block.InheritEnv:
			editor.InheritEnv = "yes"
		default:
			editor.InheritEnv = "no"
		}
	}
	for _, descriptor := range agentconfig.BuiltinDriverRegistry().Descriptors() {
		if (descriptor.Type == agentconfig.AgentTypeGenericACP && len(acplaunch.CustomBinaries()) == 0) || descriptor.Deprecated {
			continue
		}
		editor.Types = append(editor.Types, projection.ProviderTypeOption{Value: descriptor.Type, Label: descriptor.Type, Selected: descriptor.Type == cfg.Type})
	}
	editor.SelectType = create && cfg.Type == ""
	if descriptor, ok := agentconfig.BuiltinDriverRegistry().Lookup(cfg.Type); ok {
		editor.DriverClass = string(descriptor.Class)
		editor.ShowAPIKey = descriptor.Class == agentconfig.DriverClassHosted
		editor.RequireAPIKey = isChatCompletionsProvider(descriptor.Type) && (create || !editor.HasAPIKey)
		editor.ShowEnvironment = descriptor.SupportsEnvironment
		editor.ShowReasoning = descriptor.Class == agentconfig.DriverClassACP || isChatCompletionsProvider(descriptor.Type)
		editor.ShowTimeout = isChatCompletionsProvider(descriptor.Type)
		editor.ShowBridgeVersion = descriptor.Type == agentconfig.AgentTypeCodexACP || descriptor.Type == agentconfig.AgentTypeRegistryACP || descriptor.Type == agentconfig.AgentTypeAgyACP
		editor.ShowRegistryID = descriptor.Type == agentconfig.AgentTypeRegistryACP
	}
	slices.Sort(editor.EnvironmentNames)
	return editor
}

func providerACPBlock(cfg agentconfig.Config) *agentconfig.ACPConfig {
	switch cfg.Type {
	case agentconfig.AgentTypeGeminiACP:
		return cfg.GeminiACP
	case agentconfig.AgentTypeGenericACP:
		return cfg.GenericACP
	case agentconfig.AgentTypeCodexACP:
		return cfg.CodexACP
	case agentconfig.AgentTypeOpenCodeACP:
		return cfg.OpenCodeACP
	case agentconfig.AgentTypeCopilotACP:
		return cfg.CopilotACP
	case agentconfig.AgentTypeClaudeCodeACP, agentconfig.AgentTypeClaudeACP:
		return cfg.ClaudeCodeACP
	case agentconfig.AgentTypeGrokACP:
		return cfg.GrokACP
	case agentconfig.AgentTypeRegistryACP:
		return cfg.RegistryACP
	case agentconfig.AgentTypeAgyACP:
		return cfg.AgyACP
	case agentconfig.AgentTypeAntigravityACP:
		return cfg.AntigravityACP
	default:
		return nil
	}
}
