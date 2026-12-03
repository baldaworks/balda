package routes

import (
	"net/http"
	"net/url"
	"strconv"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"go.laravel.com/inertia"
	"go.laravel.com/pagination"
	"go.laravel.com/routing"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"
)

const providersPath = "/v2/providers"

type providerFilters struct {
	Lifecycle string `json:"lifecycle"`
	Search    string `json:"q"`
	Sort      string `json:"sort"`
	Page      int    `json:"page"`
}

func (f *providerFilters) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.Lifecycle, rule.In("active", "deleted", "all")),
		rule.Field(&f.Search, rule.Max(100)), rule.Field(&f.Sort, rule.In("asc", "desc")), rule.Field(&f.Page, rule.Min(1)))
}

func (f providerFilters) listPath() string {
	query := url.Values{}
	if f.Lifecycle != "active" {
		query.Set("lifecycle", f.Lifecycle)
	}
	if f.Search != "" {
		query.Set("q", f.Search)
	}
	if f.Sort == "desc" {
		query.Set("sort", f.Sort)
	}
	if f.Page > 1 {
		query.Set("page", strconv.Itoa(f.Page))
	}
	return (&url.URL{Path: providersPath, RawQuery: query.Encode()}).String()
}

type providerInput struct {
	ID                      string                  `json:"id"`
	Type                    string                  `json:"type"`
	Version                 coreapi.ProviderVersion `json:"expected_version"`
	Model                   string                  `json:"model"`
	ReasoningEffort         string                  `json:"reasoning_effort"`
	Mode                    string                  `json:"mode"`
	Timeout                 string                  `json:"timeout"`
	BridgeVersion           string                  `json:"bridge_version"`
	RegistryID              string                  `json:"registry_id"`
	ModelConfigID           string                  `json:"model_config_id"`
	ReasoningEffortConfigID string                  `json:"reasoning_effort_config_id"`
	ExtraArgs               string                  `json:"extra_args"`
	InheritEnv              string                  `json:"inherit_env"`
	PoolMembers             string                  `json:"pool_members"`
	MCPServers              string                  `json:"mcp_servers"`
	SystemInstructions      string                  `json:"system_instructions"`
	APIKeyAction            string                  `json:"api_key_action"`
	APIKey                  string                  `json:"api_key"`
	EnvironmentAction       string                  `json:"environment_action"`
	Environment             string                  `json:"environment"`
}

func (d providerInput) request() *coreapi.ProviderForm {
	req := &coreapi.ProviderForm{ID: d.ID, Type: d.Type, ExpectedVersion: d.Version,
		Model: coreapi.NewOptString(d.Model), ReasoningEffort: coreapi.NewOptString(d.ReasoningEffort),
		Mode: coreapi.NewOptString(d.Mode), Timeout: coreapi.NewOptString(d.Timeout), BridgeVersion: coreapi.NewOptString(d.BridgeVersion),
		RegistryID: coreapi.NewOptString(d.RegistryID), ModelConfigID: coreapi.NewOptString(d.ModelConfigID),
		ReasoningEffortConfigID: coreapi.NewOptString(d.ReasoningEffortConfigID), ExtraArgs: coreapi.NewOptString(d.ExtraArgs),
		InheritEnv: coreapi.NewOptString(d.InheritEnv), PoolMembers: coreapi.NewOptString(d.PoolMembers),
		McpServers: coreapi.NewOptString(d.MCPServers), SystemInstructions: coreapi.NewOptString(d.SystemInstructions),
	}
	if d.APIKeyAction != "" {
		req.APIKeyAction.SetTo(coreapi.ProviderFormAPIKeyAction(d.APIKeyAction))
	}
	if d.APIKey != "" {
		req.APIKey.SetTo(d.APIKey)
	}
	if d.EnvironmentAction != "" {
		req.EnvironmentAction.SetTo(coreapi.ProviderFormEnvironmentAction(d.EnvironmentAction))
	}
	if d.Environment != "" {
		req.Environment.SetTo(d.Environment)
	}
	return req
}

func (b backend) providerRoutes(router *routing.Router) {
	router.Get("/providers", b.providerList)
	router.Post("/providers", b.providerCreate)
	router.Get("/providers/{id}", b.providerDetail)
	router.Post("/providers/{id}", b.providerUpdate)
	router.Post("/providers/{id}/selection", b.providerSelection)
	router.Post("/providers/{id}/delete", b.providerDelete)
}

func (b backend) providerList(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	f := providerFilters{Lifecycle: "active", Sort: "asc", Page: 1}
	if err := r.QueryInto(&f); err != nil {
		return web.Fail(err)
	}
	const size = 10
	res, err := client.ListProviders(r, coreapi.ListProvidersParams{
		Lifecycle: coreapi.NewOptListProvidersLifecycle(coreapi.ListProvidersLifecycle(f.Lifecycle)), Q: coreapi.NewOptString(f.Search),
		Sort: coreapi.NewOptListProvidersSort(coreapi.ListProvidersSort(f.Sort)), Page: coreapi.NewOptInt(f.Page), PerPage: coreapi.NewOptInt(size),
	})
	if page, ok := res.(*coreapi.ProviderPage); ok && err == nil {
		if r.URL.Query().Get("new") == "1" {
			return inertia.Render("ProviderNew", inertia.Props{"types": page.Types, "version": page.Version})
		}
		pager := pagination.New(page.Items, page.Total, pagination.Page{
			URL: &url.URL{Path: providersPath}, Number: f.Page, Size: size,
		}).Appends(url.Values{"q": {f.Search}, "lifecycle": {f.Lifecycle}, "sort": {f.Sort}})
		return inertia.Render("Providers", inertia.Props{
			"rows": page.Items, "total": page.Total, "filters": f, "previous": pager.PreviousPageURL(), "next": pager.NextPageURL(),
		})
	}
	return providerFailure(r, "", res, err)
}

func (b backend) providerDetail(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	res, err := client.GetProvider(r, coreapi.GetProviderParams{ID: r.PathValue("id")})
	if detail, ok := res.(*coreapi.ProviderEditor); ok && err == nil {
		f := providerFilters{Lifecycle: "active", Sort: "asc", Page: 1}
		if err := r.QueryInto(&f); err != nil {
			return web.Fail(err)
		}
		return inertia.Render("Provider", inertia.Props{"provider": detail, "list": f.listPath()})
	}
	return providerFailure(r, "", res, err)
}

func (b backend) providerCreate(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	location := providersPath + "?new=1"
	var input providerInput
	if err := r.BindInto(&input); err != nil {
		return invalidAccessInput(location, err)
	}
	res, err := client.CreateProvider(r, input.request())
	if result, ok := res.(*coreapi.ProviderWriteResult); ok && err == nil {
		return web.Redirect(providersPath + "/" + url.PathEscape(result.ID))
	}
	return providerFailure(r, location, res, err)
}

func (b backend) providerUpdate(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	id := r.PathValue("id")
	location := providersPath + "/" + url.PathEscape(id)
	var input providerInput
	if err := r.BindInto(&input); err != nil {
		return invalidAccessInput(location, err)
	}
	res, err := client.UpdateProvider(r, input.request(), coreapi.UpdateProviderParams{ID: id})
	if _, ok := res.(*coreapi.ProviderWriteResult); ok && err == nil {
		return web.Redirect(location)
	}
	return providerFailure(r, location, res, err)
}

func (b backend) providerSelection(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	id := r.PathValue("id")
	location := providersPath + "/" + url.PathEscape(id)
	var input coreapi.ProviderSelectRequest
	if err := r.BindInto(&input); err != nil {
		return invalidAccessInput(location, err)
	}
	res, err := client.SelectProvider(r, &input, coreapi.SelectProviderParams{ID: id})
	if _, ok := res.(*coreapi.SelectProviderNoContent); ok && err == nil {
		return web.Redirect(location)
	}
	return providerFailure(r, location, res, err)
}

func (b backend) providerDelete(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	id := r.PathValue("id")
	location := providersPath + "/" + url.PathEscape(id)
	var input coreapi.ProviderDeleteRequest
	if err := r.BindInto(&input); err != nil {
		return invalidAccessInput(location, err)
	}
	res, err := client.DeleteProvider(r, &input, coreapi.DeleteProviderParams{ID: id})
	if _, ok := res.(*coreapi.DeleteProviderNoContent); ok && err == nil {
		return web.Redirect(providersPath)
	}
	return providerFailure(r, location, res, err)
}

func providerFailure(r *web.Request, location string, result any, err error) *web.Response {
	if err != nil {
		return web.Abort(http.StatusServiceUnavailable)
	}
	switch result.(type) {
	case *coreapi.ListProvidersUnauthorized, *coreapi.GetProviderUnauthorized, *coreapi.CreateProviderUnauthorized,
		*coreapi.UpdateProviderUnauthorized, *coreapi.SelectProviderUnauthorized, *coreapi.DeleteProviderUnauthorized:
		return unauthorized(r)
	case *coreapi.ListProvidersForbidden, *coreapi.GetProviderForbidden, *coreapi.CreateProviderForbidden,
		*coreapi.UpdateProviderForbidden, *coreapi.SelectProviderForbidden, *coreapi.DeleteProviderForbidden:
		return web.Abort(http.StatusForbidden)
	case *coreapi.GetProviderNotFound, *coreapi.UpdateProviderNotFound, *coreapi.SelectProviderNotFound, *coreapi.DeleteProviderNotFound:
		return web.Abort(http.StatusNotFound)
	case *coreapi.ListProvidersBadRequest, *coreapi.GetProviderBadRequest:
		return web.Abort(http.StatusBadRequest)
	case *coreapi.CreateProviderBadRequest, *coreapi.UpdateProviderBadRequest, *coreapi.SelectProviderBadRequest, *coreapi.DeleteProviderBadRequest:
		return web.Redirect(location).WithError("provider", "Review the fields and confirmation for this provider type.")
	case *coreapi.CreateProviderConflict, *coreapi.UpdateProviderConflict, *coreapi.SelectProviderConflict, *coreapi.DeleteProviderConflict:
		return web.Redirect(location).WithError("provider", "The provider inventory changed. Review the current values before trying again.")
	default:
		return web.Abort(http.StatusServiceUnavailable)
	}
}
