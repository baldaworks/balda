package backoffice

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"github.com/baldaworks/balda/internal/apps/backoffice/security"
	"github.com/baldaworks/balda/internal/apps/balda/mcpcmd"
	"github.com/baldaworks/balda/internal/apps/balda/usercmd"
)

const mcpHandoffCookie = "balda_v2_mcp_callback"

type mcpBrowserHandoffs struct {
	mu      sync.Mutex
	entries map[[sha256.Size]byte]mcpBrowserHandoff
}

type mcpBrowserHandoff struct {
	connectionID         string
	access               string
	serviceAccountDigest string
	ticketDigest         [sha256.Size]byte
	expiresAt            time.Time
	cookiePath           string
	secure               bool
}

func (s *mcpBrowserHandoffs) begin(started mcpcmd.BrowserAuthorization, principal mcpPrincipal) (*coreapi.MCPAuthorizationStarted, error) {
	authorization, err := url.Parse(started.AuthorizationURL)
	if err != nil || !mcpBrowserURL(authorization) {
		return nil, mcpcmd.ErrInvalid
	}
	query := authorization.Query()
	callback, err := url.Parse(query.Get("redirect_uri"))
	state := query.Get("state")
	if err != nil || !mcpBrowserURL(callback) || callback.Path == "" || len(query["state"]) != 1 || state == "" {
		return nil, mcpcmd.ErrInvalid
	}
	now := time.Now()
	expires := started.ExpiresAt
	digestServiceAccount := principal.Principal.ServiceAccountDigest
	if digestServiceAccount == "" && principal.Principal.AccessExpiresAt.Before(expires) {
		expires = principal.Principal.AccessExpiresAt
	}
	if !expires.After(now) || (principal.AccessToken == "" && digestServiceAccount == "") {
		return nil, mcpcmd.ErrForbidden
	}
	digest := sha256.Sum256([]byte(state))
	ticket := hex.EncodeToString(digest[:]) + "." + rand.Text()
	handoff := mcpBrowserHandoff{connectionID: started.ConnectionID, access: principal.AccessToken, serviceAccountDigest: digestServiceAccount,
		ticketDigest: sha256.Sum256([]byte(ticket)), expiresAt: expires, cookiePath: callback.EscapedPath(), secure: callback.Scheme == "https"}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.entries == nil {
		s.entries = make(map[[sha256.Size]byte]mcpBrowserHandoff)
	}
	for id, entry := range s.entries {
		if !entry.expiresAt.After(now) {
			delete(s.entries, id)
		}
	}
	s.entries[digest] = handoff
	result := &coreapi.MCPAuthorizationStarted{ID: started.ID, ConnectionID: started.ConnectionID, ExpiresAt: expires}
	result.Browser.SetTo(coreapi.MCPBrowserStart{AuthorizationURL: started.AuthorizationURL,
		CallbackPath: handoff.cookiePath, CallbackSecure: handoff.secure, CallbackTicket: ticket})
	return result, nil
}

func mcpBrowserURL(target *url.URL) bool {
	return target != nil && (target.Scheme == "https" || target.Scheme == "http") && target.Hostname() != "" && target.User == nil
}

func (e mcpBrowserHandoff) authenticated() bool {
	return e.access != "" || e.serviceAccountDigest != ""
}

func (e *mcpBrowserHandoff) clearCredentials() {
	e.access = ""
	e.serviceAccountDigest = ""
}

func (s *mcpBrowserHandoffs) take(state, ticket string, valid bool) (mcpBrowserHandoff, bool) {
	digest := sha256.Sum256([]byte(state))
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, found := s.entries[digest]
	if !found {
		// On restart or expiry, an old ticket can still identify its own
		// return surface. It carries no reusable Core credential.
		return mcpBrowserHandoff{}, strings.HasPrefix(ticket, hex.EncodeToString(digest[:])+".")
	}
	ticketDigest := sha256.Sum256([]byte(ticket))
	if !valid || !entry.expiresAt.After(time.Now()) || subtle.ConstantTimeCompare(ticketDigest[:], entry.ticketDigest[:]) != 1 {
		entry.clearCredentials()
		return entry, true
	}
	consumed := entry
	consumed.clearCredentials()
	s.entries[digest] = consumed
	return entry, true
}

func (a *httpApp) serveMCPBrowserHandoff(w http.ResponseWriter, r *http.Request, query url.Values, parseErr error) bool {
	if a.mcpBrowserHandoffs == nil || len(query["state"]) != 1 || query.Get("state") == "" {
		return false
	}
	var ticket string
	if cookie, err := r.Cookie(mcpHandoffCookie); err == nil {
		ticket = cookie.Value
	}
	valid := parseErr == nil && (query.Get("code") != "" || query.Get("error") != "")
	entry, matched := a.mcpBrowserHandoffs.take(query.Get("state"), ticket, valid)
	if !matched {
		return false
	}

	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if entry.cookiePath != "" && entry.authenticated() {
		http.SetCookie(w, &http.Cookie{Name: mcpHandoffCookie, Path: entry.cookiePath, MaxAge: -1,
			HttpOnly: true, Secure: entry.secure, SameSite: http.SameSiteLaxMode})
	}
	result := mcpOAuthEnded
	switch {
	case !valid:
		result = mcpOAuthInvalid
	case entry.authenticated():
		if p, err := a.validateMCPBrowserHandoff(r.Context(), entry); err != nil || p.Assurance != usercmd.SessionAssuranceNormal || p.User.Role != usercmd.RoleAdministrator {
			result = mcpOAuthForbidden
		} else if a.mcpAuthorizations != nil {
			item, err := a.mcpAuthorizations.CompleteBrowser(r.Context(), mcpcmd.BrowserCallback{
				State: query.Get("state"), Code: query.Get("code"), Issuer: query.Get("iss"), IssuerPresent: query.Has("iss"),
				CallbackPath: r.URL.EscapedPath(), Denied: query.Get("error") != "", Authority: mcpAuthority(p),
			})
			result = mcpCallbackOutcome(item, err)
		}
	}
	values := url.Values{"result": {result}}
	if entry.connectionID != "" {
		values.Set("connection", entry.connectionID)
	}
	http.Redirect(w, r, "/v2/mcp/oauth/return?"+values.Encode(), http.StatusSeeOther)
	return true
}

func (a *httpApp) validateMCPBrowserHandoff(ctx context.Context, e mcpBrowserHandoff) (security.Principal, error) {
	if e.serviceAccountDigest != "" {
		return lookupServiceAccount(ctx, a.accounts, e.serviceAccountDigest)
	}
	return a.security.ValidateAccess(ctx, e.access)
}
