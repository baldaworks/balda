package backoffice

import (
	"net/http"
	"net/url"
	"path"
	"strings"
)

func (a *httpApp) v2RedirectHandler() http.Handler {
	mux := http.NewServeMux()
	a.registerMCPCallback(mux)
	mux.Handle("GET "+a.path("/healthz"), http.StripPrefix(a.basePath, healthHandler()))
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		suffix, found := strings.CutPrefix(r.URL.Path, a.basePath)
		if !found || (suffix != "" && !strings.HasPrefix(suffix, "/")) {
			http.NotFound(w, r)
			return
		}
		relative := strings.TrimSuffix(path.Clean("/"+suffix), "/")
		target := url.URL{Path: "/v2" + relative, RawQuery: r.URL.RawQuery}
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, target.String(), http.StatusFound)
	})
	return securityHeaders(a.mcpCallbackHandler(mux), a.basePath)
}
