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

const memoryPath = "/v2/memory"

type memoryFilters struct {
	Search string `json:"q"`
	Sort   string `json:"sort"`
	Page   int    `json:"page"`
	New    int    `json:"new"`
}

func (f *memoryFilters) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.Search, rule.Max(100)), rule.Field(&f.Sort, rule.In("asc", "desc")), rule.Field(&f.Page, rule.Min(1)))
}

func memoryQuery(r *web.Request) (memoryFilters, error) {
	f := memoryFilters{Sort: "asc", Page: 1}
	err := r.QueryInto(&f)
	return f, err
}

func (f memoryFilters) query() url.Values {
	values := url.Values{}
	if f.Search != "" {
		values.Set("q", f.Search)
	}
	if f.Sort == "desc" {
		values.Set("sort", f.Sort)
	}
	return values
}

func (f memoryFilters) at(path string) string {
	q := f.query()
	if f.Page > 1 {
		q.Set("page", strconv.Itoa(f.Page))
	}
	location := url.URL{Path: path, RawQuery: q.Encode()}
	return location.String()
}

func (b backend) memoryRoutes(router *routing.Router) {
	router.Get("/memory", b.memoryList)
	router.Get("/memory/new", b.memoryList)
	router.Get("/memory/{id}", b.memoryDetail)
	router.Post("/memory", b.memoryCreate)
	router.Post("/memory/{id}", b.memoryEdit)
	router.Post("/memory/{id}/delete", b.memoryDelete)
}

func (b backend) memoryList(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	f, err := memoryQuery(r)
	if err != nil {
		return web.Fail(err)
	}
	const size = 10
	res, err := client.ListMemoryFacts(r, coreapi.ListMemoryFactsParams{Q: coreapi.NewOptString(f.Search),
		Sort: coreapi.NewOptListMemoryFactsSort(coreapi.ListMemoryFactsSort(f.Sort)), Page: coreapi.NewOptInt(f.Page), PerPage: coreapi.NewOptInt(size)})
	if page, ok := res.(*coreapi.MemoryFactPage); ok && err == nil {
		pager := pagination.New(page.Items, page.Total, pagination.Page{URL: &url.URL{Path: memoryPath}, Number: f.Page, Size: size}).Appends(f.query())
		if page.Enabled && (r.URL.Path == memoryPath+"/new" || f.New == 1) {
			return renderFactEditor(f, nil)
		}
		if page.Enabled && f.Page > pager.LastPage() {
			return web.Redirect(pager.URL(pager.LastPage())).WithHeader("Cache-Control", "no-store")
		}
		q := f.query()
		if f.Page > 1 {
			q.Set("page", strconv.Itoa(f.Page))
		}
		return inertia.Render("Memory", inertia.Props{"page": page, "filters": f, "add": f.at(memoryPath + "/new"),
			"query": q.Encode(), "previous": pager.PreviousPageURL(), "next": pager.NextPageURL()}).WithHeader("Cache-Control", "no-store")
	}
	return memoryReadError(r, res, err)
}

func renderFactEditor(f memoryFilters, editor *coreapi.MemoryFactEditor) *web.Response {
	path := memoryPath
	deletePath := ""
	if editor != nil {
		path += "/" + editor.Row.ID
		deletePath = f.at(path + "/delete")
	}
	return inertia.Render("MemoryFact", inertia.Props{"editor": editor, "list": f.at(memoryPath), "action": f.at(path), "remove": deletePath}).
		WithHeader("Cache-Control", "no-store")
}

func (b backend) memoryDetail(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	f, err := memoryQuery(r)
	if err != nil {
		return web.Fail(err)
	}
	res, err := client.GetMemoryFact(r, coreapi.GetMemoryFactParams{ID: r.PathValue("id")})
	if editor, ok := res.(*coreapi.MemoryFactEditor); ok && err == nil {
		return renderFactEditor(f, editor)
	}
	return memoryReadError(r, res, err)
}

func (b backend) memoryCreate(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	f, err := memoryQuery(r)
	if err != nil {
		return web.Fail(err)
	}
	path := f.at(memoryPath + "/new")
	var input coreapi.MemoryFactCreate
	if err := r.BindInto(&input); err != nil {
		return memoryMutationError(r, path, http.StatusBadRequest)
	}
	res, err := client.CreateMemoryFact(r, &input)
	if _, ok := res.(*coreapi.MemoryFact); ok && err == nil {
		return web.Redirect(f.at(memoryPath))
	}
	return memoryMutationError(r, path, memoryStatus(res, err))
}

func (b backend) memoryEdit(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	f, err := memoryQuery(r)
	if err != nil {
		return web.Fail(err)
	}
	id := r.PathValue("id")
	path := f.at(memoryPath + "/" + id)
	var input coreapi.MemoryFactEdit
	if err := r.BindInto(&input); err != nil {
		return memoryMutationError(r, path, http.StatusBadRequest)
	}
	res, err := client.EditMemoryFact(r, &input, coreapi.EditMemoryFactParams{ID: id})
	if _, ok := res.(*coreapi.MemoryFact); ok && err == nil {
		return web.Redirect(f.at(memoryPath))
	}
	return memoryMutationError(r, path, memoryStatus(res, err))
}

func (b backend) memoryDelete(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	f, err := memoryQuery(r)
	if err != nil {
		return web.Fail(err)
	}
	id := r.PathValue("id")
	path := f.at(memoryPath + "/" + id)
	var input coreapi.MemoryFactDelete
	if err := r.BindInto(&input); err != nil {
		return memoryMutationError(r, path, http.StatusBadRequest)
	}
	res, err := client.DeleteMemoryFact(r, &input, coreapi.DeleteMemoryFactParams{ID: id})
	if _, ok := res.(*coreapi.DeleteMemoryFactNoContent); ok && err == nil {
		return web.Redirect(f.at(memoryPath))
	}
	return memoryMutationError(r, path, memoryStatus(res, err))
}

func memoryReadError(r *web.Request, result any, err error) *web.Response {
	switch status := memoryStatus(result, err); status {
	case http.StatusUnauthorized:
		return unauthorized(r)
	case http.StatusUnprocessableEntity, http.StatusServiceUnavailable:
		return inertia.Render("Memory", inertia.Props{"state": status}).WithStatus(status).WithHeader("Cache-Control", "no-store")
	default:
		return web.Abort(status)
	}
}

func memoryMutationError(r *web.Request, path string, status int) *web.Response {
	switch status {
	case http.StatusUnauthorized:
		return unauthorized(r)
	case http.StatusForbidden, http.StatusNotFound:
		return web.Abort(status)
	case http.StatusUnprocessableEntity:
		return web.Redirect(memoryPath).WithError("memory", "Fact memory is disabled in configuration.")
	case http.StatusConflict:
		return web.Redirect(path).WithError("conflict", "Fact memory changed. Reopen this fact before saving or deleting.")
	case http.StatusBadRequest:
		return web.Redirect(path).WithError("memory", "Enter a non-empty fact and confirm deletion when deleting.")
	default:
		return web.Redirect(path).WithError("memory", "The change could not be confirmed. Check Fact memory before retrying.")
	}
}

func memoryStatus(result any, err error) int {
	if err != nil {
		return http.StatusServiceUnavailable
	}
	switch result.(type) {
	case *coreapi.ListMemoryFactsUnauthorized, *coreapi.GetMemoryFactUnauthorized, *coreapi.CreateMemoryFactUnauthorized,
		*coreapi.EditMemoryFactUnauthorized, *coreapi.DeleteMemoryFactUnauthorized:
		return http.StatusUnauthorized
	case *coreapi.ListMemoryFactsForbidden, *coreapi.GetMemoryFactForbidden, *coreapi.CreateMemoryFactForbidden,
		*coreapi.EditMemoryFactForbidden, *coreapi.DeleteMemoryFactForbidden:
		return http.StatusForbidden
	case *coreapi.GetMemoryFactNotFound, *coreapi.EditMemoryFactNotFound, *coreapi.DeleteMemoryFactNotFound:
		return http.StatusNotFound
	case *coreapi.CreateMemoryFactConflict, *coreapi.EditMemoryFactConflict, *coreapi.DeleteMemoryFactConflict:
		return http.StatusConflict
	case *coreapi.ListMemoryFactsBadRequest, *coreapi.GetMemoryFactBadRequest, *coreapi.CreateMemoryFactBadRequest,
		*coreapi.EditMemoryFactBadRequest, *coreapi.DeleteMemoryFactBadRequest:
		return http.StatusBadRequest
	case *coreapi.ListMemoryFactsUnprocessableEntity, *coreapi.GetMemoryFactUnprocessableEntity, *coreapi.CreateMemoryFactUnprocessableEntity,
		*coreapi.EditMemoryFactUnprocessableEntity, *coreapi.DeleteMemoryFactUnprocessableEntity:
		return http.StatusUnprocessableEntity
	default:
		return http.StatusServiceUnavailable
	}
}
