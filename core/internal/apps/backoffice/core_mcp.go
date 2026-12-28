package backoffice

import (
	"context"
	"net/url"
	"slices"
	"strconv"
	"strings"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"github.com/baldaworks/balda/core/internal/apps/backoffice/internal/projection"
	"github.com/baldaworks/balda/core/internal/apps/backoffice/security"
	"github.com/baldaworks/balda/core/internal/apps/balda/mcpcmd"
)

type mcpPrincipalKey struct{}

type mcpPrincipal struct {
	Principal   security.Principal
	AccessToken string
}

func (a *coreApplication) mcpActor(ctx context.Context) (mcpcmd.Authority, error) {
	p, ok := ctx.Value(mcpPrincipalKey{}).(mcpPrincipal)
	if !ok {
		return mcpcmd.Authority{}, security.ErrForbidden
	}
	if a.mcp == nil {
		return mcpcmd.Authority{}, mcpcmd.ErrUnavailable
	}
	return mcpAuthority(p.Principal), nil
}

func coreMCPDiagnostic(r mcpcmd.DiagnosticResult) coreapi.MCPDiagnostic {
	succeeded := r.Outcome == mcpcmd.DiagnosticSucceeded && r.ToolCount >= 0
	result := coreapi.MCPDiagnostic{Succeeded: succeeded, CheckedAt: r.CheckedAt}
	if succeeded {
		result.ToolCount = r.ToolCount
	}
	return result
}

func coreMCPRow(item mcpcmd.Item) coreapi.MCPConnectionRow {
	row := projection.ProjectMCPRow(item)
	result := coreapi.MCPConnectionRow{
		ID: row.ID, PublicID: row.PublicID, Source: row.Source, Version: coreapi.MCPVersion(strconv.FormatUint(row.Version, 10)),
		Revision: row.RevisionID, Transport: coreapi.MCPTransport(row.Transport), Endpoint: row.Endpoint,
		Targets: row.Targets, State: row.Status, Enabled: row.Enabled, Ready: row.Ready, Deleted: row.Deleted,
		ReadOnly: row.ReadOnly, ToolCount: row.ToolCount, Authorization: row.Authorization, Recovery: row.Recovery,
	}
	if item.LastDiagnostic != nil {
		result.LastDiagnostic.SetTo(coreMCPDiagnostic(*item.LastDiagnostic))
	}
	return result
}

func coreMCPBindings(rows []projection.MCPValueRow) []coreapi.MCPBinding {
	bindings := make([]coreapi.MCPBinding, 0, len(rows))
	for _, row := range rows {
		if row.Key != "" {
			bindings = append(bindings, coreapi.MCPBinding{Key: row.Key, Kind: coreapi.MCPValueKind(row.Kind)})
		}
	}
	return bindings
}

func (a *coreApplication) ListMCPConnections(ctx context.Context, params coreapi.ListMCPConnectionsParams) (coreapi.ListMCPConnectionsRes, error) {
	if _, err := a.mcpActor(ctx); err != nil {
		return nil, err
	}
	items, err := a.mcp.InventoryByScope(ctx, mcpcmd.InventoryScope(params.Lifecycle.Or(coreapi.ListMCPConnectionsLifecycleActive)))
	if err != nil {
		return nil, err
	}
	providers, err := a.mcp.ProviderIDs(ctx)
	if err != nil {
		return nil, err
	}
	search := strings.ToLower(strings.TrimSpace(params.Q.Or("")))
	rows := make([]coreapi.MCPConnectionRow, 0, len(items))
	for _, item := range items {
		row := coreMCPRow(item)
		if strings.Contains(strings.ToLower(row.PublicID+" "+string(row.Transport)+" "+row.State), search) {
			rows = append(rows, row)
		}
	}
	slices.SortFunc(rows, func(first, second coreapi.MCPConnectionRow) int {
		if cmp := strings.Compare(first.PublicID, second.PublicID); cmp != 0 {
			return cmp
		}
		return strings.Compare(first.ID, second.ID)
	})
	if params.Sort.Or(coreapi.ListMCPConnectionsSortAsc) == coreapi.ListMCPConnectionsSortDesc {
		slices.Reverse(rows)
	}
	page, size := params.Page.Or(1), params.PerPage.Or(10)
	total := len(rows)
	start := total
	if page-1 <= total/size {
		start = (page - 1) * size
	}
	return &coreapi.MCPConnectionPage{Items: rows[start : start+min(size, total-start)], Total: total,
		Providers: append([]string{}, providers...), AuthorizationEnabled: a.mcpAuthorizations != nil}, nil
}

func (a *coreApplication) GetMCPConnection(ctx context.Context, params coreapi.GetMCPConnectionParams) (coreapi.GetMCPConnectionRes, error) {
	authority, err := a.mcpActor(ctx)
	if err != nil {
		return nil, err
	}
	item, err := a.mcp.Get(ctx, params.ID)
	if err != nil {
		return nil, err
	}
	providers, err := a.mcp.ProviderIDs(ctx)
	if err != nil {
		return nil, err
	}
	editor := projection.ProjectMCPEditor(item, providers, false)
	result := &coreapi.MCPConnectionEditor{
		Row: coreMCPRow(item), Command: editor.Command, Directory: editor.Directory, Args: editor.Args, URL: editor.URL,
		TargetsAll: editor.All, ProviderChoices: append([]string{}, providers...),
		Providers: append([]string{}, item.Definition.Targets.Providers...), Env: coreMCPBindings(editor.Env),
		Headers: coreMCPBindings(editor.Headers), DiagnosticAvailable: editor.DiagnosticAvailable,
		AuthorizationEnabled:   a.mcpAuthorizations != nil,
		AuthorizationAvailable: a.mcpAuthorizations != nil && editor.AuthorizationAvailable,
		CanDisconnect:          editor.CanDisconnect, CanRetry: editor.CanRetry, ClientID: editor.ClientID, Scopes: editor.Scopes,
	}
	if result.AuthorizationAvailable {
		attempt, found, err := a.mcpAuthorizations.CurrentAttempt(ctx, params.ID, authority)
		if err != nil {
			return nil, err
		}
		if found {
			result.Attempt.SetTo(coreapi.MCPAuthorizationAttempt{ID: attempt.ID, Device: attempt.Device, ExpiresAt: attempt.ExpiresAt})
		}
	}
	return result, nil
}

func coreMCPDefinition(req *coreapi.MCPConnectionForm) (mcpcmd.Definition, mcpcmd.ValueEdits, error) {
	form := url.Values{
		"transport": {string(req.Transport)}, "command": {req.Command}, "directory": {req.Directory},
		"args": {req.Args}, "url": {req.URL}, "provider": req.Providers,
	}
	if req.TargetsAll {
		form.Set("targets_all", checkedFormValue)
	}
	for prefix, edits := range map[string][]coreapi.MCPValueEdit{"env": req.Env, "header": req.Headers} {
		for _, edit := range edits {
			form.Add(prefix+"_key", edit.Key)
			form.Add(prefix+"_kind", string(edit.Kind))
			form.Add(prefix+"_operation", string(edit.Operation))
			form.Add(prefix+"_value", edit.Value)
		}
	}
	return parseMCPDefinition(form)
}

func (a *coreApplication) CreateMCPConnection(ctx context.Context, req *coreapi.MCPConnectionForm, params coreapi.CreateMCPConnectionParams) (coreapi.CreateMCPConnectionRes, error) {
	actor, err := a.mcpActor(ctx)
	if err != nil {
		return nil, err
	}
	definition, values, err := coreMCPDefinition(req)
	if err != nil {
		return nil, err
	}
	request := mcpcmd.CreateDefinition{PublicID: req.PublicID, Definition: definition, Values: values, Enabled: true, Authority: actor}
	var item mcpcmd.Item
	if params.Probe.Or(false) {
		item, err = a.mcp.Probe(ctx, request)
	} else {
		item, err = a.mcp.Create(ctx, request)
	}
	if err != nil && !params.Probe.Or(false) && item.Connection.ID != "" {
		return &coreapi.MCPConnectionCommitted{ID: item.Connection.ID}, nil
	}
	if err != nil {
		return nil, err
	}
	return &coreapi.MCPConnectionResult{ID: item.Connection.ID, ToolCount: item.ToolCount}, nil
}

func (a *coreApplication) writableMCPConnection(ctx context.Context, id string) (mcpcmd.Item, error) {
	item, err := a.mcp.Get(ctx, id)
	if err != nil {
		return mcpcmd.Item{}, err
	}
	switch {
	case item.Connection.Deleted:
		return mcpcmd.Item{}, mcpcmd.ErrConflict
	case item.Connection.Source != mcpcmd.SourceManaged:
		return mcpcmd.Item{}, mcpcmd.ErrForbidden
	default:
		return item, nil
	}
}

func (a *coreApplication) UpdateMCPConnection(ctx context.Context, req *coreapi.MCPConnectionForm, params coreapi.UpdateMCPConnectionParams) (coreapi.UpdateMCPConnectionRes, error) {
	actor, err := a.mcpActor(ctx)
	if err != nil {
		return nil, err
	}
	item, err := a.writableMCPConnection(ctx, params.ID)
	if err != nil {
		return nil, err
	}
	version, err := mcpVersion(url.Values{"expected_version": {string(req.ExpectedVersion)}})
	if err != nil || req.PublicID != item.Connection.PublicID {
		return nil, mcpcmd.ErrInvalid
	}
	definition, values, err := coreMCPDefinition(req)
	if err != nil {
		return nil, err
	}
	request := mcpcmd.UpdateDefinition{ConnectionID: params.ID, ExpectedVersion: version, Definition: definition,
		Values: values, Enabled: item.Connection.Enabled, Authority: actor}
	if params.Probe.Or(false) {
		item, err = a.mcp.ProbeUpdate(ctx, request)
	} else {
		item, err = a.mcp.Update(ctx, request)
	}
	if err != nil && !params.Probe.Or(false) && item.Connection.ID != "" {
		return &coreapi.MCPConnectionCommitted{ID: item.Connection.ID}, nil
	}
	if err != nil {
		return nil, err
	}
	return &coreapi.MCPConnectionResult{ID: item.Connection.ID, ToolCount: item.ToolCount}, nil
}

func (a *coreApplication) changeMCPConnection(ctx context.Context, req *coreapi.MCPConnectionChange, id string, remove bool) (mcpcmd.Item, error) {
	actor, err := a.mcpActor(ctx)
	if err != nil {
		return mcpcmd.Item{}, err
	}
	if _, err := a.writableMCPConnection(ctx, id); err != nil {
		return mcpcmd.Item{}, err
	}
	version, err := mcpVersion(url.Values{"expected_version": {string(req.ExpectedVersion)}})
	if err != nil || !req.Confirm {
		return mcpcmd.Item{}, mcpcmd.ErrInvalid
	}
	change := mcpcmd.ChangeSelection{ConnectionID: id, ExpectedVersion: version, Enabled: req.Enabled, Authority: actor}
	if remove {
		return a.mcp.Delete(ctx, change)
	}
	return a.mcp.SetEnabled(ctx, change)
}

func (a *coreApplication) SelectMCPConnection(ctx context.Context, req *coreapi.MCPConnectionChange, params coreapi.SelectMCPConnectionParams) (coreapi.SelectMCPConnectionRes, error) {
	item, err := a.changeMCPConnection(ctx, req, params.ID, false)
	if err != nil && item.Connection.ID != "" {
		return &coreapi.MCPConnectionCommitted{ID: item.Connection.ID}, nil
	}
	if err != nil {
		return nil, err
	}
	return &coreapi.SelectMCPConnectionNoContent{}, nil
}

func (a *coreApplication) DeleteMCPConnection(ctx context.Context, req *coreapi.MCPConnectionChange, params coreapi.DeleteMCPConnectionParams) (coreapi.DeleteMCPConnectionRes, error) {
	item, err := a.changeMCPConnection(ctx, req, params.ID, true)
	if err != nil && item.Connection.ID != "" {
		return &coreapi.MCPConnectionCommitted{ID: item.Connection.ID}, nil
	}
	if err != nil {
		return nil, err
	}
	return &coreapi.DeleteMCPConnectionNoContent{}, nil
}

func (a *coreApplication) DiagnoseMCPConnection(ctx context.Context, params coreapi.DiagnoseMCPConnectionParams) (coreapi.DiagnoseMCPConnectionRes, error) {
	actor, err := a.mcpActor(ctx)
	if err != nil {
		return nil, err
	}
	result, err := a.mcp.DiagnoseCurrent(ctx, params.ID, actor)
	if err != nil {
		return nil, err
	}
	projected := coreMCPDiagnostic(result)
	return &projected, nil
}
