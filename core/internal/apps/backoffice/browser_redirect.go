package backoffice

import (
	"net/http"
	"net/url"
	"path"
	"strings"

	"github.com/baldaworks/balda/core/internal/apps/backoffice/security"
	"github.com/baldaworks/balda/core/internal/apps/balda/mcpcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
)

// oauthCallback owns the shared callback and the browser compatibility mount.
type oauthCallback struct {
	basePath       string
	store          usercmd.ServiceAccountStore
	security       *security.Service
	authorizations MCPAuthorizations
	handoffs       *mcpBrowserHandoffs
}

const mcpOAuthCallbackPath = "/mcp/oauth/callback"

func (a *oauthCallback) handler() http.Handler {
	mux := http.NewServeMux()
	callback := a.basePath + mcpOAuthCallbackPath
	mux.HandleFunc("POST "+callback, a.launch)
	mux.HandleFunc("POST "+callback+"/{issuer_digest}", a.launch)
	mux.HandleFunc("GET "+callback, a.complete)
	mux.HandleFunc("GET "+callback+"/{issuer_digest}", a.complete)
	mux.Handle("GET "+a.basePath+"/healthz", http.StripPrefix(a.basePath, healthHandler()))
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		suffix, found := strings.CutPrefix(r.URL.Path, a.basePath)
		if !found || (suffix != "" && !strings.HasPrefix(suffix, "/")) {
			http.NotFound(w, r)
			return
		}
		relative := path.Clean("/" + suffix)
		if relative == "/webhooks" || strings.HasPrefix(relative, "/webhooks/") {
			relative = "/settings" + relative
		}
		target := url.URL{Path: relative, RawQuery: r.URL.RawQuery}
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, target.String(), http.StatusFound)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		// Handle malformed callback paths before ServeMux redirects with their query.
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			if !a.isCallbackPath(r.URL.EscapedPath()) && (withinCallback(r.URL.Path, callback) || withinCallback(path.Clean(r.URL.Path), callback)) {
				a.complete(w, r)
				return
			}
		}
		mux.ServeHTTP(w, r)
	})
}

func withinCallback(candidate, callback string) bool {
	return candidate == callback || strings.HasPrefix(candidate, callback+"/")
}

func (a *oauthCallback) isCallbackPath(value string) bool {
	base := a.basePath + mcpOAuthCallbackPath
	if value == base {
		return true
	}
	digest, ok := strings.CutPrefix(value, base+"/")
	return ok && len(digest) == 64 && strings.Trim(digest, "0123456789abcdef") == ""
}

func (a *oauthCallback) complete(w http.ResponseWriter, r *http.Request) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if r.Method != http.MethodGet || !a.isCallbackPath(r.URL.EscapedPath()) || len(r.URL.RawQuery) > 16<<10 || r.Header.Get("HX-Request") != "" || r.Header.Get("HX-History-Restore-Request") != "" {
		err = mcpcmd.ErrInvalid
	}
	for _, key := range []string{"state", "code", "iss", "error"} {
		if len(query[key]) > 1 {
			err = mcpcmd.ErrInvalid
		}
	}
	if a.serveMCPBrowserHandoff(w, r, query, err) {
		return
	}
	http.Redirect(w, r, "/mcp/oauth/return?result="+mcpOAuthEnded, http.StatusSeeOther)
}
