// Package acplaunch defines ACP presets shared by discovery and session startup.
package acplaunch

import (
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/baldaworks/runtime/v2/agentconfig"
)

// InstalledCommand supplies the fixed ACP arguments for a preinstalled agent.
func InstalledCommand(driver string) []string {
	switch driver {
	case agentconfig.AgentTypeOpenCodeACP:
		return []string{"opencode", "acp"}
	case agentconfig.AgentTypeCodexACP:
		return []string{"codex-acp"}
	case agentconfig.AgentTypeClaudeCodeACP:
		return []string{"claude-agent-acp"}
	case agentconfig.AgentTypeCopilotACP:
		return []string{"copilot", "--acp", "--stdio"}
	case agentconfig.AgentTypeAgyACP:
		return []string{"antigravity", "acp", "--process-per-session"}
	case agentconfig.AgentTypeRegistryACP:
		return []string{"acprun", "run", "REGISTRY_ID"}
	case agentconfig.AgentTypeGrokACP:
		return []string{"grok", "agent", "stdio"}
	}
	return nil
}

// CustomBinaries lists the executables explicitly trusted by the deployment.
func CustomBinaries() []string {
	var out []string
	for _, name := range filepath.SplitList(os.Getenv("BALDA_ACP_CUSTOM_BINARIES")) {
		if validCustomPath(name) {
			out = append(out, name)
		}
	}
	return out
}

func validCustomPath(name string) bool {
	return filepath.IsAbs(name) && filepath.Clean(name) == name && len(name) <= 1024 && !strings.ContainsAny(name, "\x00\r\n{}")
}

func ValidPath(driver, binary string, remote bool) bool {
	if driver == agentconfig.AgentTypeGenericACP {
		return validCustomPath(binary) && (!remote || (path.IsAbs(binary) && path.Clean(binary) == binary))
	}
	if binary == "" {
		return true
	}
	cmd := InstalledCommand(driver)
	if len(cmd) == 0 || len(binary) > 1024 || strings.ContainsAny(binary, "\x00\r\n{}") {
		return false
	}
	if binary == cmd[0] {
		return true
	}
	abs, clean, base := filepath.IsAbs, filepath.Clean, filepath.Base
	if remote {
		abs, clean, base = path.IsAbs, path.Clean, path.Base
	}
	if !abs(binary) || clean(binary) != binary {
		return false
	}
	name := base(binary)
	if driver == agentconfig.AgentTypeClaudeCodeACP && name == "claude-code-acp" {
		return true
	}
	return name == cmd[0] || (driver == agentconfig.AgentTypeAgyACP && name == "agy") || (!remote && filepath.Separator == '\\' && name == cmd[0]+".exe")
}

func Config(driver, registryID string) (agentconfig.Config, bool) {
	cfg := agentconfig.Config{Type: driver}
	b := &agentconfig.ACPConfig{RegistryID: registryID}
	switch driver {
	case agentconfig.AgentTypeGenericACP:
		cfg.GenericACP = b
	case agentconfig.AgentTypeCodexACP:
		cfg.CodexACP = b
	case agentconfig.AgentTypeOpenCodeACP:
		cfg.OpenCodeACP = b
	case agentconfig.AgentTypeCopilotACP:
		cfg.CopilotACP = b
	case agentconfig.AgentTypeClaudeCodeACP:
		cfg.ClaudeCodeACP = b
	case agentconfig.AgentTypeGrokACP:
		cfg.GrokACP = b
	case agentconfig.AgentTypeRegistryACP:
		cfg.RegistryACP = b
	case agentconfig.AgentTypeAgyACP:
		cfg.AgyACP = b
	default:
		return cfg, false
	}

	return cfg, true
}

type Target struct {
	Driver     string
	BinaryPath string
	RegistryID string
}

var registryName = regexp.MustCompile(`^([a-z][a-z0-9-]*/)?[a-zA-Z0-9_][a-zA-Z0-9_.-]*$`)

func (t Target) ValidRegistry() bool {
	if t.Driver == agentconfig.AgentTypeRegistryACP {
		return len(t.RegistryID) <= 256 && registryName.MatchString(t.RegistryID)
	}
	return t.RegistryID == ""
}

// Automatic uses the runtime's preset without inheriting local bridge overrides.
func (t Target) Automatic() []string {
	cfg, ok := Config(t.Driver, t.RegistryID)
	if !ok || !t.ValidRegistry() {
		return nil
	}
	resolved, err := agentconfig.NormalizeConfig(cfg, "")
	if err != nil {
		return nil
	}
	return resolved.Command
}

func UsesNPX(driver string) bool {
	target := Target{Driver: driver}
	if driver == agentconfig.AgentTypeRegistryACP {
		target.RegistryID = "REGISTRY_ID"
	}
	args := target.Automatic()
	return len(args) > 0 && args[0] == "npx"
}

// RemoteArgs builds argv from a preset, never from a user-supplied shell command.
func (t Target) RemoteArgs() []string {
	if !t.ValidRegistry() || !ValidPath(t.Driver, t.BinaryPath, true) {
		return nil
	}
	if t.Driver == agentconfig.AgentTypeGenericACP {
		if !slices.Contains(CustomBinaries(), t.BinaryPath) {
			return nil
		}
		return []string{t.BinaryPath}
	}
	if t.BinaryPath == "" {
		return t.Automatic()
	}
	args := InstalledCommand(t.Driver)
	if len(args) == 0 {
		return nil
	}
	args[0] = t.BinaryPath
	if t.Driver == agentconfig.AgentTypeRegistryACP {
		args[len(args)-1] = t.RegistryID
	}
	return args
}
