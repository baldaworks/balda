package backoffice

import (
	"context"
	"errors"
	"slices"
	"strings"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"github.com/baldaworks/balda/core/internal/apps/backoffice/internal/projection"
	"github.com/baldaworks/balda/core/internal/apps/backoffice/security"
	"github.com/baldaworks/balda/core/internal/apps/balda/plugincmd"
)

type pluginsPrincipalKey struct{}

func (a *coreApplication) pluginsActor(ctx context.Context) (plugincmd.Authority, error) {
	principal, ok := ctx.Value(pluginsPrincipalKey{}).(security.Principal)
	if !ok {
		return plugincmd.Authority{}, security.ErrForbidden
	}
	if a.plugins == nil {
		return plugincmd.Authority{}, plugincmd.ErrUnavailable
	}
	return pluginAuthority(principal), nil
}

func coreMarketplace(row projection.PluginMarketplaceRow) coreapi.PluginMarketplace {
	return coreapi.PluginMarketplace{
		Name: row.Name, Source: row.Source, Ref: row.Ref, Sparse: row.Sparse, DetailPath: row.DetailPath,
		ExpectedState: row.ExpectedState, LastAttempt: row.LastAttempt, LastSuccessful: row.LastSuccessful,
		ResolvedRevision: row.ResolvedRevision, Failed: row.Failed, AvailablePlugins: row.AvailablePlugins,
	}
}

func (a *coreApplication) ListPluginMarketplaces(ctx context.Context, params coreapi.ListPluginMarketplacesParams) (coreapi.ListPluginMarketplacesRes, error) {
	actor, err := a.pluginsActor(ctx)
	if err != nil {
		return nil, err
	}
	items, err := a.plugins.Marketplaces(ctx, actor)
	if err != nil {
		return nil, err
	}
	filter := params.Discovery.Or(coreapi.ListPluginMarketplacesDiscoveryAll)
	search := strings.ToLower(strings.TrimSpace(params.Q.Or("")))
	rows := make([]coreapi.PluginMarketplace, 0, len(items))
	for _, item := range items {
		row := projection.ProjectPluginMarketplaceRow(item)
		state := coreapi.ListPluginMarketplacesDiscoveryPending
		if row.Failed {
			state = coreapi.ListPluginMarketplacesDiscoveryFailed
		} else if row.LastSuccessful != "" {
			state = coreapi.ListPluginMarketplacesDiscoveryReady
		}
		if (filter == coreapi.ListPluginMarketplacesDiscoveryAll || filter == state) &&
			strings.Contains(strings.ToLower(row.Name+" "+row.Source+" "+row.Ref), search) {
			rows = append(rows, coreMarketplace(row))
		}
	}
	slices.SortFunc(rows, func(a, b coreapi.PluginMarketplace) int { return strings.Compare(a.Name, b.Name) })
	if params.Sort.Or(coreapi.ListPluginMarketplacesSortAsc) == coreapi.ListPluginMarketplacesSortDesc {
		slices.Reverse(rows)
	}
	page, size := params.Page.Or(1), params.PerPage.Or(10)
	total := len(rows)
	start := total
	if page-1 <= total/size {
		start = (page - 1) * size
	}
	return &coreapi.PluginMarketplacePage{Items: rows[start : start+min(size, total-start)], Total: total}, nil
}

func projectCoreMarketplaceDetail(detail *projection.PluginMarketplaceDetail) *coreapi.PluginMarketplaceDetail {
	rows := make([]coreapi.PluginMarketplaceCandidate, 0, len(detail.Candidates))
	for _, row := range detail.Candidates {
		rows = append(rows, coreapi.PluginMarketplaceCandidate{
			Name: row.Name, Version: row.Version, Description: row.Description, Marketplace: row.Marketplace,
			Revision: row.Revision, ReviewLabel: row.ReviewLabel, Diagnostic: row.Diagnostic,
			Installed: row.Installed, InstalledPath: row.InstalledPath, Reviewable: row.CandidateToken != "",
			DeclaresBaldaExtension: row.DeclaresBaldaExtension,
		})
	}
	return &coreapi.PluginMarketplaceDetail{Row: coreMarketplace(detail.Row), Candidates: rows,
		Failure: detail.FailureMessage, Diagnostics: detail.DiscoveryMessage}
}

func (a *coreApplication) GetPluginMarketplace(ctx context.Context, params coreapi.GetPluginMarketplaceParams) (coreapi.GetPluginMarketplaceRes, error) {
	actor, err := a.pluginsActor(ctx)
	if err != nil {
		return nil, err
	}
	detail, err := a.plugins.Marketplace(ctx, params.Name, actor)
	if err != nil {
		return nil, err
	}
	installed, err := a.plugins.Inventory(ctx, actor)
	if err != nil {
		return nil, err
	}
	return projectCoreMarketplaceDetail(projection.ProjectPluginMarketplaceDetail(detail, installed)), nil
}

func (a *coreApplication) CreatePluginMarketplace(ctx context.Context, req *coreapi.PluginMarketplaceCreate) (coreapi.CreatePluginMarketplaceRes, error) {
	actor, err := a.pluginsActor(ctx)
	if err != nil {
		return nil, err
	}
	result, err := a.plugins.AddMarketplace(ctx, plugincmd.MarketplaceAdd{
		Name: req.Name, Source: req.Source, Ref: req.Ref, Sparse: req.Sparse, Authority: actor,
	})
	if err != nil {
		return nil, err
	}
	row := coreMarketplace(projection.ProjectPluginMarketplaceRow(result.MarketplaceView))
	return &row, nil
}

func (a *coreApplication) RefreshPluginMarketplace(ctx context.Context, req *coreapi.PluginMarketplaceMutation, params coreapi.RefreshPluginMarketplaceParams) (coreapi.RefreshPluginMarketplaceRes, error) {
	actor, err := a.pluginsActor(ctx)
	if err != nil {
		return nil, err
	}
	result, err := a.plugins.RefreshMarketplace(ctx, plugincmd.MarketplaceMutation{
		Name: params.Name, ExpectedState: req.ExpectedState, Authority: actor,
	})
	// A failed discovery still records the accepted attempt and retains earlier discovery.
	if err != nil && (!errors.Is(err, plugincmd.ErrUnavailable) || result.Name == "" || result.LastAttemptStatus != "failed") {
		return nil, err
	}
	row := coreMarketplace(projection.ProjectPluginMarketplaceRow(result.MarketplaceView))
	return &row, nil
}

func (a *coreApplication) RemovePluginMarketplace(ctx context.Context, req *coreapi.PluginMarketplaceMutation, params coreapi.RemovePluginMarketplaceParams) (coreapi.RemovePluginMarketplaceRes, error) {
	actor, err := a.pluginsActor(ctx)
	if err != nil {
		return nil, err
	}
	if err := a.plugins.RemoveMarketplace(ctx, plugincmd.MarketplaceMutation{
		Name: params.Name, ExpectedState: req.ExpectedState, Confirm: req.Confirm, Authority: actor,
	}); err != nil {
		return nil, err
	}
	return &coreapi.RemovePluginMarketplaceNoContent{}, nil
}
