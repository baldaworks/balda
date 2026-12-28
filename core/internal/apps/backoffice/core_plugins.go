package backoffice

import (
	"context"
	"errors"
	"slices"
	"strings"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"github.com/baldaworks/balda/core/internal/apps/backoffice/internal/projection"
	"github.com/baldaworks/balda/core/internal/apps/balda/plugincmd"
)

func coreInstalledPlugin(item plugincmd.InstalledView) coreapi.InstalledPlugin {
	return coreapi.InstalledPlugin{Name: item.Name, Version: item.Version, Marketplace: item.Marketplace, Description: item.Description,
		Revision: item.Revision, DetailPath: projection.PluginDetailPath(item.Name), Enabled: item.Enabled,
		RecoveryPending: item.RecoveryPending, DeclaresBaldaExtension: item.DeclaresBaldaExtension}
}

func (a *coreApplication) ListInstalledPlugins(ctx context.Context, params coreapi.ListInstalledPluginsParams) (coreapi.ListInstalledPluginsRes, error) {
	actor, err := a.pluginsActor(ctx)
	if err != nil {
		return nil, err
	}
	items, err := a.plugins.Inventory(ctx, actor)
	if err != nil {
		return nil, err
	}
	filter := params.Selection.Or(coreapi.ListInstalledPluginsSelectionAll)
	search := strings.ToLower(strings.TrimSpace(params.Q.Or("")))
	rows := make([]coreapi.InstalledPlugin, 0, len(items))
	for _, item := range items {
		state := coreapi.ListInstalledPluginsSelectionDisabled
		if item.RecoveryPending {
			state = coreapi.ListInstalledPluginsSelectionPending
		} else if item.Enabled {
			state = coreapi.ListInstalledPluginsSelectionEnabled
		}
		if (filter == coreapi.ListInstalledPluginsSelectionAll || filter == state) &&
			strings.Contains(strings.ToLower(item.Name+" "+item.Description+" "+item.Marketplace), search) {
			rows = append(rows, coreInstalledPlugin(item))
		}
	}
	slices.SortFunc(rows, func(a, b coreapi.InstalledPlugin) int { return strings.Compare(a.Name, b.Name) })
	if params.Sort.Or(coreapi.ListInstalledPluginsSortAsc) == coreapi.ListInstalledPluginsSortDesc {
		slices.Reverse(rows)
	}
	page, size := params.Page.Or(1), params.PerPage.Or(10)
	total := len(rows)
	start := total
	if page-1 <= total/size {
		start = (page - 1) * size
	}
	return &coreapi.InstalledPluginPage{Items: rows[start : start+min(size, total-start)], Total: total}, nil
}

func (a *coreApplication) GetInstalledPlugin(ctx context.Context, params coreapi.GetInstalledPluginParams) (coreapi.GetInstalledPluginRes, error) {
	actor, err := a.pluginsActor(ctx)
	if err != nil {
		return nil, err
	}
	detail, err := a.plugins.Detail(ctx, params.Name, actor)
	if err != nil {
		return nil, err
	}
	view := projection.ProjectPluginDetail(detail)
	revisions := make([]coreapi.PluginRevision, 0, len(view.Revisions))
	for _, revision := range view.Revisions {
		item := coreapi.PluginRevision{Version: revision.Version, Revision: revision.Revision, Current: revision.Current, Available: revision.Available}
		if !revision.RetainedAt.IsZero() {
			item.RetainedAt = revision.RetainedAt.UTC().Format("2006-01-02 15:04:05 UTC")
		}
		revisions = append(revisions, item)
	}
	tables := make([]coreapi.PluginContributionTable, 0, len(view.ContributionTables))
	for _, table := range view.ContributionTables {
		items := make([]coreapi.PluginContribution, 0, len(table.Items))
		for _, item := range table.Items {
			items = append(items, coreapi.PluginContribution{Name: item.Name, Description: item.Description, Transport: item.Transport})
		}
		tables = append(tables, coreapi.PluginContributionTable{Label: table.Label, Items: items})
	}
	hooks := make([]coreapi.PackageHook, 0, len(detail.Hooks))
	for _, h := range detail.Hooks {
		recent := make([]coreapi.HookOutcome, 0, len(h.Recent))
		for _, item := range h.Recent {
			recent = append(recent, coreapi.HookOutcome{StartedAt: item.StartedAt, Source: item.Source, Outcome: item.Outcome, Duration: item.Duration})
		}
		hooks = append(hooks, coreapi.PackageHook{
			Recent: recent,
			Name: h.Name, Event: h.Event, Digest: h.Digest, Version: h.Version, Enabled: h.Enabled,
			ManifestProviders: append([]string{}, h.ManifestProviders...), ManifestMatcher: h.ManifestMatcher, ManifestTimeout: h.ManifestTimeout,
			Providers: append([]string{}, h.Providers...), Matcher: h.Matcher, TimeoutSeconds: h.TimeoutSeconds,
		})
	}
	return &coreapi.InstalledPluginDetail{Hooks: hooks, Row: coreInstalledPlugin(detail.InstalledView), ExpectedState: view.ExpectedState,
		CurrentCatalog: view.CurrentCatalog, RuntimeHealth: view.RuntimeHealth, OriginAvailable: view.OriginAvailable, Removed: view.Removed,
		CanEnable: view.CanEnable, RevisionCurrent: view.Runtime.RevisionCurrent, Revisions: revisions, Contributions: tables,
		DesiredMcpServers: view.Runtime.DesiredMCPServers, ReadyMcpServers: view.Runtime.ReadyMCPServers, DegradedMcpServers: view.Runtime.DegradedMCPServers,
		Diagnostics: append([]string{}, view.Diagnostics...)}, nil
}

func (a *coreApplication) ReviewPlugin(ctx context.Context, params coreapi.ReviewPluginParams) (coreapi.ReviewPluginRes, error) {
	actor, err := a.pluginsActor(ctx)
	if err != nil {
		return nil, err
	}
	marketplace := params.Marketplace.Or("")
	current, readErr := a.plugins.Detail(ctx, params.Name, actor)
	if marketplace == "" {
		if readErr != nil {
			return nil, readErr
		}
		if current.Removed || current.RecoveryPending || !current.OriginAvailable {
			return nil, plugincmd.ErrUnavailable
		}
	} else if !errors.Is(readErr, plugincmd.ErrNotFound) {
		if readErr != nil {
			return nil, readErr
		}
		return nil, plugincmd.ErrConflict
	}
	candidate, err := a.plugins.Candidate(ctx, params.Name, marketplace, actor)
	if err != nil {
		return nil, err
	}
	if candidate.CandidateToken == "" || candidate.ExpectedState == "" {
		return nil, plugincmd.ErrUnavailable
	}
	if marketplace == "" && current.Revision == candidate.Revision {
		return nil, plugincmd.ErrConflict
	}
	return &coreapi.PluginReview{Name: candidate.Name, Version: candidate.Version, Marketplace: candidate.Marketplace,
		Description: candidate.Description, Revision: candidate.Revision, ExpectedState: candidate.ExpectedState,
		CandidateToken: candidate.CandidateToken, Diagnostics: append([]string{}, projection.ProjectPluginDiagnostics(candidate.DiagnosticCodes)...),
		Capabilities: coreapi.PluginCapabilities{Commands: candidate.Capabilities.Commands, Skills: candidate.Capabilities.Skills,
			McpServers: candidate.Capabilities.MCPServers, Diagnostics: candidate.Capabilities.Diagnostics}}, nil
}

func (a *coreApplication) ApplyPluginAction(ctx context.Context, req *coreapi.PluginAction) (coreapi.ApplyPluginActionRes, error) {
	actor, err := a.pluginsActor(ctx)
	if err != nil {
		return nil, err
	}
	var hook *plugincmd.PackageHookChange
	if h, ok := req.Hook.Get(); ok {
		hook = &plugincmd.PackageHookChange{
			Action: string(h.Action), Name: h.Name, Digest: h.Digest, Version: h.Version,
			Providers: h.Providers, Matcher: h.Matcher, TimeoutSeconds: h.TimeoutSeconds,
		}
	}
	outcome, err := a.plugins.MutatePlugin(ctx, plugincmd.PluginMutation{Hook: hook, Operation: plugincmd.Operation(req.Operation),
		PluginName: req.Name, MarketplaceName: req.Marketplace, ExpectedState: req.ExpectedState, CandidateToken: req.CandidateToken,
		Revision: req.Revision, Confirm: req.Confirm, Authority: actor})
	if err != nil && (!outcome.Accepted || !outcome.RecoveryPending) {
		return nil, err
	}
	return &coreapi.PluginActionOutcome{Name: outcome.PluginName, RecoveryPending: outcome.RecoveryPending}, nil
}
