package routes

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"go.laravel.com/inertia"
	"go.laravel.com/pagination"
	"go.laravel.com/routing"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"
)

const (
	marketplacesPath          = "/v2/plugins/marketplaces"
	marketplaceRefreshTimeout = 2*time.Minute + 5*time.Second
)

type marketplaceFilters struct {
	Discovery string `json:"discovery"`
	Search    string `json:"q"`
	Sort      string `json:"sort"`
	Page      int    `json:"page"`
}

func (f *marketplaceFilters) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.Discovery, rule.In("all", "pending", "ready", "failed")),
		rule.Field(&f.Search, rule.Max(100)), rule.Field(&f.Sort, rule.In("asc", "desc")), rule.Field(&f.Page, rule.Min(1)))
}

func (f marketplaceFilters) query() url.Values {
	q := url.Values{}
	if f.Discovery != "all" {
		q.Set("discovery", f.Discovery)
	}
	if f.Search != "" {
		q.Set("q", f.Search)
	}
	if f.Sort == "desc" {
		q.Set("sort", f.Sort)
	}
	return q
}

func marketplaceQuery(r *web.Request) (marketplaceFilters, error) {
	f := marketplaceFilters{Discovery: "all", Sort: "asc", Page: 1}
	err := r.QueryInto(&f)
	return f, err
}

func (f marketplaceFilters) location(path string) string {
	q := f.query()
	if f.Page > 1 {
		q.Set("page", strconv.Itoa(f.Page))
	}
	if len(q) != 0 {
		return path + "?" + q.Encode()
	}
	return path
}

func (b backend) marketplaceRoutes(router *routing.Router) {
	router.Get("/plugins/marketplaces", b.marketplaceList)
	router.Get("/plugins/marketplaces/new", b.marketplaceNew)
	router.Get("/plugins/marketplaces/definitions/{name}", b.marketplaceDetail)
	router.Post("/plugins/marketplaces", b.marketplaceCreate)
	router.Post("/plugins/marketplaces/definitions/{name}/refresh", b.marketplaceRefresh)
	router.Post("/plugins/marketplaces/definitions/{name}/remove", b.marketplaceRemove)
}

func (b backend) marketplaceList(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	f, err := marketplaceQuery(r)
	if err != nil {
		return web.Fail(err)
	}
	const size = 10
	res, err := client.ListPluginMarketplaces(r, coreapi.ListPluginMarketplacesParams{
		Discovery: coreapi.NewOptListPluginMarketplacesDiscovery(coreapi.ListPluginMarketplacesDiscovery(f.Discovery)),
		Sort:      coreapi.NewOptListPluginMarketplacesSort(coreapi.ListPluginMarketplacesSort(f.Sort)), Q: coreapi.NewOptString(f.Search),
		Page: coreapi.NewOptInt(f.Page), PerPage: coreapi.NewOptInt(size),
	})
	if page, ok := res.(*coreapi.PluginMarketplacePage); ok && err == nil {
		pager := pagination.New(page.Items, page.Total, pagination.Page{
			URL: &url.URL{Path: marketplacesPath}, Number: f.Page, Size: size,
		}).Appends(f.query())
		return inertia.Render("Marketplaces", inertia.Props{"rows": page.Items, "total": page.Total, "filters": f,
			"previous": pager.PreviousPageURL(), "next": pager.NextPageURL(), "addPath": f.location(marketplacesPath + "/new"),
			"query": strings.TrimPrefix(f.location(""), "?")})
	}
	return pluginReadError(r, res, err)
}

func (b backend) marketplaceNew(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	f, err := marketplaceQuery(r)
	if err != nil {
		return web.Fail(err)
	}
	res, err := client.ListPluginMarketplaces(r, coreapi.ListPluginMarketplacesParams{PerPage: coreapi.NewOptInt(1)})
	if _, ok := res.(*coreapi.PluginMarketplacePage); !ok || err != nil {
		return pluginReadError(r, res, err)
	}
	draft, _ := r.Session().Value[marketplaceDraft]("marketplace-draft")
	return renderMarketplaceNew(f, draft)
}

type marketplaceDraft struct {
	Name   string `json:"name"`
	Ref    string `json:"ref"`
	Sparse string `json:"sparse"`
}

func renderMarketplaceNew(f marketplaceFilters, draft marketplaceDraft) *web.Response {
	return inertia.Render("Marketplace", inertia.Props{"draft": draft, "list": f.location(marketplacesPath), "formPath": f.location(marketplacesPath)})
}

func (b backend) marketplaceCreate(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	f, err := marketplaceQuery(r)
	if err != nil {
		return web.Fail(err)
	}
	var input struct {
		Name   string `json:"name"`
		Source string `json:"source"`
		Ref    string `json:"ref"`
		Sparse string `json:"sparse"`
	}
	if err := r.BindInto(&input); err != nil {
		return web.Redirect(f.location(marketplacesPath+"/new")).WithError("plugin", marketplaceMessage(http.StatusBadRequest))
	}
	sparse := make([]string, 0)
	for _, line := range strings.Split(input.Sparse, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			sparse = append(sparse, line)
		}
	}
	res, err := client.CreatePluginMarketplace(r, &coreapi.PluginMarketplaceCreate{Name: input.Name, Source: input.Source, Ref: input.Ref, Sparse: sparse})
	if row, ok := res.(*coreapi.PluginMarketplace); ok && err == nil {
		return web.Redirect(f.location("/v2" + row.DetailPath))
	}
	status := pluginStatus(res, err)
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return pluginReadError(r, res, err)
	}
	r.Session().Flash("marketplace-draft", marketplaceDraft{Name: input.Name, Ref: input.Ref, Sparse: input.Sparse})
	return web.Redirect(f.location(marketplacesPath+"/new")).WithError("plugin", marketplaceMessage(status))
}

func (b backend) marketplaceDetail(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	f, err := marketplaceQuery(r)
	if err != nil {
		return web.Fail(err)
	}
	res, err := client.GetPluginMarketplace(r, coreapi.GetPluginMarketplaceParams{Name: r.PathValue("name")})
	if detail, ok := res.(*coreapi.PluginMarketplaceDetail); ok && err == nil {
		path := "/v2" + detail.Row.DetailPath
		return inertia.Render("Marketplace", inertia.Props{"detail": detail, "list": f.location(marketplacesPath),
			"refreshPath": f.location(path + "/refresh"), "removePath": f.location(path + "/remove")})
	}
	return pluginReadError(r, res, err)
}

func (b backend) marketplaceRefresh(r *web.Request) *web.Response {
	client, fail := b.authenticatedWithTimeout(r, marketplaceRefreshTimeout)
	if fail != nil {
		return fail
	}
	f, err := marketplaceQuery(r)
	if err != nil {
		return web.Fail(err)
	}
	name := r.PathValue("name")
	path := f.location(marketplacesPath + "/definitions/" + url.PathEscape(name))
	var input coreapi.PluginMarketplaceMutation
	if err := r.BindInto(&input); err != nil {
		return web.Redirect(path).WithError("plugin", marketplaceMessage(http.StatusBadRequest))
	}
	res, err := client.RefreshPluginMarketplace(r, &input, coreapi.RefreshPluginMarketplaceParams{Name: name})
	if _, ok := res.(*coreapi.PluginMarketplace); ok && err == nil {
		return web.Redirect(path)
	}
	return marketplaceMutationFailure(r, path, res, err)
}

func (b backend) marketplaceRemove(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	f, err := marketplaceQuery(r)
	if err != nil {
		return web.Fail(err)
	}
	name := r.PathValue("name")
	path := f.location(marketplacesPath + "/definitions/" + url.PathEscape(name))
	var input coreapi.PluginMarketplaceMutation
	if err := r.BindInto(&input); err != nil {
		return web.Redirect(path).WithError("plugin", marketplaceMessage(http.StatusBadRequest))
	}
	res, err := client.RemovePluginMarketplace(r, &input, coreapi.RemovePluginMarketplaceParams{Name: name})
	if _, ok := res.(*coreapi.RemovePluginMarketplaceNoContent); ok && err == nil {
		return web.Redirect(f.location(marketplacesPath))
	}
	return marketplaceMutationFailure(r, path, res, err)
}

func marketplaceMutationFailure(r *web.Request, path string, result any, err error) *web.Response {
	switch status := pluginStatus(result, err); status {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound:
		return pluginReadError(r, result, err)
	case http.StatusConflict:
		return web.Redirect(path).WithError("conflict", "This marketplace changed. Review the current definition before trying again.")
	default:
		return web.Redirect(path).WithError("plugin", marketplaceMessage(status))
	}
}

func pluginReadError(r *web.Request, result any, err error) *web.Response {
	status := pluginStatus(result, err)
	if status == http.StatusUnauthorized {
		return unauthorized(r)
	}
	return web.Abort(status)
}

func pluginStatus(result any, err error) int {
	if err == nil {
		switch result.(type) {
		case *coreapi.ListPluginMarketplacesUnauthorized, *coreapi.GetPluginMarketplaceUnauthorized, *coreapi.CreatePluginMarketplaceUnauthorized,
			*coreapi.RefreshPluginMarketplaceUnauthorized, *coreapi.RemovePluginMarketplaceUnauthorized,
			*coreapi.ListInstalledPluginsUnauthorized, *coreapi.GetInstalledPluginUnauthorized, *coreapi.ReviewPluginUnauthorized, *coreapi.ApplyPluginActionUnauthorized:
			return http.StatusUnauthorized
		case *coreapi.ListPluginMarketplacesForbidden, *coreapi.GetPluginMarketplaceForbidden, *coreapi.CreatePluginMarketplaceForbidden,
			*coreapi.RefreshPluginMarketplaceForbidden, *coreapi.RemovePluginMarketplaceForbidden,
			*coreapi.ListInstalledPluginsForbidden, *coreapi.GetInstalledPluginForbidden, *coreapi.ReviewPluginForbidden, *coreapi.ApplyPluginActionForbidden:
			return http.StatusForbidden
		case *coreapi.GetPluginMarketplaceNotFound, *coreapi.RefreshPluginMarketplaceNotFound, *coreapi.RemovePluginMarketplaceNotFound,
			*coreapi.ListInstalledPluginsNotFound, *coreapi.GetInstalledPluginNotFound, *coreapi.ReviewPluginNotFound, *coreapi.ApplyPluginActionNotFound:
			return http.StatusNotFound
		case *coreapi.CreatePluginMarketplaceConflict, *coreapi.RefreshPluginMarketplaceConflict, *coreapi.RemovePluginMarketplaceConflict,
			*coreapi.ListInstalledPluginsConflict, *coreapi.GetInstalledPluginConflict, *coreapi.ReviewPluginConflict, *coreapi.ApplyPluginActionConflict:
			return http.StatusConflict
		case *coreapi.ListPluginMarketplacesBadRequest, *coreapi.GetPluginMarketplaceBadRequest, *coreapi.CreatePluginMarketplaceBadRequest,
			*coreapi.RefreshPluginMarketplaceBadRequest, *coreapi.RemovePluginMarketplaceBadRequest,
			*coreapi.ListInstalledPluginsBadRequest, *coreapi.GetInstalledPluginBadRequest, *coreapi.ReviewPluginBadRequest, *coreapi.ApplyPluginActionBadRequest:
			return http.StatusBadRequest
		}
	}
	return http.StatusServiceUnavailable
}

func marketplaceMessage(status int) string {
	switch status {
	case http.StatusBadRequest:
		return "Check the marketplace fields and confirm the requested action."
	case http.StatusConflict:
		return "A marketplace with this name already exists."
	default:
		return "The marketplace operation could not be confirmed. Check the current definition before retrying."
	}
}
