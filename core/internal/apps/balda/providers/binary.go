package providers

import (
	"os"
	"path"
	"path/filepath"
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
	case agentconfig.AgentTypeGrokACP:
		return []string{"grok", "agent", "stdio"}
	}
	return nil
}

// CustomBinaries lists the local executables explicitly trusted by the deployment.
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

func checkBinary(driver, binary string, remote bool) error {
	if driver == agentconfig.AgentTypeGenericACP && !slices.Contains(CustomBinaries(), binary) {
		return ErrInvalid
	}
	return validateBinaryPath(driver, binary, remote)
}

// Retained revisions remain readable after an executable is revoked.
func validateBinaryPath(driver, binary string, remote bool) error {
	if driver == agentconfig.AgentTypeGenericACP {
		if remote || !validCustomPath(binary) {
			return ErrInvalid
		}
		return nil
	}
	if binary == "" {
		return nil
	}
	cmd := InstalledCommand(driver)
	if len(cmd) == 0 || len(binary) > 1024 || strings.ContainsAny(binary, "\x00\r\n{}") {
		return ErrInvalid
	}
	if binary == cmd[0] {
		return nil
	}
	abs, clean, base := filepath.IsAbs, filepath.Clean, filepath.Base
	if remote {
		abs, clean, base = path.IsAbs, path.Clean, path.Base
	}
	if !abs(binary) || clean(binary) != binary {
		return ErrInvalid
	}
	name := base(binary)
	if driver == agentconfig.AgentTypeClaudeCodeACP && name == "claude-code-acp" {
		return nil
	}
	if name == cmd[0] || (driver == agentconfig.AgentTypeAgyACP && name == "agy") || (!remote && filepath.Separator == '\\' && name == cmd[0]+".exe") {
		return nil
	}
	return ErrInvalid
}

// Resolve only at the execution boundary. Stored definitions never carry argv.
func applyBinary(cfg agentconfig.Config, binary string) (agentconfig.Config, error) {
	if err := checkBinary(cfg.Type, binary, false); err != nil {
		return cfg, err
	}
	if binary == "" {
		return cfg, nil
	}
	cmd := InstalledCommand(cfg.Type)
	if cfg.Type == agentconfig.AgentTypeGenericACP {
		cmd = []string{binary}
	}
	cmd[0] = binary
	cfg = cloneConfig(cfg)
	for _, b := range []*agentconfig.ACPConfig{cfg.GenericACP, cfg.CodexACP, cfg.OpenCodeACP, cfg.CopilotACP, cfg.ClaudeCodeACP, cfg.GrokACP, cfg.AgyACP} {
		if b != nil {
			b.Cmd = cmd
			return cfg, nil
		}
	}
	return cfg, ErrInvalid
}

func (r *Revision) setBinary(binary string) {
	if binary == "" {
		return
	}
	r.Definition.BinaryPath = binary
	r.Definition.Reproducible = false
	if r.remote() {
		r.FormatVersion = StorageFormatVersionSSHBinary
	} else {
		r.FormatVersion = StorageFormatVersionBinary
	}
}
