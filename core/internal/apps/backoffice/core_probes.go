package backoffice

import (
	"context"
	"errors"
	"strconv"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"github.com/baldaworks/balda/core/internal/apps/backoffice/security"
	"github.com/baldaworks/balda/core/internal/apps/balda/providers"
	"github.com/baldaworks/balda/core/internal/apps/balda/schedulecmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
	"github.com/baldaworks/runtime/v2/agentconfig"
)

func (r *Runtime) ConfigureProviderProbes(probes *providers.Probes) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.probes = probes
}

func probeOwner(p security.Principal) providers.ProbeOwner {
	if p.ServiceAccountDigest != "" {
		return providers.ProbeOwner{Operator: "service/" + p.ServiceAccountDigest, Session: p.ServiceAccountDigest}
	}
	return providers.ProbeOwner{Operator: p.User.ID, Session: p.FamilyID}
}

func (a *coreApplication) probePrincipal(ctx context.Context) (providers.ProbeOwner, error) {
	p, err := a.providerPrincipal(ctx)
	if err != nil {
		return providers.ProbeOwner{}, err
	}
	if a.probes == nil {
		return providers.ProbeOwner{}, schedulecmd.ErrUnavailable
	}
	return probeOwner(p), nil
}

func probeError(err error) error {
	if err == nil || errors.Is(err, providers.ErrInvalid) || errors.Is(err, providers.ErrProbeExpired) || errors.Is(err, providers.ErrProbeLimit) {
		return err
	}
	return coreProviderError(err)
}

func probeResult(v providers.ProbeView, err error) (*coreapi.ProviderProbe, error) {
	if err != nil {
		return nil, probeError(err)
	}
	out := &coreapi.ProviderProbe{Handle: v.Handle, Revision: int64(v.Revision), ExpiresAt: v.ExpiresAt, LegacyMode: v.LegacyMode, Conflicts: append([]string{}, v.Conflicts...), Fields: []coreapi.ProbeField{}}
	for _, f := range v.Fields {
		field := coreapi.ProbeField{ID: f.ID, Name: f.Name, Description: f.Description, Category: f.Category, Kind: f.Kind, Explicit: f.Explicit, Choices: []coreapi.ProbeChoice{}}
		switch value := f.Current.(type) {
		case string:
			field.Selection.SetTo(value)
		case bool:
			field.Boolean.SetTo(value)
		}
		for _, c := range f.Choices {
			field.Choices = append(field.Choices, coreapi.ProbeChoice{Group: c.Group, GroupID: c.GroupID, Name: c.Name, Description: c.Description, Value: c.Value})
		}
		out.Fields = append(out.Fields, field)
	}
	return out, nil
}

func (a *coreApplication) OpenProviderProbe(ctx context.Context, req *coreapi.ProbeTarget) (coreapi.OpenProviderProbeRes, error) {
	owner, err := a.probePrincipal(ctx)
	if err != nil {
		return nil, err
	}
	v, err := strconv.ParseUint(string(req.ExpectedVersion), 10, 64)
	if err != nil {
		return nil, providers.ErrInvalid
	}
	return probeResult(a.probes.Connect(ctx, owner, providers.ProbeTarget{BinaryPath: req.BinaryPath.Or(""), ProviderID: req.ID, Driver: req.Type, RegistryID: req.RegistryID.Or(""), ConnectionID: req.SSHConnectionID.Or(""), Version: providers.StateVersion(v), Edit: req.Edit}))
}
func (a *coreApplication) ReadProviderProbe(ctx context.Context, params coreapi.ReadProviderProbeParams) (coreapi.ReadProviderProbeRes, error) {
	owner, err := a.probePrincipal(ctx)
	if err != nil {
		return nil, err
	}
	return probeResult(a.probes.Read(ctx, owner, params.Handle))
}
func (a *coreApplication) ChangeProviderProbe(ctx context.Context, req *coreapi.ProbeChange, params coreapi.ChangeProviderProbeParams) (coreapi.ChangeProviderProbeRes, error) {
	owner, err := a.probePrincipal(ctx)
	if err != nil {
		return nil, err
	}
	o := providers.ACPOption{ID: req.ID}
	reset := req.Reset.Or(false)
	switch {
	case reset && !req.Selection.Set && !req.Boolean.Set:
	case !reset && req.Selection.Set && !req.Boolean.Set:
		o.Kind, o.Value = "select", req.Selection.Value
	case !reset && !req.Selection.Set && req.Boolean.Set:
		o.Kind, o.Value = "boolean", req.Boolean.Value
	default:
		return nil, providers.ErrInvalid
	}
	return probeResult(a.probes.Change(ctx, owner, params.Handle, uint64(req.Revision), o, reset))
}
func (a *coreApplication) CloseProviderProbe(ctx context.Context, params coreapi.CloseProviderProbeParams) (coreapi.CloseProviderProbeRes, error) {
	owner, err := a.probePrincipal(ctx)
	if err != nil {
		return nil, err
	}
	if err := a.probes.Disconnect(owner, params.Handle); err != nil {
		return nil, probeError(err)
	}
	return &coreapi.CloseProviderProbeNoContent{}, nil
}

func (a *coreApplication) writeProvider(ctx context.Context, p security.Principal, req *coreapi.ProviderForm, c providers.Change, edit bool) error {
	if req.ProbeHandle.Set != req.ProbeRevision.Set {
		return usercmd.ErrInvalid
	}
	if req.ProbeHandle.Set {
		if req.ResetOptions.Or(false) {
			return usercmd.ErrInvalid
		}
		if a.probes == nil {
			return schedulecmd.ErrUnavailable
		}
		return probeError(a.probes.Save(ctx, probeOwner(p), req.ProbeHandle.Value, uint64(req.ProbeRevision.Value), c, edit))
	}
	if req.ResetOptions.Or(false) {
		if !agentconfig.IsACPType(c.Config.Type) {
			return usercmd.ErrInvalid
		}
		c.Options = []providers.ACPOption{}
		if b := providerACPBlock(c.Config); b != nil {
			b.Model = ""
			b.ModelConfigID = ""
			b.Mode = ""
			b.ReasoningEffort = ""
			b.ReasoningEffortConfigID = ""
		}
	}
	write := a.providers.Create
	if edit {
		write = a.providers.Update
	}
	if _, err := write(ctx, c); err != nil {
		return coreProviderError(err)
	}
	return nil
}
