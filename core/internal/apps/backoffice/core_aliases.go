package backoffice

import (
	"context"
	"slices"
	"strconv"
	"strings"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"github.com/baldaworks/balda/core/internal/apps/backoffice/security"
	"github.com/baldaworks/balda/core/internal/apps/balda/aliascmd"
)

type aliasPrincipalKey struct{}

func (a *coreApplication) aliasAuthority(ctx context.Context) (aliascmd.Authority, error) {
	p, ok := ctx.Value(aliasPrincipalKey{}).(security.Principal)
	if !ok {
		return aliascmd.Authority{}, security.ErrForbidden
	}
	if a.aliases == nil {
		return aliascmd.Authority{}, aliascmd.ErrUnavailable
	}
	return aliasAuthority(p), nil
}

func projectCoreAlias(record aliascmd.Record) *coreapi.Alias {
	return &coreapi.Alias{IntegrationID: integrationString(record.IntegrationID), Name: record.Name, LocatorRef: record.LocatorRef,
		Version: coreapi.AliasVersion(strconv.FormatUint(record.Version, 10))}
}

func (a *coreApplication) ListAliases(ctx context.Context, params coreapi.ListAliasesParams) (coreapi.ListAliasesRes, error) {
	authority, err := a.aliasAuthority(ctx)
	if err != nil {
		return nil, err
	}
	records, err := a.aliases.List(ctx, authority)
	if err != nil {
		return nil, err
	}
	query := strings.ToLower(strings.TrimSpace(params.Q.Or("")))
	rows := make([]coreapi.Alias, 0, len(records))
	for _, record := range records {
		if strings.Contains(record.Name, query) || strings.Contains(strings.ToLower(record.LocatorRef), query) {
			rows = append(rows, *projectCoreAlias(record))
		}
	}
	slices.SortFunc(rows, func(first, second coreapi.Alias) int { return strings.Compare(first.Name, second.Name) })
	if params.Sort.Or(coreapi.ListAliasesSortAsc) == coreapi.ListAliasesSortDesc {
		slices.Reverse(rows)
	}
	page, size := params.Page.Or(1), params.PerPage.Or(10)
	total := len(rows)
	start := total
	if page-1 <= total/size {
		start = (page - 1) * size
	}
	return &coreapi.AliasPage{Items: rows[start : start+min(size, total-start)], Total: total}, nil
}

func (a *coreApplication) GetAlias(ctx context.Context, params coreapi.GetAliasParams) (coreapi.GetAliasRes, error) {
	authority, err := a.aliasAuthority(ctx)
	if err != nil {
		return nil, err
	}
	record, err := a.aliases.Get(ctx, params.Name, authority)
	if err != nil {
		return nil, err
	}
	return projectCoreAlias(record), nil
}

func (a *coreApplication) CreateAlias(ctx context.Context, req *coreapi.AliasCreateRequest) (coreapi.CreateAliasRes, error) {
	authority, err := a.aliasAuthority(ctx)
	if err != nil {
		return nil, err
	}
	record, err := a.aliases.Create(ctx, aliascmd.Create{Name: req.Name, LocatorRef: req.LocatorRef, IntegrationID: req.IntegrationID.Or(""), Authority: authority})
	if err != nil {
		return nil, err
	}
	return projectCoreAlias(record), nil
}

func (a *coreApplication) RetargetAlias(ctx context.Context, req *coreapi.AliasRetargetRequest, params coreapi.RetargetAliasParams) (coreapi.RetargetAliasRes, error) {
	authority, err := a.aliasAuthority(ctx)
	if err != nil {
		return nil, err
	}
	version, err := aliasVersion(string(req.ExpectedVersion))
	if err != nil {
		return nil, err
	}
	record, err := a.aliases.Retarget(ctx, aliascmd.Retarget{Name: params.Name, LocatorRef: req.LocatorRef, IntegrationID: req.IntegrationID.Or(""), ExpectedVersion: version, Authority: authority})
	if err != nil {
		return nil, err
	}
	return projectCoreAlias(record), nil
}

func (a *coreApplication) DeleteAlias(ctx context.Context, req *coreapi.AliasDeleteRequest, params coreapi.DeleteAliasParams) (coreapi.DeleteAliasRes, error) {
	authority, err := a.aliasAuthority(ctx)
	if err != nil {
		return nil, err
	}
	version, err := aliasVersion(string(req.ExpectedVersion))
	if err != nil || !req.Confirm {
		return nil, aliascmd.ErrInvalid
	}
	if err := a.aliases.Delete(ctx, aliascmd.Delete{Name: params.Name, ExpectedVersion: version, Authority: authority}); err != nil {
		return nil, err
	}
	return &coreapi.DeleteAliasNoContent{}, nil
}
