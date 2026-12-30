package providers

import (
	"context"
	"io"
	"strings"

	"github.com/baldaworks/runtime/v2/agentconfig"
	"github.com/baldaworks/runtime/v2/agentfactory"
	acpagent "github.com/metalagman/go-adk-acpagent/v3"
)

type ProbeSSH interface {
	ProbeVersion(ctx context.Context, id string) (int64, error)
	ProbeDirectory(ctx context.Context, id string, version int64) (string, error)
	ProbeDial(ctx context.Context, id, driver, cwd, binary string, version int64) (io.ReadWriteCloser, error)
}

type ProbeTarget struct {
	BinaryPath, ProviderID, Driver, RegistryID, ConnectionID string
	Version                                                  StateVersion
	Edit                                                     bool
}

func (m *Probes) prepare(ctx context.Context, p *probe) (agentconfig.Config, []ACPOption, error) {
	t := p.target
	d, ok := m.service.registry.Lookup(t.Driver)
	if !ok || d.Deprecated || d.Type != t.Driver || d.Class != agentconfig.DriverClassACP || checkBinary(t.Driver, t.BinaryPath, t.ConnectionID != "") != nil || validateID(t.ProviderID) != nil {
		return agentconfig.Config{}, nil, ErrInvalid
	}
	if (t.Driver == agentconfig.AgentTypeRegistryACP) != (t.RegistryID != "") || strings.TrimSpace(t.RegistryID) != t.RegistryID || strings.HasPrefix(t.RegistryID, "-") || len(t.RegistryID) > 256 || strings.ContainsAny(t.RegistryID, " \n\r\t\x00") {
		return agentconfig.Config{}, nil, ErrInvalid
	}
	cfg := agentconfig.Config{Type: t.Driver}
	b := &agentconfig.ACPConfig{RegistryID: t.RegistryID}
	switch t.Driver {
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
		return cfg, nil, ErrInvalid
	}
	state, err := m.service.store.Read(ctx)
	if err != nil {
		return cfg, nil, ErrUnavailable
	}
	r := findRecord(state.Records, t.ProviderID)
	if _, configured := m.service.configured[t.ProviderID]; configured || state.Version != t.Version || t.Edit != (r != nil && !r.Deleted) {
		return cfg, nil, ErrConflict
	}
	if t.ConnectionID != "" {
		if !SupportsSSH(t.Driver) || m.ssh == nil {
			return cfg, nil, ErrInvalid
		}
		version, err := m.ssh.ProbeVersion(ctx, t.ConnectionID)
		if err != nil || version < 1 {
			return cfg, nil, ErrUnavailable
		}
		if p.sshVersion != 0 && p.sshVersion != version {
			return cfg, nil, ErrConflict
		}
		p.sshVersion = version
	}
	if !t.Edit {
		return cfg, nil, nil
	}
	rev := findRevision(state.Revisions, t.ProviderID, r.CurrentRevisionID)
	if rev == nil || ValidateRevisionTransport(*rev) != nil || immutableIdentity(*rev) != t.Driver+"\x00"+t.RegistryID {
		return cfg, nil, ErrConflict
	}
	if rev.Definition.SSHConnectionID != t.ConnectionID {
		if t.ConnectionID == "" {
			return cfg, nil, ErrInvalid
		}
		return cfg, nil, nil
	}
	if !rev.remote() {
		secrets, err := m.service.open(*rev)
		if err != nil {
			return cfg, nil, ErrUnavailable
		}
		cfg = reconstruct(rev.Definition.Config, secrets)
		if rejectExplicitCommand(cfg) != nil {
			return cfg, nil, ErrInvalid
		}
	}
	if rev.Definition.BinaryPath != t.BinaryPath {
		return cfg, nil, nil
	}
	options := rev.Definition.Options
	if len(options) == 0 && !rev.remote() {
		launch, err := applyBinary(cfg, t.BinaryPath)
		if err != nil {
			return cfg, nil, err
		}
		resolved, err := agentconfig.NormalizeConfig(launch, "")
		if err != nil {
			return cfg, nil, ErrInvalid
		}
		for _, v := range []struct{ id, fallback, value string }{{resolved.ModelConfigID, "model", resolved.Model}, {resolved.ReasoningEffortConfigID, "reasoning_effort", resolved.ReasoningEffort}, {"mode", "mode", resolved.Mode}} {
			if v.value != "" {
				if v.id == "" {
					v.id = v.fallback
				}
				options = append(options, ACPOption{ID: v.id, Kind: "select", Value: v.value})
			}
		}
	}
	return cfg, options, nil
}

func (m *Probes) launch(ctx context.Context, p *probe, cfg agentconfig.Config) (*acpagent.ConfigProbe, error) {
	t := p.target
	req := agentfactory.BuildRequest{AgentID: t.ProviderID, WorkingDirectory: m.cwd}
	if t.ConnectionID != "" {
		cwd, err := m.ssh.ProbeDirectory(ctx, t.ConnectionID, p.sshVersion)
		if err != nil {
			return nil, ErrUnavailable
		}
		req.WorkingDirectory = cwd
		req.ACPDial = func(ctx context.Context) (io.ReadWriteCloser, error) {
			return m.ssh.ProbeDial(ctx, t.ConnectionID, t.Driver, cwd, t.BinaryPath, p.sshVersion)
		}
	} else {
		var err error
		cfg, err = applyBinary(cfg, t.BinaryPath)
		if err != nil {
			return nil, err
		}
	}
	f := agentfactory.New(map[string]agentconfig.Config{t.ProviderID: cfg}, nil, agentfactory.WithStderrWriter(io.Discard))
	return f.OpenACPProbe(ctx, req)
}

func (m *Probes) restart(ctx context.Context, p *probe, initial bool) error {
	cfg, previous, err := m.prepare(ctx, p)
	if err != nil {
		return err
	}
	if initial {
		p.selected = previous
	}
	if p.session != nil {
		p.offset += p.session.Snapshot().Revision
		_ = p.session.Close()
		p.session = nil
	}
	session, err := m.launch(ctx, p, cfg)
	if err != nil {
		return ErrUnavailable
	}
	p.session = session
	for _, o := range p.selected {
		v, err := p.view()
		if err != nil {
			return err
		}
		if available(v.Fields, o, false) && !available(v.Fields, o, true) {
			if _, err := session.Set(ctx, v.Revision-p.offset, optionValue(o)); err != nil {
				return ErrUnavailable
			}
		}
	}
	return nil
}
