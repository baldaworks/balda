package backoffice

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"net/http"
	"net/url"
	"sync"
	"time"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"github.com/baldaworks/balda/core/internal/apps/backoffice/security"
	"github.com/baldaworks/balda/core/internal/apps/balda/mcpcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
)

// An administrator may delegate one worker authorization to another browser.
// Only the server knows the initiating authority. Opening an invitation never
// creates a Backoffice session or reveals any administrator credentials.
type mcpBrowserHandoffs struct {
	mu      sync.Mutex
	entries map[[sha256.Size]byte]*mcpBrowserHandoff
}

type mcpBrowserHandoff struct {
	progress         coreapi.MCPDeviceStatus
	owner            mcpcmd.Authority
	access           string
	callbackPath     string
	launchDigest     [sha256.Size]byte
	authorizationURL string
	consumed         bool
}

func (s *mcpBrowserHandoffs) begin(started mcpcmd.BrowserAuthorization, principal mcpPrincipal) (*coreapi.MCPAuthorizationStarted, error) {
	authorization, err := url.Parse(started.AuthorizationURL)
	if err != nil || !mcpBrowserURL(authorization) {
		return nil, mcpcmd.ErrInvalid
	}
	query := authorization.Query()
	callback, err := url.Parse(query.Get("redirect_uri"))
	state := query.Get("state")
	if err != nil || !mcpBrowserURL(callback) || callback.Path == "" || callback.RawQuery != "" || callback.Fragment != "" || len(query["redirect_uri"]) != 1 || len(query["state"]) != 1 || state == "" || started.ID == "" || started.ConnectionID == "" {
		return nil, mcpcmd.ErrInvalid
	}
	expires := started.ExpiresAt
	owner := mcpAuthority(principal.Principal)
	if owner.ServiceAccountDigest == "" && principal.Principal.AccessExpiresAt.Before(expires) {
		expires = principal.Principal.AccessExpiresAt
	}
	if !expires.After(time.Now()) || (principal.AccessToken == "" && owner.ServiceAccountDigest == "") {
		return nil, mcpcmd.ErrForbidden
	}

	// Keep the invitation out of URL queries, HTTP logs and link previews.
	ticket := rand.Text()
	digest := sha256.Sum256([]byte(state))
	handoff := &mcpBrowserHandoff{
		progress: coreapi.MCPDeviceStatus{ID: started.ID, ConnectionID: started.ConnectionID, ExpiresAt: expires, Status: coreapi.MCPDeviceStatusStatusPending},
		owner:    owner, access: principal.AccessToken, callbackPath: callback.EscapedPath(),
		launchDigest: sha256.Sum256([]byte(ticket)), authorizationURL: started.AuthorizationURL,
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.entries == nil {
		s.entries = make(map[[sha256.Size]byte]*mcpBrowserHandoff)
	}
	s.entries[digest] = handoff
	time.AfterFunc(time.Until(expires), func() { s.expire(digest) })
	callback.RawQuery = "launch"
	callback.Fragment = ticket
	result := &coreapi.MCPAuthorizationStarted{ID: started.ID, ConnectionID: started.ConnectionID, ExpiresAt: expires}
	result.Browser.SetTo(coreapi.MCPBrowserStart{AuthorizationURL: callback.String()})
	return result, nil
}

// Let a slow poll see the outcome if authorization finished just before
// the deadline. Never extend the lifetime of the invitation or credentials.
func (s *mcpBrowserHandoffs) expire(key [sha256.Size]byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry := s.entries[key]
	if entry == nil || entry.progress.ExpiresAt.After(time.Now()) {
		return
	}
	if !entry.consumed {
		delete(s.entries, key)
		return
	}
	time.AfterFunc(time.Minute, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.entries[key] == entry {
			delete(s.entries, key)
		}
	})
}

func mcpBrowserURL(target *url.URL) bool {
	return target != nil && (target.Scheme == "https" || target.Scheme == "http") && target.Hostname() != "" && target.User == nil
}

func (s *mcpBrowserHandoffs) launch(ticket, path string) string {
	digest := sha256.Sum256([]byte(ticket))
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range s.entries {
		if e.launchDigest == digest && e.callbackPath == path && e.progress.ExpiresAt.After(time.Now()) {
			location := e.authorizationURL
			e.authorizationURL = ""
			return location
		}
	}
	return ""
}

func (s *mcpBrowserHandoffs) take(state, path string) (mcpBrowserHandoff, bool) {
	digest := sha256.Sum256([]byte(state))
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.entries[digest]
	if e == nil || e.consumed || e.authorizationURL != "" || e.callbackPath != path || !e.progress.ExpiresAt.After(time.Now()) {
		return mcpBrowserHandoff{}, false
	}
	e.consumed = true
	entry := *e
	e.access = ""
	return entry, true
}

func (s *mcpBrowserHandoffs) finish(state, result string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.entries[sha256.Sum256([]byte(state))]
	if e == nil {
		return
	}
	switch result {
	case mcpOAuthAuthorizedPending:
		e.progress.Status = coreapi.MCPDeviceStatusStatusAuthorized
	case mcpOAuthDenied, mcpOAuthForbidden:
		e.progress.Status = coreapi.MCPDeviceStatusStatusDenied
	case mcpOAuthEnded:
		e.progress.Status = coreapi.MCPDeviceStatusStatusExpired
	default:
		e.progress.Status = coreapi.MCPDeviceStatusStatusFailed
	}
}

func (s *mcpBrowserHandoffs) status(id string, actor mcpcmd.Authority) (*coreapi.MCPDeviceStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range s.entries {
		if e.progress.ID != id {
			continue
		}
		if actor.SessionID != e.owner.SessionID || actor.UserID != e.owner.UserID || actor.ServiceAccountDigest != e.owner.ServiceAccountDigest {
			return nil, mcpcmd.ErrForbidden
		}
		result := e.progress
		if result.Status == coreapi.MCPDeviceStatusStatusPending && !result.ExpiresAt.After(time.Now()) {
			result.Status = coreapi.MCPDeviceStatusStatusExpired
		}
		return &result, nil
	}
	return nil, nil
}

func (s *mcpBrowserHandoffs) forget(attempt, connection string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for key, e := range s.entries {
		if (attempt != "" && e.progress.ID == attempt) || (connection != "" && e.progress.ConnectionID == connection) {
			delete(s.entries, key)
		}
	}
}

func (a *oauthCallback) serveMCPBrowserHandoff(w http.ResponseWriter, r *http.Request, query url.Values, parseErr error) bool {
	if a.handoffs == nil {
		return false
	}
	if parseErr == nil && r.URL.RawQuery == "launch" {
		serveMCPLaunch(w)
		return true
	}
	state := query.Get("state")
	if parseErr != nil || state == "" || len(query["state"]) != 1 || query.Has("code") == query.Has("error") || (query.Get("code") == "" && query.Get("error") == "") {
		return false
	}
	entry, matched := a.handoffs.take(state, r.URL.EscapedPath())
	if !matched {
		return false
	}
	result := mcpOAuthForbidden
	if p, err := a.validateMCPBrowserHandoff(r.Context(), entry); err == nil && p.Assurance == usercmd.SessionAssuranceNormal && p.User.Role == usercmd.RoleAdministrator && a.authorizations != nil {
		item, err := a.authorizations.CompleteBrowser(r.Context(), mcpcmd.BrowserCallback{
			State: state, Code: query.Get("code"), Issuer: query.Get("iss"), IssuerPresent: query.Has("iss"),
			CallbackPath: r.URL.EscapedPath(), Denied: query.Has("error"), Authority: mcpAuthority(p),
		})
		result = mcpCallbackOutcome(item, err)
	}
	a.handoffs.finish(state, result)
	http.Redirect(w, r, "/mcp/oauth/return?result="+result, http.StatusSeeOther)
	return true
}

func (a *oauthCallback) validateMCPBrowserHandoff(ctx context.Context, e mcpBrowserHandoff) (security.Principal, error) {
	if e.owner.ServiceAccountDigest != "" {
		return lookupServiceAccount(ctx, a.store, e.owner.ServiceAccountDigest)
	}
	return a.security.ValidateAccess(ctx, e.access)
}

// The public landing page exchanges a URL fragment for one redirect on an
// explicit click. A preview GET cannot spend the link or grant access.
func serveMCPLaunch(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'")
	_, _ = w.Write([]byte(`<!doctype html><html lang="en"><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1"><title>Connect an MCP account · Balda</title>
<style>body{font:1rem/1.5 system-ui;color:#102949;background:#faf8f5}main{max-width:30rem;margin:10vh auto;padding:2rem;background:white;border:1px solid #ccd7e4;border-radius:1rem}button{background:#164fc6;color:white;border:none;border-radius:.5rem;padding:.7rem 1rem;font:inherit;cursor:pointer}</style>
<main><h1>Connect an MCP account</h1><p>Continuing will let this Balda installation use the account you authorize. Only continue if you trust the person who sent the link.</p>
<form method="post"><input type="hidden" name="ticket"><button disabled>Continue to authorization</button></form>
<noscript>Enable JavaScript to open this link.</noscript></main>
<script>const ticket=location.hash.slice(1);history.replaceState(null,"",location.pathname+location.search);
if(ticket){document.querySelector("input").value=ticket;document.querySelector("button").disabled=false}
else{document.querySelector("p").textContent="Open the full authorization link from the administrator."}</script></html>`))
}

func (a *oauthCallback) launch(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1024)
	if a.handoffs != nil && r.URL.RawQuery == "launch" && a.isCallbackPath(r.URL.EscapedPath()) && r.ParseForm() == nil && len(r.PostForm["ticket"]) == 1 {
		if location := a.handoffs.launch(r.PostForm.Get("ticket"), r.URL.EscapedPath()); location != "" {
			http.Redirect(w, r, location, http.StatusSeeOther)
			return
		}
	}
	http.Redirect(w, r, "/mcp/oauth/return?result="+mcpOAuthEnded, http.StatusSeeOther)
}
