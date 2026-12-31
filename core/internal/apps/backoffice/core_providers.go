package backoffice

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"github.com/baldaworks/balda/core/internal/apps/backoffice/internal/projection"
	"github.com/baldaworks/balda/core/internal/apps/backoffice/security"
	"github.com/baldaworks/balda/core/internal/apps/balda/acplaunch"
	"github.com/baldaworks/balda/core/internal/apps/balda/providers"
	"github.com/baldaworks/balda/core/internal/apps/balda/schedulecmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
	"github.com/baldaworks/runtime/v2/agentconfig"
)

type providerPrincipalKey struct{}

func (a *coreApplication) providerPrincipal(ctx context.Context) (security.Principal, error) {
	p, ok := ctx.Value(providerPrincipalKey{}).(security.Principal)
	if !ok {
		return security.Principal{}, security.ErrForbidden
	}
	if a.providers == nil {
		return security.Principal{}, schedulecmd.ErrUnavailable
	}
	return p, nil
}

func coreProviderError(err error) error {
	switch {
	case errors.Is(err, providers.ErrInvalid):
		return usercmd.ErrInvalid
	case errors.Is(err, providers.ErrNotFound):
		return usercmd.ErrNotFound
	case errors.Is(err, providers.ErrConflict):
		return usercmd.ErrConflict
	default:
		return schedulecmd.ErrUnavailable
	}
}

func coreProviderRow(row projection.ProviderRow) coreapi.ProviderRow {
	return coreapi.ProviderRow{
		ID: row.ID, Source: row.Source, Type: row.Type, ModelOrMode: row.ModelOrMode, Members: row.Members,
		SSHConnectionID: integrationString(row.SSHConnectionID),
		State:           row.State, Revision: row.Revision, Reproducible: row.Reproducible, ReadOnly: row.ReadOnly,
		Deleted: row.Deleted, Enabled: row.Enabled, Version: coreapi.ProviderVersion(strconv.FormatUint(row.Version, 10)),
	}
}

func coreProviderType(editor *projection.ProviderEditor) coreapi.ProviderType {
	var automatic, custom []string
	if editor.Type == agentconfig.AgentTypeGenericACP {
		custom = acplaunch.CustomBinaries()
	} else if editor.DriverClass == "acp" {
		cfg := agentconfig.Config{Type: editor.Type}
		block := &agentconfig.ACPConfig{BridgeVersion: editor.BridgeVersion}
		if editor.ShowRegistryID {
			block.RegistryID = "REGISTRY_ID"
		}
		setProviderACPBlock(&cfg, editor.Type, block)
		if resolved, err := agentconfig.NormalizeConfig(cfg, ""); err == nil {
			automatic = resolved.Command
		}
	}
	return coreapi.ProviderType{CustomBinaries: custom, AutomaticCommand: automatic, InstalledCommand: acplaunch.InstalledCommand(editor.Type),
		Type: editor.Type, DriverClass: editor.DriverClass, ShowAPIKey: editor.ShowAPIKey, RequireAPIKey: editor.RequireAPIKey,
		SupportsSSH:     providers.SupportsSSH(editor.Type),
		ShowEnvironment: editor.ShowEnvironment, ShowReasoning: editor.ShowReasoning, ShowTimeout: editor.ShowTimeout,
		ShowBridgeVersion: editor.ShowBridgeVersion, ShowRegistryID: editor.ShowRegistryID,
	}
}

func (a *coreApplication) ListProviders(ctx context.Context, params coreapi.ListProvidersParams) (coreapi.ListProvidersRes, error) {
	if _, err := a.providerPrincipal(ctx); err != nil {
		return nil, err
	}
	filter := providers.InventoryFilter(params.Lifecycle.Or(coreapi.ListProvidersLifecycleActive))
	inventory, err := a.providers.InventoryByFilter(ctx, filter)
	if err != nil {
		return nil, coreProviderError(err)
	}
	query := strings.ToLower(strings.TrimSpace(params.Q.Or("")))
	rows := make([]coreapi.ProviderRow, 0, len(inventory.Items))
	for _, item := range inventory.Items {
		row := projectProviderRow(item, inventory.Version)
		if kind, set := params.Kind.Get(); set && (kind == coreapi.ListProvidersKindPool) != (row.Type == agentconfig.AgentTypePool) {
			continue
		}
		if strings.Contains(strings.ToLower(row.ID+" "+row.Type), query) {
			rows = append(rows, coreProviderRow(row))
		}
	}
	slices.SortFunc(rows, func(first, second coreapi.ProviderRow) int { return strings.Compare(first.ID, second.ID) })
	if params.Sort.Or(coreapi.ListProvidersSortAsc) == coreapi.ListProvidersSortDesc {
		slices.Reverse(rows)
	}
	page, size := params.Page.Or(1), params.PerPage.Or(10)
	total := len(rows)
	start := total
	if page-1 <= total/size {
		start = (page - 1) * size
	}
	options := projectProviderEditorForType(providers.Item{}, inventory.Version, true, "").Types
	types := make([]coreapi.ProviderType, 0, len(options))
	for _, option := range options {
		types = append(types, coreProviderType(projectProviderEditorForType(providers.Item{}, inventory.Version, true, option.Value)))
	}
	return &coreapi.ProviderPage{DefaultProviderID: integrationString(inventory.Default.ID), DefaultUnavailable: coreapi.NewOptBool(inventory.Default.Unavailable), Items: rows[start : start+min(size, total-start)], Total: total,
		Version: coreapi.ProviderVersion(strconv.FormatUint(uint64(inventory.Version), 10)), Types: types}, nil
}

func (a *coreApplication) GetProvider(ctx context.Context, params coreapi.GetProviderParams) (coreapi.GetProviderRes, error) {
	if _, err := a.providerPrincipal(ctx); err != nil {
		return nil, err
	}
	item, version, err := a.providers.Get(ctx, params.ID)
	if err != nil {
		return nil, coreProviderError(err)
	}
	editor := projectProviderEditor(item, version, false)
	caps := providers.Capabilities{Status: "unavailable"}
	if !item.Record.Enabled || item.Record.Deleted {
		caps.Status = "inactive"
	} else if a.inspector != nil && editor.Row.SSHConnectionID == "" {
		// Inspecting a prepared remote session may open SSH and start its agent.
		caps = a.inspector.ProviderCapabilities(ctx, providers.Entry{
			ProviderID: item.Record.ID, Source: item.Source, RevisionID: item.Record.CurrentRevisionID,
		})
	}
	return &coreapi.ProviderEditor{
		DefaultProviderID: integrationString(item.Default.ID), DefaultUnavailable: coreapi.NewOptBool(item.Default.Unavailable),
		Capabilities: coreapi.ProviderCapabilities{Status: caps.Status, Models: append([]string{}, caps.Models...), FastForward: caps.FastForward},
		Row:          coreProviderRow(editor.Row), Driver: coreProviderType(editor), HasAPIKey: editor.HasAPIKey,
		EnvironmentNames: append([]string{}, editor.EnvironmentNames...),
		Settings: coreapi.ProviderSettings{BinaryPath: integrationString(item.Revision.EffectiveBinaryPath()),
			SSHConnectionID: integrationString(editor.Row.SSHConnectionID),
			Model:           editor.Model, ReasoningEffort: editor.ReasoningEffort, Mode: editor.Mode, Timeout: editor.Timeout,
			BridgeVersion: editor.BridgeVersion, RegistryID: editor.RegistryID, ModelConfigID: editor.ModelConfigID,
			ReasoningEffortConfigID: editor.ReasoningEffortConfigID, ExtraArgs: editor.ExtraArgs, InheritEnv: editor.InheritEnv,
			PoolMembers: editor.PoolMembers, McpServers: editor.MCPServers, SystemInstructions: editor.SystemInstructions,
		},
	}, nil
}

func coreProviderChange(req *coreapi.ProviderForm, current *projection.ProviderEditor, audit usercmd.AuditEvent) (providers.Change, error) {
	if !req.SSHConnectionID.IsSet() {
		if current != nil && current.Row.SSHConnectionID != "" {
			return providers.Change{}, providers.ErrInvalid
		}
		c, err := providerChange(coreProviderForm(req), current, audit)
		c.BinaryPath, c.BinarySet = req.BinaryPath.Get()
		return c, err
	}

	// Compare before applying local defaults so even explicitly empty fields are rejected.
	allowed := coreapi.ProviderForm{BinaryPath: req.BinaryPath,
		ProbeHandle: req.ProbeHandle, ProbeRevision: req.ProbeRevision, ResetOptions: req.ResetOptions,
		ID: req.ID, Type: req.Type, ExpectedVersion: req.ExpectedVersion, SSHConnectionID: req.SSHConnectionID,
	}
	cfg := agentconfig.Config{Type: req.Type}
	if req.Type == agentconfig.AgentTypeRegistryACP {
		allowed.RegistryID = req.RegistryID
		cfg.RegistryACP = &agentconfig.ACPConfig{RegistryID: req.RegistryID.Or("")}
	}
	if *req != allowed || req.SSHConnectionID.Value == "" || !providers.SupportsSSH(req.Type) {
		return providers.Change{}, providers.ErrInvalid
	}
	version, err := providerVersion(url.Values{"expected_version": {string(req.ExpectedVersion)}})
	if err != nil {
		return providers.Change{}, err
	}
	return providers.Change{
		ID: strings.TrimSpace(req.ID), ExpectedVersion: version, Audit: audit,
		BinarySet: req.BinaryPath.IsSet(), BinaryPath: req.BinaryPath.Or(""), Config: cfg, SSHConnectionID: req.SSHConnectionID.Value,
	}, nil
}

func coreProviderForm(req *coreapi.ProviderForm) url.Values {
	form := url.Values{
		"id": {req.ID}, "type": {req.Type}, "expected_version": {string(req.ExpectedVersion)},
		"model": {req.Model.Or("")}, "reasoning_effort": {req.ReasoningEffort.Or("")}, "mode": {req.Mode.Or("")},
		"timeout": {req.Timeout.Or("")}, "bridge_version": {req.BridgeVersion.Or("")}, "registry_id": {req.RegistryID.Or("")},
		"model_config_id": {req.ModelConfigID.Or("")}, "reasoning_effort_config_id": {req.ReasoningEffortConfigID.Or("")},
		"extra_args": {req.ExtraArgs.Or("")}, "inherit_env": {req.InheritEnv.Or("")}, "pool_members": {req.PoolMembers.Or("")},
		"mcp_servers": {req.McpServers.Or("")}, "system_instructions": {req.SystemInstructions.Or("")},
	}
	if value, ok := req.APIKeyAction.Get(); ok {
		form.Set("api_key_action", string(value))
	}
	if value, ok := req.APIKey.Get(); ok {
		form.Set("api_key", value)
	}
	if value, ok := req.EnvironmentAction.Get(); ok {
		form.Set("environment_action", string(value))
	}
	if value, ok := req.Environment.Get(); ok {
		form.Set("environment", value)
	}
	return form
}

func (a *coreApplication) CreateProvider(ctx context.Context, request *coreapi.ProviderForm) (coreapi.CreateProviderRes, error) {
	p, err := a.providerPrincipal(ctx)
	if err != nil {
		return nil, err
	}
	change, err := coreProviderChange(request, nil, providerAudit(p))
	if err != nil {
		return nil, coreProviderError(err)
	}
	if err := a.writeProvider(ctx, p, request, change, false); err != nil {
		return nil, err
	}
	return &coreapi.ProviderWriteResult{ID: change.ID}, nil
}

func (a *coreApplication) UpdateProvider(ctx context.Context, request *coreapi.ProviderForm, params coreapi.UpdateProviderParams) (coreapi.UpdateProviderRes, error) {
	p, err := a.providerPrincipal(ctx)
	if err != nil {
		return nil, err
	}
	item, version, err := a.providers.Get(ctx, params.ID)
	if err != nil {
		return nil, coreProviderError(err)
	}
	editor := projectProviderEditor(item, version, false)
	if editor.Row.ReadOnly || editor.Row.Deleted {
		return nil, security.ErrForbidden
	}
	if request.ID != params.ID || request.Type != editor.Type {
		return nil, usercmd.ErrInvalid
	}
	change, err := coreProviderChange(request, editor, providerAudit(p))
	if err != nil {
		return nil, coreProviderError(err)
	}
	if err := a.writeProvider(ctx, p, request, change, true); err != nil {
		return nil, err
	}
	return &coreapi.ProviderWriteResult{ID: change.ID}, nil
}

func (a *coreApplication) SetDefaultProvider(ctx context.Context, request *coreapi.SetDefaultProviderReq) (coreapi.SetDefaultProviderRes, error) {
	p, err := a.providerPrincipal(ctx)
	if err != nil {
		return nil, err
	}
	version, err := providerVersion(url.Values{"expected_version": {string(request.ExpectedVersion)}})
	if err != nil || strings.TrimSpace(request.ProviderID) == "" {
		return nil, usercmd.ErrInvalid
	}
	state, err := a.providers.SetDefault(ctx, version, request.ProviderID, providerAudit(p))
	if errors.Is(err, providers.ErrUnavailable) || errors.Is(err, providers.ErrInvalid) {
		return nil, providers.ErrInvalid
	}
	if err != nil {
		return nil, coreProviderError(err)
	}
	return &coreapi.SetDefaultProviderOK{ProviderID: state.DefaultID, Version: coreapi.ProviderVersion(strconv.FormatUint(uint64(state.Version), 10))}, nil
}

func (a *coreApplication) SelectProvider(ctx context.Context, request *coreapi.ProviderSelectRequest, params coreapi.SelectProviderParams) (coreapi.SelectProviderRes, error) {
	p, err := a.providerPrincipal(ctx)
	if err != nil {
		return nil, err
	}
	version, err := providerVersion(url.Values{"expected_version": {string(request.ExpectedVersion)}})
	if err != nil || !request.Confirm {
		return nil, usercmd.ErrInvalid
	}
	if _, err := a.providers.SetEnabled(ctx, version, params.ID, request.Enabled, providerAudit(p)); err != nil {
		return nil, coreProviderError(err)
	}
	return &coreapi.SelectProviderNoContent{}, nil
}

func (a *coreApplication) DeleteProvider(ctx context.Context, request *coreapi.ProviderDeleteRequest, params coreapi.DeleteProviderParams) (coreapi.DeleteProviderRes, error) {
	p, err := a.providerPrincipal(ctx)
	if err != nil {
		return nil, err
	}
	version, err := providerVersion(url.Values{"expected_version": {string(request.ExpectedVersion)}})
	if err != nil || !request.Confirm {
		return nil, usercmd.ErrInvalid
	}
	if _, err := a.providers.Delete(ctx, version, params.ID, providerAudit(p)); err != nil {
		return nil, coreProviderError(err)
	}
	return &coreapi.DeleteProviderNoContent{}, nil
}

func (a *coreApplication) DiscoverProviderModels(ctx context.Context, req *coreapi.DiscoverProviderModelsReq) (coreapi.DiscoverProviderModelsRes, error) {
	if _, err := a.providerPrincipal(ctx); err != nil {
		return nil, err
	}
	ids := providers.DiscoverModels(ctx, string(req.Type), req.APIKey.Or(""))
	if len(ids) == 0 {
		return &coreapi.DiscoverProviderModelsServiceUnavailable{}, nil
	}
	return &coreapi.DiscoverProviderModelsOK{Models: ids}, nil
}
