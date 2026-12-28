package routes

import (
	"net/http"
	"net/url"
	"strconv"
	"time"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"go.laravel.com/inertia"
	"go.laravel.com/pagination"
	"go.laravel.com/routing"
	"go.laravel.com/web"
)

const sshPath = "/ssh-connections"

func (b backend) sshRoutes(router *routing.Router) {
	router.Get(sshPath, b.sshIndex)
	router.Get(sshPath+"/{id}", b.sshDetail)
	router.Post(sshPath, b.sshCreate)
	router.Post(sshPath+"/{id}", b.sshUpdate)
	router.Post(sshPath+"/{id}/check", b.sshCheck)
	router.Post(sshPath+"/{id}/delete", b.sshDelete)
}

type sshOption struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func sshOptions(r *web.Request, c *coreapi.Client) ([]sshOption, *web.Response) {
	out := []sshOption{}
	for page := 1; ; page++ {
		res, err := c.ListSSHConnections(r, coreapi.ListSSHConnectionsParams{Page: coreapi.NewOptInt(page), PerPage: coreapi.NewOptInt(100)})
		p, ok := res.(*coreapi.SSHConnectionPage)
		if err != nil || !ok {
			return nil, sshFailure(r, "", res, err)
		}
		for _, row := range p.Items {
			out = append(out, sshOption{ID: row.ID, Name: row.Name})
		}
		if len(out) >= p.Total || len(p.Items) == 0 {
			return out, nil
		}
	}
}

type sshFilters struct {
	Q    string `json:"q"`
	Page int    `json:"page"`
	Sort string `json:"sort"`
}

func (f sshFilters) query() string {
	q := url.Values{}
	if f.Q != "" {
		q.Set("q", f.Q)
	}
	if f.Sort == "desc" {
		q.Set("sort", "desc")
	}
	if f.Page > 1 {
		q.Set("page", strconv.Itoa(f.Page))
	}
	if len(q) == 0 {
		return ""
	}
	return "?" + q.Encode()
}

func sshQuery(r *web.Request) string {
	var f sshFilters
	if r.QueryInto(&f) != nil {
		return ""
	}
	return f.query()
}

func (b backend) sshIndex(r *web.Request) *web.Response {
	c, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	f := sshFilters{Page: 1, Sort: "asc"}
	if err := r.QueryInto(&f); err != nil {
		return web.Fail(err)
	}
	const size = 10
	res, err := c.ListSSHConnections(r, coreapi.ListSSHConnectionsParams{Q: coreapi.NewOptString(f.Q), Sort: coreapi.NewOptListSSHConnectionsSort(coreapi.ListSSHConnectionsSort(f.Sort)), Page: coreapi.NewOptInt(f.Page), PerPage: coreapi.NewOptInt(size)})
	p, ok := res.(*coreapi.SSHConnectionPage)
	if err != nil || !ok {
		return sshFailure(r, "", res, err)
	}
	if f.Page > 1 && len(p.Items) == 0 {
		f.Page = max(1, (p.Total+size-1)/size)
		return web.Redirect(sshPath + f.query())
	}
	list := sshPath + f.query()
	if r.URL.Query().Get("new") == "1" {
		return inertia.Render("SSHConnection", inertia.Props{"list": list})
	}
	pager := pagination.New(p.Items, p.Total, pagination.Page{URL: &url.URL{Path: sshPath}, Number: f.Page, Size: size}).Appends(url.Values{"q": {f.Q}, "sort": {f.Sort}})
	return inertia.Render("SSHConnections", inertia.Props{"list": list, "rows": p.Items, "filters": f, "total": p.Total, "previous": pager.PreviousPageURL(), "next": pager.NextPageURL()})
}

func (b backend) sshDetail(r *web.Request) *web.Response {
	c, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	res, err := c.GetSSHConnection(r, coreapi.GetSSHConnectionParams{ID: r.PathValue("id")})
	if row, ok := res.(*coreapi.SSHConnection); ok && err == nil {
		return inertia.Render("SSHConnection", inertia.Props{"connection": row, "list": sshPath + sshQuery(r)})
	}
	return sshFailure(r, "", res, err)
}

func (b backend) sshCreate(r *web.Request) *web.Response {
	c, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	q := sshQuery(r)
	location := sshPath + "?new=1"
	if q != "" {
		location += "&" + q[1:]
	}
	var input coreapi.SSHConnectionCreate
	if r.BindInto(&input) != nil {
		return web.Redirect(location).WithError("ssh", "Review the endpoint and credentials.")
	}
	res, err := c.CreateSSHConnection(r, &input)
	if row, ok := res.(*coreapi.SSHConnectionWriteResult); ok && err == nil {
		return web.Redirect(sshPath + "/" + url.PathEscape(row.ID) + q)
	}
	return sshFailure(r, location, res, err)
}

func sshLocation(r *web.Request) string {
	return sshPath + "/" + url.PathEscape(r.PathValue("id")) + sshQuery(r)
}

func (b backend) sshUpdate(r *web.Request) *web.Response {
	c, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	var in struct {
		Name       string `json:"name"`
		PrivateKey string `json:"private_key"`
		Version    string `json:"expected_version"`
	}
	location := sshLocation(r)
	if r.BindInto(&in) != nil {
		return web.Redirect(location).WithError("ssh", "Review the connection details.")
	}
	req := &coreapi.SSHConnectionUpdate{Name: in.Name, ExpectedVersion: in.Version}
	if in.PrivateKey != "" {
		req.PrivateKey.SetTo(in.PrivateKey)
	}
	res, err := c.UpdateSSHConnection(r, req, coreapi.UpdateSSHConnectionParams{ID: r.PathValue("id")})
	if _, ok := res.(*coreapi.SSHConnectionWriteResult); ok && err == nil {
		return web.Redirect(location)
	}
	return sshFailure(r, location, res, err)
}

func (b backend) sshCheck(r *web.Request) *web.Response {
	c, fail := b.authenticatedWithTimeout(r, 15*time.Second)
	if fail != nil {
		return fail
	}
	var req coreapi.SSHConnectionCheck
	if r.BindInto(&req) != nil {
		return web.Abort(http.StatusBadRequest)
	}
	res, err := c.CheckSSHConnection(r, &req, coreapi.CheckSSHConnectionParams{ID: r.PathValue("id")})
	if _, ok := res.(*coreapi.CheckSSHConnectionNoContent); ok && err == nil {
		return web.Redirect(sshLocation(r))
	}
	return sshFailure(r, sshLocation(r), res, err)
}

func (b backend) sshDelete(r *web.Request) *web.Response {
	c, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	var req coreapi.SSHConnectionDelete
	if r.BindInto(&req) != nil || !req.Confirm {
		return web.Abort(http.StatusBadRequest)
	}
	res, err := c.DeleteSSHConnection(r, &req, coreapi.DeleteSSHConnectionParams{ID: r.PathValue("id")})
	if _, ok := res.(*coreapi.DeleteSSHConnectionNoContent); ok && err == nil {
		return web.Redirect(sshPath + sshQuery(r))
	}
	return sshFailure(r, sshLocation(r), res, err)
}

func sshFailure(r *web.Request, location string, res any, err error) *web.Response {
	if err != nil {
		return web.Abort(http.StatusServiceUnavailable)
	}
	var problem coreapi.SSHConnectionProblem
	switch v := res.(type) {
	case *coreapi.ListSSHConnectionsUnauthorized, *coreapi.GetSSHConnectionUnauthorized, *coreapi.CreateSSHConnectionUnauthorized, *coreapi.UpdateSSHConnectionUnauthorized, *coreapi.DeleteSSHConnectionUnauthorized, *coreapi.CheckSSHConnectionUnauthorized:
		return unauthorized(r)
	case *coreapi.ListSSHConnectionsForbidden, *coreapi.GetSSHConnectionForbidden, *coreapi.CreateSSHConnectionForbidden, *coreapi.UpdateSSHConnectionForbidden, *coreapi.DeleteSSHConnectionForbidden, *coreapi.CheckSSHConnectionForbidden:
		return web.Abort(http.StatusForbidden)
	case *coreapi.GetSSHConnectionNotFound, *coreapi.UpdateSSHConnectionNotFound, *coreapi.DeleteSSHConnectionNotFound, *coreapi.CheckSSHConnectionNotFound:
		return web.Abort(http.StatusNotFound)
	case *coreapi.ListSSHConnectionsBadRequest, *coreapi.GetSSHConnectionBadRequest:
		return web.Abort(http.StatusBadRequest)
	case *coreapi.CreateSSHConnectionUnprocessableEntity:
		problem = coreapi.SSHConnectionProblem(*v)
	case *coreapi.UpdateSSHConnectionUnprocessableEntity:
		problem = coreapi.SSHConnectionProblem(*v)
	case *coreapi.CheckSSHConnectionBadGateway:
		problem = coreapi.SSHConnectionProblem(*v)
	case *coreapi.DeleteSSHConnectionConflict:
		problem = coreapi.SSHConnectionProblem(*v)
	case *coreapi.UpdateSSHConnectionConflict, *coreapi.CheckSSHConnectionConflict:
		problem.Code = "version_conflict"
	case *coreapi.CheckSSHConnectionGatewayTimeout:
		problem.Code = "timeout"
	case *coreapi.CheckSSHConnectionTooManyRequests:
		problem.Code = "rate_limited"
	case *coreapi.CreateSSHConnectionBadRequest, *coreapi.UpdateSSHConnectionBadRequest:
		problem.Code = "invalid"
	default:
		if location == "" {
			return web.Abort(http.StatusServiceUnavailable)
		}
	}
	message := map[coreapi.SSHConnectionProblemCode]string{
		"invalid":           "Review the connection details.",
		"version_conflict":  "The connection changed. Reload the page before trying again.",
		"host_key_mismatch": "Host key mismatch. Verify the fingerprint independently.",
		"auth_failed":       "SSH login failed. Verify the user and authorized public key.",
		"timeout":           "SSH connection timed out.",
		"rate_limited":      "Too many checks. Try again in a minute.",
		"in_use":            "The connection is in use by a provider or a live session.",
	}[problem.Code]
	if message == "" {
		message = "SSH connection unavailable. Try again later."
	}
	field := "ssh"
	switch problem.Field.Value {
	case "name", "host", "port", "user", "fingerprint", "private_key":
		field = problem.Field.Value
		message = "Check this value and try again."
	}
	return web.Redirect(location).WithError(field, message)
}
