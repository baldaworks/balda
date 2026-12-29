package routes

import (
	"context"
	"net/http"
	"net/url"
	"time"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"go.laravel.com/config"
	"go.laravel.com/inertia"
	"go.laravel.com/web"
)

func (b backend) setupStatus(ctx context.Context) coreapi.SetupStatusState {
	client, err := b.client("")
	if err != nil {
		return ""
	}
	status, err := client.GetSetupStatus(ctx)
	if ready, ok := status.(*coreapi.SetupStatus); err == nil && ok {
		return ready.State
	}
	return ""
}

func (b backend) setupPending(r *web.Request) bool {
	return b.setupStatus(r) == coreapi.SetupStatusStatePending
}

func setupPage(field, message string) *web.Response {
	return inertia.Render("Setup", inertia.Props{"field": field, "message": message}).WithHeader("Cache-Control", "no-store")
}

func (b backend) showSetup(r *web.Request) *web.Response {
	switch b.setupStatus(r) {
	case coreapi.SetupStatusStatePending:
		return setupPage("", "")
	case coreapi.SetupStatusStateReady:
		// An explicit fragment prevents browsers forwarding the setup token.
		return web.Redirect("/login#").WithHeader("Cache-Control", "no-store")
	default:
		return web.Abort(http.StatusServiceUnavailable)
	}
}

func (b backend) claimSetup(r *web.Request) *web.Response {
	origin := config.From(r).App.URL
	u, err := url.Parse(origin)
	if err != nil || r.Host != u.Host || r.Header.Get("Origin") != origin {
		return web.Abort(http.StatusForbidden)
	}
	var input struct {
		Code     string `json:"code"`
		Password string `json:"password"`
	}
	if err := r.BindInto(&input); err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	client, err := b.client("")
	if err != nil {
		return web.Abort(http.StatusServiceUnavailable)
	}
	result, err := client.ClaimSetup(r, &coreapi.SetupClaim{Code: input.Code, Password: input.Password})
	if err != nil {
		// A lost response may mean the account was already created.
		if b.setupStatus(r) == coreapi.SetupStatusStateReady {
			return web.Redirect("/login")
		}
		return setupPage("", "Could not confirm setup. Reload to check the installation before trying again.")
	}
	switch result.(type) {
	case *coreapi.ClaimSetupForbidden:
		return setupPage("code", "This setup code is invalid or expired. Generate a new code and try again.")
	case *coreapi.ClaimSetupUnprocessableEntity:
		return setupPage("password", "Use a password between 12 and 72 bytes.")
	case *coreapi.ClaimSetupTooManyRequests:
		return setupPage("", "Too many attempts. Wait before trying again.")
	case *coreapi.ClaimSetupConflict:
		return web.Redirect("/login")
	case *coreapi.ClaimSetupCreated:
		// The bootstrap listener closes before the regular Core API starts.
		// Retry only the status check. Never replay a claim or credentials.
		ctx, cancel := context.WithTimeout(r, 8*time.Second)
		defer cancel()
		for b.setupStatus(ctx) != coreapi.SetupStatusStateReady {
			select {
			case <-ctx.Done():
				return web.Redirect("/login")
			case <-time.After(250 * time.Millisecond):
			}
		}
		response := b.passwordLogin(r, "superuser", input.Password)
		if response.Status >= http.StatusInternalServerError {
			return web.Redirect("/login")
		}
		return response.WithHeader("Cache-Control", "no-store")
	default:
		return setupPage("", "Core is temporarily unavailable. Reload this page before trying again.")
	}
}
