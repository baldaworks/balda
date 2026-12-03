package routes

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"go.laravel.com/inertia"
	"go.laravel.com/pagination"
	"go.laravel.com/routing"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"
)

const mcpPath = "/v2/mcp"

type mcpFilters struct {
	Lifecycle string `json:"lifecycle"`
	Search    string `json:"q"`
	Sort      string `json:"sort"`
	Page      int    `json:"page"`
}

func (f *mcpFilters) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.Lifecycle, rule.In("active", "deleted", "all")),
		rule.Field(&f.Search, rule.Max(100)), rule.Field(&f.Sort, rule.In("asc", "desc")), rule.Field(&f.Page, rule.Min(1)))
}

func (f mcpFilters) query() url.Values {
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
	return query
}

func mcpQuery(r *web.Request) (mcpFilters, error) {
	f := mcpFilters{Lifecycle: "active", Sort: "asc", Page: 1}
	err := r.QueryInto(&f)
	return f, err
}

func (f mcpFilters) location(path string) string {
	query := f.query()
	if f.Page > 1 {
		query.Set("page", strconv.Itoa(f.Page))
	}
	return (&url.URL{Path: path, RawQuery: query.Encode()}).String()
}

func mcpConnectionPath(id string) string {
	return mcpPath + "/connections/" + url.PathEscape(id)
}

// Candidate checks can spend ten seconds in discovery plus cleanup in Core.
func (b backend) mcpMutationClient(r *web.Request) (*coreapi.Client, *web.Response) {
	const timeout = 20 * time.Second
	client := *b.http
	client.Timeout = timeout
	b.http = &client
	return b.authenticatedFor(r, timeout)
}

func (b backend) mcpRoutes(router *routing.Router) {
	b.mcpAuthorizationRoutes(router)
	router.Get("/mcp", b.mcpList)
	router.Get("/mcp/new", b.mcpList)
	router.Post("/mcp/connections", b.mcpWrite)
	router.Get("/mcp/connections/{id}", b.mcpDetail)
	router.Post("/mcp/connections/{id}", b.mcpWrite)
	router.Post("/mcp/connections/{id}/selection", b.mcpSelect)
	router.Post("/mcp/connections/{id}/delete", b.mcpDelete)
	router.Post("/mcp/connections/{id}/diagnostic", b.mcpDiagnose)
}

func (b backend) mcpList(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	f, err := mcpQuery(r)
	if err != nil {
		return web.Fail(err)
	}
	const size = 10
	res, err := client.ListMCPConnections(r, coreapi.ListMCPConnectionsParams{
		Lifecycle: coreapi.NewOptListMCPConnectionsLifecycle(coreapi.ListMCPConnectionsLifecycle(f.Lifecycle)),
		Q:         coreapi.NewOptString(f.Search), Sort: coreapi.NewOptListMCPConnectionsSort(coreapi.ListMCPConnectionsSort(f.Sort)),
		Page: coreapi.NewOptInt(f.Page), PerPage: coreapi.NewOptInt(size),
	})
	if page, ok := res.(*coreapi.MCPConnectionPage); ok && err == nil {
		if r.URL.Path == mcpPath+"/new" {
			return inertia.Render("MCPConnection", inertia.Props{"providerChoices": page.Providers, "list": f.location(mcpPath),
				"formPath": f.location(mcpPath + "/connections"), "authorizationEnabled": page.AuthorizationEnabled, "csrf": r.Session().Token(), "probeMessage": sessionString(r, "mcpProbe")})
		}
		pager := pagination.New(page.Items, page.Total, pagination.Page{
			URL: &url.URL{Path: mcpPath}, Number: f.Page, Size: size,
		}).Appends(f.query())
		query := f.query()
		if f.Page > 1 {
			query.Set("page", strconv.Itoa(f.Page))
		}
		return inertia.Render("MCP", inertia.Props{
			"rows": page.Items, "total": page.Total, "filters": f, "query": query.Encode(),
			"newPath": f.location(mcpPath + "/new"), "previous": pager.PreviousPageURL(), "next": pager.NextPageURL(),
		})
	}
	return mcpFailure(r, "", res, err)
}

func (b backend) mcpDetail(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	f, err := mcpQuery(r)
	if err != nil {
		return web.Fail(err)
	}
	id := r.PathValue("id")
	if sessionString(r, "mcpCommitted") == id {
		return inertia.Render("MCPRecovery", inertia.Props{"savedPath": f.location(mcpConnectionPath(id)), "list": f.location(mcpPath)})
	}
	res, err := client.GetMCPConnection(r, coreapi.GetMCPConnectionParams{ID: id})
	if editor, ok := res.(*coreapi.MCPConnectionEditor); ok && err == nil {
		path := mcpConnectionPath(id)
		return inertia.Render("MCPConnection", inertia.Props{"connection": editor, "providerChoices": editor.ProviderChoices,
			"list": f.location(mcpPath), "formPath": f.location(path), "csrf": r.Session().Token(), "selectPath": f.location(path + "/selection"),
			"deletePath": f.location(path + "/delete"), "diagnosticPath": f.location(path + "/diagnostic"),
			"probeMessage": sessionString(r, "mcpProbe")})
	}
	return mcpFailure(r, "", res, err)
}

func (b backend) mcpWrite(r *web.Request) *web.Response {
	client, fail := b.mcpMutationClient(r)
	if fail != nil {
		return fail
	}
	f, err := mcpQuery(r)
	if err != nil {
		return web.Fail(err)
	}
	id := r.PathValue("id")
	path := mcpPath + "/new"
	if id != "" {
		path = mcpConnectionPath(id)
	}
	location := f.location(path)
	var input coreapi.MCPConnectionForm
	if err := r.BindInto(&input); err != nil {
		return web.Redirect(location).WithError("mcp", "Review the transport, targets and value operations.")
	}
	probe := r.URL.Query().Get("probe") == "1"
	var result any
	if id == "" {
		result, err = client.CreateMCPConnection(r, &input, coreapi.CreateMCPConnectionParams{Probe: coreapi.NewOptBool(probe)})
	} else {
		result, err = client.UpdateMCPConnection(r, &input, coreapi.UpdateMCPConnectionParams{ID: id, Probe: coreapi.NewOptBool(probe)})
	}
	if completed, ok := result.(*coreapi.MCPConnectionResult); ok && err == nil {
		if probe {
			return web.Redirect(location).With("mcpProbe", fmt.Sprintf("Candidate probe found %d tools. The candidate is still a draft.", completed.ToolCount))
		}
		return web.Redirect(f.location(mcpConnectionPath(completed.ID)))
	}
	if committed, ok := result.(*coreapi.MCPConnectionCommitted); ok && err == nil {
		return mcpSavedConnection(f, committed.ID)
	}
	return mcpFailure(r, location, result, err)
}

func mcpSavedConnection(f mcpFilters, id string) *web.Response {
	return web.Redirect(f.location(mcpConnectionPath(id))).With("mcpCommitted", id)
}

func (b backend) mcpSelect(r *web.Request) *web.Response {
	return b.mcpChange(r, false)
}

func (b backend) mcpDelete(r *web.Request) *web.Response {
	return b.mcpChange(r, true)
}

func (b backend) mcpChange(r *web.Request, remove bool) *web.Response {
	client, fail := b.mcpMutationClient(r)
	if fail != nil {
		return fail
	}
	f, err := mcpQuery(r)
	if err != nil {
		return web.Fail(err)
	}
	id := r.PathValue("id")
	location := f.location(mcpConnectionPath(id))
	var input coreapi.MCPConnectionChange
	if err := r.BindInto(&input); err != nil {
		return web.Redirect(location).WithError("mcp", "Confirm the connection change.")
	}
	if remove {
		res, err := client.DeleteMCPConnection(r, &input, coreapi.DeleteMCPConnectionParams{ID: id})
		if committed, ok := res.(*coreapi.MCPConnectionCommitted); ok && err == nil {
			return mcpSavedConnection(f, committed.ID)
		}
		if _, ok := res.(*coreapi.DeleteMCPConnectionNoContent); ok && err == nil {
			return web.Redirect(f.location(mcpPath))
		}
		return mcpFailure(r, location, res, err)
	}
	res, err := client.SelectMCPConnection(r, &input, coreapi.SelectMCPConnectionParams{ID: id})
	if committed, ok := res.(*coreapi.MCPConnectionCommitted); ok && err == nil {
		return mcpSavedConnection(f, committed.ID)
	}
	if _, ok := res.(*coreapi.SelectMCPConnectionNoContent); ok && err == nil {
		return web.Redirect(location)
	}
	return mcpFailure(r, location, res, err)
}

func (b backend) mcpDiagnose(r *web.Request) *web.Response {
	client, fail := b.mcpMutationClient(r)
	if fail != nil {
		return fail
	}
	f, err := mcpQuery(r)
	if err != nil {
		return web.Fail(err)
	}
	id := r.PathValue("id")
	location := f.location(mcpConnectionPath(id))
	res, err := client.DiagnoseMCPConnection(r, coreapi.DiagnoseMCPConnectionParams{ID: id})
	if _, ok := res.(*coreapi.MCPDiagnostic); ok && err == nil {
		return web.Redirect(location)
	}
	return mcpFailure(r, location, res, err)
}

func mcpFailure(r *web.Request, location string, result any, err error) *web.Response {
	if err != nil {
		if location != "" {
			return web.Redirect(location).WithError("mcp", "The operation could not be confirmed. Check the saved connection before retrying.")
		}
		return web.Abort(http.StatusServiceUnavailable)
	}
	switch result.(type) {
	case *coreapi.ListMCPConnectionsUnauthorized, *coreapi.GetMCPConnectionUnauthorized, *coreapi.CreateMCPConnectionUnauthorized,
		*coreapi.UpdateMCPConnectionUnauthorized, *coreapi.SelectMCPConnectionUnauthorized, *coreapi.DeleteMCPConnectionUnauthorized,
		*coreapi.DiagnoseMCPConnectionUnauthorized:
		return unauthorized(r)
	case *coreapi.ListMCPConnectionsForbidden, *coreapi.GetMCPConnectionForbidden, *coreapi.CreateMCPConnectionForbidden,
		*coreapi.UpdateMCPConnectionForbidden, *coreapi.SelectMCPConnectionForbidden, *coreapi.DeleteMCPConnectionForbidden,
		*coreapi.DiagnoseMCPConnectionForbidden:
		return web.Abort(http.StatusForbidden)
	case *coreapi.ListMCPConnectionsNotFound, *coreapi.GetMCPConnectionNotFound, *coreapi.UpdateMCPConnectionNotFound,
		*coreapi.SelectMCPConnectionNotFound, *coreapi.DeleteMCPConnectionNotFound, *coreapi.DiagnoseMCPConnectionNotFound:
		return web.Abort(http.StatusNotFound)
	case *coreapi.ListMCPConnectionsBadRequest, *coreapi.GetMCPConnectionBadRequest:
		return web.Abort(http.StatusBadRequest)
	case *coreapi.CreateMCPConnectionBadRequest, *coreapi.UpdateMCPConnectionBadRequest, *coreapi.DiagnoseMCPConnectionBadRequest:
		return web.Redirect(location).WithError("mcp", "Review the transport, targets and value operations. Enter replacement values again.")
	case *coreapi.SelectMCPConnectionBadRequest, *coreapi.DeleteMCPConnectionBadRequest:
		return web.Redirect(location).WithError("mcp", "Confirm the connection change.")
	case *coreapi.CreateMCPConnectionConflict:
		return web.Redirect(location).WithError("mcp", "The server ID is already in use.")
	case *coreapi.UpdateMCPConnectionConflict, *coreapi.SelectMCPConnectionConflict, *coreapi.DeleteMCPConnectionConflict,
		*coreapi.DiagnoseMCPConnectionConflict:
		return web.Redirect(location).WithError("conflict", "The connection changed. Reopen it before trying again.")
	case *coreapi.CreateMCPConnectionUnprocessableEntity, *coreapi.UpdateMCPConnectionUnprocessableEntity,
		*coreapi.SelectMCPConnectionUnprocessableEntity, *coreapi.DiagnoseMCPConnectionUnprocessableEntity:
		return web.Redirect(location).WithError("mcp", "Worker authorization is required before this operation can complete.")
	default:
		if location != "" {
			return web.Redirect(location).WithError("mcp", "The operation could not be completed. Check the saved connection before retrying.")
		}
		return web.Abort(http.StatusServiceUnavailable)
	}
}
