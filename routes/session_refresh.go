package routes

import (
	"net/http"
	"net/url"
	"path"
	"strings"

	"go.laravel.com/inertia"
	"go.laravel.com/web"
)

const refreshPath = "/v2/auth/session/refresh"

func refreshReturnTo(raw string) string {
	target, err := url.ParseRequestURI(raw)
	if err != nil || target.IsAbs() || target.Host != "" || strings.Contains(target.Path, "\\") {
		return "/v2"
	}
	clean := path.Clean(target.Path)
	if escaped := target.EscapedPath(); escaped != "/v2" && !strings.HasPrefix(escaped, "/v2/") {
		return "/v2"
	}
	if (clean != "/v2" && !strings.HasPrefix(clean, "/v2/")) || clean == refreshPath {
		return "/v2"
	}
	return target.RequestURI()
}

func refreshDestination(r *web.Request) string {
	if r.URL.Path == refreshPath {
		return refreshReturnTo(r.URL.Query().Get("return_to"))
	}
	if r.Method == http.MethodGet {
		return refreshReturnTo(r.URL.RequestURI())
	}
	return "/v2"
}

func refreshPage(r *web.Request, status int, message string) *web.Response {
	action := url.URL{Path: refreshPath, RawQuery: url.Values{"return_to": {refreshDestination(r)}}.Encode()}
	return inertia.Render("SessionRefresh", inertia.Props{"action": action.String(), "message": message}).WithStatus(status).
		WithHeader("Cache-Control", "no-store")
}

func (b backend) refreshSessionPage(r *web.Request) *web.Response {
	if sessionString(r, "access") == "" {
		return web.Redirect("/v2/login")
	}
	return refreshPage(r, http.StatusOK, "")
}

func (b backend) restoreSession(r *web.Request) *web.Response {
	if _, fail := b.sessionClientFor(r, 0); fail != nil {
		return fail
	}
	return web.Redirect(refreshDestination(r))
}
