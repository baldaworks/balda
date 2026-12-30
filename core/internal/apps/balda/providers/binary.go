package providers

import (
	"slices"

	"github.com/baldaworks/balda/core/internal/apps/balda/acplaunch"
	"github.com/baldaworks/runtime/v2/agentconfig"
)

func checkBinary(driver, binary string, remote bool) error {
	if driver == agentconfig.AgentTypeGenericACP && !slices.Contains(acplaunch.CustomBinaries(), binary) {
		return ErrInvalid
	}
	if !acplaunch.ValidPath(driver, binary, remote) {
		return ErrInvalid
	}
	return nil
}

// Resolve only at the execution boundary. Stored definitions never carry argv.
func applyBinary(cfg agentconfig.Config, binary string) (agentconfig.Config, error) {
	if err := checkBinary(cfg.Type, binary, false); err != nil {
		return cfg, err
	}
	if binary == "" {
		return cfg, nil
	}
	cmd := acplaunch.InstalledCommand(cfg.Type)
	if cfg.Type == agentconfig.AgentTypeRegistryACP && cfg.RegistryACP != nil {
		cmd[2] = cfg.RegistryACP.RegistryID
	}
	if cfg.Type == agentconfig.AgentTypeGenericACP {
		cmd = []string{binary}
	}
	cmd[0] = binary
	cfg = cloneConfig(cfg)
	for _, b := range []*agentconfig.ACPConfig{cfg.GenericACP, cfg.CodexACP, cfg.OpenCodeACP, cfg.CopilotACP, cfg.ClaudeCodeACP, cfg.GrokACP, cfg.RegistryACP, cfg.AgyACP} {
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
