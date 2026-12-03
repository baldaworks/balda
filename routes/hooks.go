package routes

import (
	"encoding/json"
	"errors"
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

const hooksPath = "/v2/hooks"

type hookFilters struct {
	State  string `json:"state"`
	Search string `json:"q"`
	Sort   string `json:"sort"`
	Page   int    `json:"page"`
}

func (f *hookFilters) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.State, rule.In("all", "enabled", "disabled")), rule.Field(&f.Search, rule.Max(100)), rule.Field(&f.Sort, rule.In("asc", "desc")),
		rule.Field(&f.Page, rule.Min(1)))
}

func (f hookFilters) query() url.Values {
	query := url.Values{}
	if f.State != "all" {
		query.Set("state", f.State)
	}
	if f.Search != "" {
		query.Set("q", f.Search)
	}
	if f.Sort == "desc" {
		query.Set("sort", f.Sort)
	}
	return query
}

type hookInput struct {
	Name            string              `json:"name"`
	Event           coreapi.HookEvent   `json:"event"`
	Command         string              `json:"command"`
	Args            string              `json:"args"`
	Provider        string              `json:"provider"`
	Matcher         string              `json:"matcher"`
	Enabled         bool                `json:"enabled"`
	TimeoutSeconds  int                 `json:"timeout_seconds"`
	ExpectedVersion coreapi.HookVersion `json:"expected_version"`
}

func bindHookForm(r *web.Request) (*coreapi.HookForm, error) {
	var input hookInput
	if err := r.BindInto(&input); err != nil {
		return nil, errors.New("check the hook fields and enter the timeout in whole seconds")
	}
	var values []*string
	if err := json.Unmarshal([]byte(input.Args), &values); err != nil || values == nil || len(values) > 32 {
		return nil, errors.New("arguments must be a JSON array of up to 32 strings")
	}
	args := make([]string, len(values))
	for i, value := range values {
		if value == nil {
			return nil, errors.New("arguments must be a JSON array of strings")
		}
		args[i] = *value
	}
	return &coreapi.HookForm{Name: input.Name, Event: input.Event, Command: input.Command, Args: args,
		Provider: input.Provider, Matcher: input.Matcher, Enabled: input.Enabled, TimeoutSeconds: input.TimeoutSeconds,
		ExpectedVersion: input.ExpectedVersion}, nil
}

func (b backend) hookRoutes(router *routing.Router) {
	router.Get("/hooks", b.hookList)
	router.Post("/hooks", b.hookCreate)
	router.Get("/hooks/{name}", b.hookDetail)
	router.Post("/hooks/{name}", b.hookUpdate)
	router.Post("/hooks/{name}/delete", b.hookDelete)
}

func (b backend) hookList(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	filters := hookFilters{State: "all", Sort: "asc", Page: 1}
	if err := r.QueryInto(&filters); err != nil {
		return web.Fail(err)
	}
	const size = 10
	res, err := client.ListHooks(r, coreapi.ListHooksParams{
		State: coreapi.NewOptListHooksState(coreapi.ListHooksState(filters.State)), Q: coreapi.NewOptString(filters.Search), Sort: coreapi.NewOptListHooksSort(coreapi.ListHooksSort(filters.Sort)),
		Page: coreapi.NewOptInt(filters.Page), PerPage: coreapi.NewOptInt(size),
	})
	if page, ok := res.(*coreapi.HookPage); ok && err == nil {
		if r.URL.Query().Get("new") == "1" {
			return inertia.Render("HookEditor", inertia.Props{"metadata": page.Metadata})
		}
		pager := pagination.New(page.Items, page.Total, pagination.Page{
			URL: &url.URL{Path: hooksPath}, Number: filters.Page, Size: size,
		}).Appends(filters.query())
		query := filters.query()
		if filters.Page > 1 {
			query.Set("page", strconv.Itoa(filters.Page))
		}
		return inertia.Render("Hooks", inertia.Props{
			"rows": page.Items, "total": page.Total, "metadata": page.Metadata, "filters": filters, "query": query.Encode(),
			"previous": pager.PreviousPageURL(), "next": pager.NextPageURL(),
		})
	}
	return hookFailure(r, "", res, err)
}

func (b backend) hookDetail(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	filters := hookFilters{State: "all", Sort: "asc", Page: 1}
	if err := r.QueryInto(&filters); err != nil {
		return web.Fail(err)
	}
	res, err := client.GetHook(r, coreapi.GetHookParams{Name: r.PathValue("name")})
	if hook, ok := res.(*coreapi.HookEditor); ok && err == nil {
		query := filters.query()
		if filters.Page > 1 {
			query.Set("page", strconv.Itoa(filters.Page))
		}
		return inertia.Render("HookEditor", inertia.Props{"definition": hook.Definition, "metadata": hook.Metadata, "list": (&url.URL{Path: hooksPath, RawQuery: query.Encode()}).String()})
	}
	return hookFailure(r, "", res, err)
}

func (b backend) hookCreate(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	location := hooksPath + "?new=1"
	input, err := bindHookForm(r)
	if err != nil {
		return web.Redirect(location).WithError("hook", err.Error())
	}
	res, err := client.CreateHook(r, input)
	if _, ok := res.(*coreapi.CreateHookCreated); ok && err == nil {
		return web.Redirect(hooksPath)
	}
	return hookFailure(r, location, res, err)
}

func (b backend) hookUpdate(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	name := r.PathValue("name")
	location := hooksPath + "/" + url.PathEscape(name)
	input, err := bindHookForm(r)
	if err != nil {
		return web.Redirect(location).WithError("hook", err.Error())
	}
	input.Name = name
	res, err := client.UpdateHook(r, input, coreapi.UpdateHookParams{Name: name})
	if _, ok := res.(*coreapi.UpdateHookNoContent); ok && err == nil {
		return web.Redirect(hooksPath)
	}
	return hookFailure(r, location, res, err)
}

func (b backend) hookDelete(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	name := r.PathValue("name")
	location := hooksPath + "/" + url.PathEscape(name)
	var input coreapi.HookDeleteRequest
	if err := r.BindInto(&input); err != nil {
		return invalidAccessInput(location, err)
	}
	res, err := client.DeleteHook(r, &input, coreapi.DeleteHookParams{Name: name})
	if _, ok := res.(*coreapi.DeleteHookNoContent); ok && err == nil {
		return web.Redirect(hooksPath)
	}
	return hookFailure(r, location, res, err)
}

func hookFailure(r *web.Request, location string, result any, err error) *web.Response {
	if err != nil {
		return web.Abort(http.StatusServiceUnavailable)
	}
	switch result.(type) {
	case *coreapi.ListHooksUnauthorized, *coreapi.GetHookUnauthorized, *coreapi.CreateHookUnauthorized,
		*coreapi.UpdateHookUnauthorized, *coreapi.DeleteHookUnauthorized:
		return unauthorized(r)
	case *coreapi.ListHooksForbidden, *coreapi.GetHookForbidden, *coreapi.CreateHookForbidden,
		*coreapi.UpdateHookForbidden, *coreapi.DeleteHookForbidden:
		return web.Abort(http.StatusForbidden)
	case *coreapi.GetHookNotFound, *coreapi.UpdateHookNotFound, *coreapi.DeleteHookNotFound:
		return web.Abort(http.StatusNotFound)
	case *coreapi.ListHooksBadRequest, *coreapi.GetHookBadRequest:
		return web.Abort(http.StatusBadRequest)
	case *coreapi.CreateHookBadRequest, *coreapi.UpdateHookBadRequest:
		return web.Redirect(location).WithError("hook", "Check the name, event, executable, arguments, matcher and timeout.")
	case *coreapi.CreateHookUnprocessableEntity, *coreapi.UpdateHookUnprocessableEntity:
		return web.Redirect(location).WithError("hook", "Native tool hooks require a supported ACP provider. Every pool member must support the adapter.")
	case *coreapi.DeleteHookBadRequest:
		return web.Redirect(location).WithError("hook", "Confirm the deletion before trying again.")
	case *coreapi.CreateHookConflict, *coreapi.UpdateHookConflict, *coreapi.DeleteHookConflict:
		return web.Redirect(location).WithError("conflict", "Agent hooks changed. Reopen the form and review the current configuration before saving.")
	default:
		if location != "" {
			return web.Redirect(location).WithError("hook", "The operation could not be confirmed. Reopen Agent hooks and check the saved configuration before retrying.")
		}
		return web.Abort(http.StatusServiceUnavailable)
	}
}
