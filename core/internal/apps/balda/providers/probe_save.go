package providers

import (
	"context"
	"slices"

	"github.com/baldaworks/runtime/v2/agentconfig"
)

// Save consumes the exact server-side selection only after a successful write.
// A retry can correct validation errors but cannot change launch parameters.
func (m *Probes) Save(ctx context.Context, owner ProbeOwner, id string, revision uint64, c Change, edit bool) error {
	p, err := m.lock(ctx, owner, id)
	if err != nil {
		return err
	}
	defer p.mu.Unlock()
	target := ProbeTarget{BinaryPath: c.BinaryPath, ProviderID: c.ID, Version: c.ExpectedVersion, Driver: c.Config.Type, ConnectionID: c.SSHConnectionID, Edit: edit}
	if c.Config.RegistryACP != nil {
		target.RegistryID = c.Config.RegistryACP.RegistryID
	}
	if target != p.target || c.Protected.Environment != nil || c.Protected.APIKey != nil {
		return ErrConflict
	}
	cfg, _, err := m.prepare(ctx, p)
	if err != nil {
		return err
	}
	if target.ConnectionID != "" && cfg.RegistryACP == nil {
		cfg = agentconfig.Config{Type: target.Driver}
	} else {
		redact(&cfg)
		clearLegacy(&cfg)
	}
	c.Config = cfg
	c.BinarySet = true
	v, err := p.view()
	if err != nil {
		return err
	}
	if revision != v.Revision || len(v.Conflicts) > 0 {
		return ErrConflict
	}
	c.Options = slices.Clone(p.selected)
	if c.Options == nil {
		c.Options = []ACPOption{}
	}
	if edit {
		_, err = m.service.Update(ctx, c)
	} else {
		_, err = m.service.Create(ctx, c)
	}
	if err == nil {
		m.release(p)
	}
	return err
}

func clearLegacy(cfg *agentconfig.Config) {
	for _, b := range []*agentconfig.ACPConfig{cfg.GenericACP, cfg.CodexACP, cfg.OpenCodeACP, cfg.CopilotACP, cfg.ClaudeCodeACP, cfg.GrokACP, cfg.RegistryACP, cfg.AgyACP} {
		if b != nil {
			b.Model = ""
			b.ModelConfigID = ""
			b.Mode = ""
			b.ReasoningEffort = ""
			b.ReasoningEffortConfigID = ""
		}
	}
}
