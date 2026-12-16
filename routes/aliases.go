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

const aliasesPath = "/v2/aliases"

type aliasFilters struct {
	Search string `json:"q"`
	Sort   string `json:"sort"`
	Page   int    `json:"page"`
}

func (f *aliasFilters) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.Search, rule.Max(100)), rule.Field(&f.Sort, rule.In("asc", "desc")),
		rule.Field(&f.Page, rule.Min(1)))
}

func (f aliasFilters) query() url.Values {
	query := url.Values{}
	if f.Search != "" {
		query.Set("q", f.Search)
	}
	if f.Sort == "desc" {
		query.Set("sort", f.Sort)
	}
	return query
}

func (b backend) aliasRoutes(router *routing.Router) {
	router.Get("/aliases", b.aliasList)
	router.Post("/aliases", b.aliasCreate)
	router.Get("/aliases/{name}", b.aliasDetail)
	router.Post("/aliases/{name}", b.aliasRetarget)
	router.Post("/aliases/{name}/delete", b.aliasDelete)
}

func (b backend) aliasList(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	filters := aliasFilters{Sort: "asc", Page: 1}
	if err := r.QueryInto(&filters); err != nil {
		return web.Fail(err)
	}
	const size = 10
	res, err := client.ListAliases(r, coreapi.ListAliasesParams{
		Q: coreapi.NewOptString(filters.Search), Sort: coreapi.NewOptListAliasesSort(coreapi.ListAliasesSort(filters.Sort)),
		Page: coreapi.NewOptInt(filters.Page), PerPage: coreapi.NewOptInt(size),
	})
	if page, ok := res.(*coreapi.AliasPage); ok && err == nil {
		if r.URL.Query().Get("new") == "1" {
			return destinationEditor(r, client, "AliasEditor", inertia.Props{})
		}
		pager := pagination.New(page.Items, page.Total, pagination.Page{
			URL: &url.URL{Path: aliasesPath}, Number: filters.Page, Size: size,
		}).Appends(filters.query())
		query := filters.query()
		if filters.Page > 1 {
			query.Set("page", strconv.Itoa(filters.Page))
		}
		return inertia.Render("Aliases", inertia.Props{
			"rows": page.Items, "total": page.Total, "filters": filters, "query": query.Encode(),
			"previous": pager.PreviousPageURL(), "next": pager.NextPageURL(),
		})
	}
	return aliasFailure(r, "", res, err)
}

func (b backend) aliasDetail(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	filters := aliasFilters{Sort: "asc", Page: 1}
	if err := r.QueryInto(&filters); err != nil {
		return web.Fail(err)
	}
	res, err := client.GetAlias(r, coreapi.GetAliasParams{Name: r.PathValue("name")})
	if alias, ok := res.(*coreapi.Alias); ok && err == nil {
		query := filters.query()
		if filters.Page > 1 {
			query.Set("page", strconv.Itoa(filters.Page))
		}
		return destinationEditor(r, client, "AliasEditor", inertia.Props{"alias": alias, "list": (&url.URL{Path: aliasesPath, RawQuery: query.Encode()}).String()})
	}
	return aliasFailure(r, "", res, err)
}

type aliasInput struct {
	Name            string               `json:"name"`
	LocatorRef      string               `json:"locator_ref"`
	ExpectedVersion coreapi.AliasVersion `json:"expected_version"`
	IntegrationID   string               `json:"integration_id"`
}

func (b backend) aliasCreate(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	location := aliasesPath + "?new=1"
	var input aliasInput
	if err := r.BindInto(&input); err != nil {
		return invalidAccessInput(location, err)
	}
	res, err := client.CreateAlias(r, &coreapi.AliasCreateRequest{Name: input.Name, LocatorRef: input.LocatorRef, IntegrationID: optionalText(input.IntegrationID)})
	if alias, ok := res.(*coreapi.Alias); ok && err == nil {
		return web.Redirect(aliasesPath + "/" + url.PathEscape(alias.Name))
	}
	return aliasFailure(r, location, res, err)
}

func (b backend) aliasRetarget(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	name := r.PathValue("name")
	location := aliasesPath + "/" + url.PathEscape(name)
	var input aliasInput
	if err := r.BindInto(&input); err != nil {
		return invalidAccessInput(location, err)
	}
	res, err := client.RetargetAlias(r, &coreapi.AliasRetargetRequest{ExpectedVersion: input.ExpectedVersion, LocatorRef: input.LocatorRef, IntegrationID: optionalText(input.IntegrationID)}, coreapi.RetargetAliasParams{Name: name})
	if _, ok := res.(*coreapi.Alias); ok && err == nil {
		return web.Redirect(location)
	}
	return aliasFailure(r, location, res, err)
}

func (b backend) aliasDelete(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	name := r.PathValue("name")
	location := aliasesPath + "/" + url.PathEscape(name)
	var input coreapi.AliasDeleteRequest
	if err := r.BindInto(&input); err != nil {
		return invalidAccessInput(location, err)
	}
	res, err := client.DeleteAlias(r, &input, coreapi.DeleteAliasParams{Name: name})
	if _, ok := res.(*coreapi.DeleteAliasNoContent); ok && err == nil {
		return web.Redirect(aliasesPath)
	}
	return aliasFailure(r, location, res, err)
}

func aliasFailure(r *web.Request, location string, result any, err error) *web.Response {
	if err != nil {
		return web.Abort(http.StatusServiceUnavailable)
	}
	switch result.(type) {
	case *coreapi.ListAliasesUnauthorized, *coreapi.GetAliasUnauthorized, *coreapi.CreateAliasUnauthorized,
		*coreapi.RetargetAliasUnauthorized, *coreapi.DeleteAliasUnauthorized:
		return unauthorized(r)
	case *coreapi.ListAliasesForbidden, *coreapi.GetAliasForbidden, *coreapi.CreateAliasForbidden,
		*coreapi.RetargetAliasForbidden, *coreapi.DeleteAliasForbidden:
		return web.Abort(http.StatusForbidden)
	case *coreapi.GetAliasNotFound, *coreapi.RetargetAliasNotFound, *coreapi.DeleteAliasNotFound:
		return web.Abort(http.StatusNotFound)
	case *coreapi.ListAliasesBadRequest, *coreapi.GetAliasBadRequest:
		return web.Abort(http.StatusBadRequest)
	case *coreapi.IntegrationProblem:
		return web.Redirect(location).WithError("integration_id", "Choose an integration for this locator.")
	case *coreapi.CreateAliasBadRequest, *coreapi.RetargetAliasBadRequest:
		return web.Redirect(location).WithError("alias", "Use a lowercase name beginning with a letter and a valid public locator with an enabled integration.")
	case *coreapi.DeleteAliasBadRequest:
		return web.Redirect(location).WithError("alias", "Confirm the deletion before trying again.")
	case *coreapi.CreateAliasConflict:
		return web.Redirect(location).WithError("alias", "An alias with this name already exists.")
	case *coreapi.RetargetAliasConflict:
		return web.Redirect(location).WithError("conflict", "This alias changed. Reopen it and review the current destination before trying again.")
	case *coreapi.DeleteAliasConflict:
		return web.Redirect(location).WithError("conflict", "This alias changed. Reopen it and review its current destination before deleting.")
	default:
		if location != "" {
			return web.Redirect(location).WithError("alias", "The operation could not be completed. Check the current destination before retrying.")
		}
		return web.Abort(http.StatusServiceUnavailable)
	}
}
