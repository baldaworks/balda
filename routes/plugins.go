package routes

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"go.laravel.com/inertia"
	"go.laravel.com/pagination"
	"go.laravel.com/routing"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"
)

const pluginsPath = "/plugins"

func (b backend) pluginRoutes(router *routing.Router) {
	router.Get("/plugins", b.pluginList)
	router.Get("/plugins/installed/{name}", b.pluginDetail)
	router.Get("/plugins/installed/{name}/upgrade", b.pluginUpgrade)
	router.Get("/plugins/install", b.pluginInstall)
	router.Post("/plugins/install", b.pluginInstallAction)
	router.Post("/plugins/installed/{name}/{operation}", b.pluginChange)
}

type installedPluginFilters struct {
	Selection string `json:"selection"`
	Search    string `json:"q"`
	Sort      string `json:"sort"`
	Page      int    `json:"page"`
}

func (f *installedPluginFilters) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.Selection, rule.In("all", "enabled", "disabled", "pending")),
		rule.Field(&f.Search, rule.Max(100)), rule.Field(&f.Sort, rule.In("asc", "desc")), rule.Field(&f.Page, rule.Min(1)))
}

func (f installedPluginFilters) query() url.Values {
	query := url.Values{}
	if f.Selection != "all" {
		query.Set("selection", f.Selection)
	}
	if f.Sort == "desc" {
		query.Set("sort", f.Sort)
	}
	if f.Search != "" {
		query.Set("q", f.Search)
	}
	return query
}

func (b backend) pluginList(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	f := installedPluginFilters{Selection: "all", Sort: "asc", Page: 1}
	if err := r.QueryInto(&f); err != nil {
		return web.Fail(err)
	}
	const size = 10
	res, err := client.ListInstalledPlugins(r, coreapi.ListInstalledPluginsParams{
		Selection: coreapi.NewOptListInstalledPluginsSelection(coreapi.ListInstalledPluginsSelection(f.Selection)),
		Q:         coreapi.NewOptString(f.Search), Sort: coreapi.NewOptListInstalledPluginsSort(coreapi.ListInstalledPluginsSort(f.Sort)),
		Page: coreapi.NewOptInt(f.Page), PerPage: coreapi.NewOptInt(size),
	})
	if page, ok := res.(*coreapi.InstalledPluginPage); ok && err == nil {
		q := f.query()
		pager := pagination.New(page.Items, page.Total, pagination.Page{URL: &url.URL{Path: pluginsPath}, Number: f.Page, Size: size}).Appends(q)
		if f.Page > 1 {
			q.Set("page", strconv.Itoa(f.Page))
		}
		return inertia.Render("Plugins", inertia.Props{"rows": page.Items, "total": page.Total, "filters": f,
			"previous": pager.PreviousPageURL(), "next": pager.NextPageURL(), "query": q.Encode()})
	}
	return pluginReadError(r, res, err)
}

func (b backend) pluginDetail(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	f := installedPluginFilters{Selection: "all", Sort: "asc", Page: 1}
	if err := r.QueryInto(&f); err != nil {
		return web.Fail(err)
	}
	res, err := client.GetInstalledPlugin(r, coreapi.GetInstalledPluginParams{Name: r.PathValue("name")})
	if detail, ok := res.(*coreapi.InstalledPluginDetail); ok && err == nil {
		q := f.query()
		if f.Page > 1 {
			q.Set("page", strconv.Itoa(f.Page))
		}
		return inertia.Render("Plugin", inertia.Props{"detail": detail, "list": (&url.URL{Path: pluginsPath, RawQuery: q.Encode()}).String()})
	}
	return pluginReadError(r, res, err)
}

type pluginInstallQuery struct {
	Marketplace string `json:"marketplace"`
	Plugin      string `json:"plugin"`
}

func (q *pluginInstallQuery) Rules() validation.Rules {
	return validation.For(q, rule.Field(&q.Marketplace, rule.Max(64)), rule.Field(&q.Plugin, rule.Max(64)))
}

func (b backend) pluginInstall(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	var f pluginInstallQuery
	if err := r.QueryInto(&f); err != nil {
		return web.Fail(err)
	}
	markets := make([]string, 0)
	const size = 100
	for n := 1; ; n++ {
		res, err := client.ListPluginMarketplaces(r, coreapi.ListPluginMarketplacesParams{
			Page: coreapi.NewOptInt(n), PerPage: coreapi.NewOptInt(size),
		})
		page, ok := res.(*coreapi.PluginMarketplacePage)
		if !ok || err != nil {
			return pluginReadError(r, res, err)
		}
		for _, market := range page.Items {
			markets = append(markets, market.Name)
		}
		if n*size >= page.Total || len(page.Items) < size {
			break
		}
	}
	props := inertia.Props{"markets": markets, "selection": f, "candidates": []coreapi.PluginMarketplaceCandidate{},
		"cancel": pluginsPath, "action": pluginsPath + "/install"}
	if f.Marketplace == "" {
		return inertia.Render("PluginReview", props)
	}
	res, err := client.GetPluginMarketplace(r, coreapi.GetPluginMarketplaceParams{Name: f.Marketplace})
	market, ok := res.(*coreapi.PluginMarketplaceDetail)
	if !ok || err != nil {
		return pluginReadError(r, res, err)
	}
	props["marketPath"] = market.Row.DetailPath
	candidates := make([]coreapi.PluginMarketplaceCandidate, 0, len(market.Candidates))
	for _, candidate := range market.Candidates {
		if candidate.Reviewable {
			candidates = append(candidates, candidate)
		}
	}
	props["candidates"] = candidates
	if market.Row.Failed || market.Row.LastSuccessful == "" {
		props["reviewError"] = "Refresh this marketplace successfully before reviewing a plugin."
		return inertia.Render("PluginReview", props)
	}
	if f.Plugin == "" {
		return inertia.Render("PluginReview", props)
	}
	for _, candidate := range candidates {
		if candidate.Name == f.Plugin && candidate.Installed {
			props["existing"] = candidate.InstalledPath
			return inertia.Render("PluginReview", props)
		}
	}
	review, err := client.ReviewPlugin(r, coreapi.ReviewPluginParams{Name: f.Plugin, Marketplace: coreapi.NewOptString(f.Marketplace)})
	return renderPluginReview(r, props, review, err)
}

func (b backend) pluginUpgrade(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	name := r.PathValue("name")
	path := pluginsPath + "/installed/" + url.PathEscape(name)
	review, err := client.ReviewPlugin(r, coreapi.ReviewPluginParams{Name: name})
	return renderPluginReview(r, inertia.Props{"upgrade": true, "cancel": path, "action": path + "/upgrade"}, review, err)
}

func renderPluginReview(r *web.Request, props inertia.Props, result any, err error) *web.Response {
	if review, ok := result.(*coreapi.PluginReview); ok && err == nil {
		props["candidate"] = review
	} else {
		status := pluginStatus(result, err)
		if status == http.StatusUnauthorized || status == http.StatusForbidden {
			return pluginReadError(r, result, err)
		}
		props["reviewError"] = pluginMessage(status)
	}
	return inertia.Render("PluginReview", props).WithHeader("Cache-Control", "no-store")
}

func (b backend) pluginInstallAction(r *web.Request) *web.Response {
	bound := coreapi.PluginAction{}
	if err := r.BindInto(&bound); err != nil {
		return web.Redirect(pluginsPath+"/install").WithError("plugin", pluginMessage(http.StatusBadRequest))
	}
	bound.Operation = coreapi.PluginActionOperationInstall
	query := url.Values{"marketplace": {bound.Marketplace}, "plugin": {bound.Name}}
	return b.applyPlugin(r, bound, pluginsPath+"/install?"+query.Encode())
}

func (b backend) pluginChange(r *web.Request) *web.Response {
	name := r.PathValue("name")
	path := pluginsPath + "/installed/" + url.PathEscape(name)
	bound := coreapi.PluginAction{}
	operation := coreapi.PluginActionOperation(r.PathValue("operation"))
	if operation == coreapi.PluginActionOperationInstall || operation.Validate() != nil {
		return web.Abort(http.StatusBadRequest)
	}
	if operation == coreapi.PluginActionOperationChangeHook {
		var form struct {
			Expected  string `json:"expected_state"`
			Revision  string `json:"revision"`
			Confirm   bool   `json:"confirm"`
			Action    string `json:"hook_action"`
			Name      string `json:"hook_name"`
			Digest    string `json:"digest"`
			Version   int64  `json:"hook_version"`
			Providers string `json:"providers"`
			Matcher   string `json:"matcher"`
			Timeout   int    `json:"timeout_seconds"`
		}
		if err := r.BindInto(&form); err != nil {
			return web.Redirect(path).WithError("plugin", pluginMessage(http.StatusBadRequest))
		}
		providers := []string{}
		if strings.TrimSpace(form.Providers) != "" {
			for _, provider := range strings.Split(form.Providers, ",") {
				providers = append(providers, strings.TrimSpace(provider))
			}
		}
		bound.ExpectedState, bound.Revision, bound.Confirm = form.Expected, form.Revision, form.Confirm
		bound.Hook.SetTo(coreapi.PackageHookChange{
			Action: coreapi.PackageHookChangeAction(form.Action), Name: form.Name,
			Digest: form.Digest, Version: form.Version, Providers: providers,
			Matcher: form.Matcher, TimeoutSeconds: form.Timeout,
		})
	} else if err := r.BindInto(&bound); err != nil {
		return web.Redirect(path).WithError("plugin", pluginMessage(http.StatusBadRequest))
	}
	bound.Name, bound.Operation = name, operation
	if operation == coreapi.PluginActionOperationUpgrade {
		path += "/upgrade"
	}
	return b.applyPlugin(r, bound, path)
}

func (b backend) applyPlugin(r *web.Request, input coreapi.PluginAction, recovery string) *web.Response {
	client, fail := b.authenticatedWithTimeout(r, marketplaceRefreshTimeout)
	if fail != nil {
		return fail
	}
	res, err := client.ApplyPluginAction(r, &input)
	if outcome, ok := res.(*coreapi.PluginActionOutcome); ok && err == nil {
		path := pluginsPath + "/installed/" + url.PathEscape(outcome.Name)
		if outcome.RecoveryPending {
			return web.Redirect(path).WithError("plugin", "The change was saved. Recover publication to activate it in the catalog.")
		}
		if input.Operation == coreapi.PluginActionOperationRemove || input.Operation == coreapi.PluginActionOperationRecoverPublication {
			return web.Redirect(pluginsPath)
		}
		return web.Redirect(path)
	}
	status := pluginStatus(res, err)
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden:
		return pluginReadError(r, res, err)
	case http.StatusConflict:
		return web.Redirect(recovery).WithError("conflict", pluginMessage(status))
	default:
		return web.Redirect(recovery).WithError("plugin", pluginMessage(status))
	}
}

func pluginMessage(status int) string {
	switch status {
	case http.StatusBadRequest:
		return "Review the selected plugin and confirm the requested action."
	case http.StatusNotFound:
		return "This plugin or its selected revision is no longer available."
	case http.StatusConflict:
		return "The plugin or its catalog changed, or the revision is already selected. Reopen the current plugin before trying again."
	default:
		return "The plugin operation could not be confirmed. Check the current selection or refresh the marketplace before retrying."
	}
}
