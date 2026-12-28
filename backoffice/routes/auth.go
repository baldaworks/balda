package routes

import (
	"encoding/json"
	"net/http"
	"os"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"go.laravel.com/inertia"
	"go.laravel.com/middleware"
	"go.laravel.com/routing"
	"go.laravel.com/web"
)

func (b backend) authRoutes(router *routing.Router) {
	mode := os.Getenv("BALDA_QUICKSTART")
	quickstart := mode == "simple" || mode == "advanced"
	router.Get("/login", func(r *web.Request) *web.Response {
		if quickstart && b.setupPending(r) {
			return web.Redirect("/setup").WithHeader("Cache-Control", "no-store")
		}
		return loginPage(r, "")
	})
	router.Post("/login", b.login)
	router.Post("/login/verify", b.verify)
	browser := router.Middleware(web.MiddlewareFunc(browserSessionOnly))
	if quickstart {
		browser.Get("/setup", b.showSetup)
		browser.Post("/setup", b.claimSetup).Middleware(middleware.ThrottlePerMinute(15).WithBucket("setup"))
	}
	browser.Post("/login/passkey/start", b.startPasskeyLogin).Middleware(middleware.ThrottlePerMinute(15).WithBucket("passkey-login"))
	browser.Post("/login/passkey/finish", b.finishPasskeyLogin)
	browser.Post("/login/passkey/cancel", func(r *web.Request) *web.Response {
		r.Session().Forget(passkeyLoginKey)
		return web.JSON(nil).WithHeader("Cache-Control", "no-store")
	})
	browser.Post("/logout", b.logout)
	browser.Get("/auth/session/refresh", b.refreshSessionPage)
	browser.Post("/auth/session/refresh", b.restoreSession)
}

func browserSessionOnly(r *web.Request, next web.Next) *web.Response {
	if len(r.Header.Values("Authorization")) != 0 {
		return web.Abort(http.StatusForbidden)
	}
	return next(r)
}
func loginPage(r *web.Request, message string) *web.Response {
	var options json.RawMessage
	if raw := sessionString(r, "mfaOptions"); raw != "" {
		options = json.RawMessage(raw)
	}
	return inertia.Render("Login", inertia.Props{"message": message, "options": options}).WithHeader("Cache-Control", "no-store")
}
func finishLogin(r *web.Request, c *coreapi.SessionCredentials) *web.Response {
	r.Session().Invalidate()
	saveCredentials(r, c)
	inertia.ClearHistory(r)
	if restrictedSession(r) {
		return web.Redirect(passwordPath)
	}
	return web.Redirect("/")
}
func (b backend) login(r *web.Request) *web.Response {
	var input struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := r.BindInto(&input); err != nil {
		return web.Abort(400)
	}
	return b.passwordLogin(r, input.Username, input.Password)
}
func (b backend) passwordLogin(r *web.Request, username, password string) *web.Response {
	r.Session().Forget("transaction", "mfaOptions", passkeyLoginKey)
	client, err := b.client("")
	if err != nil {
		return web.Abort(503)
	}
	res, err := client.LoginSession(r, &coreapi.LoginRequest{Username: username, Password: password, Browser: r.Session().ID(), Csrf: r.Session().Token()})
	if err != nil {
		return web.Abort(503)
	}
	switch result := res.(type) {
	case *coreapi.SessionCredentials:
		return finishLogin(r, result)
	case *coreapi.PendingLogin:
		raw, err := json.Marshal(result.Options)
		if err != nil {
			return web.Abort(503)
		}
		r.Session().Put("transaction", result.Transaction)
		r.Session().Put("mfaOptions", string(raw))
		return web.Redirect("/login")
	case *coreapi.LoginSessionUnauthorized:
		return loginPage(r, "Incorrect username or password.")
	default:
		return web.Abort(503)
	}
}
func (b backend) verify(r *web.Request) *web.Response {
	var input struct {
		Assertion string `json:"assertion"`
	}
	if err := r.BindInto(&input); err != nil {
		return web.Abort(400)
	}
	client, err := b.client("")
	if err != nil {
		return web.Abort(503)
	}
	var assertion coreapi.VerifyRequestAssertion
	if len(input.Assertion) > 128<<10 || json.Unmarshal([]byte(input.Assertion), &assertion) != nil || len(assertion) == 0 {
		return web.Abort(400)
	}
	req := &coreapi.VerifyRequest{Browser: r.Session().ID(), Csrf: r.Session().Token(), Transaction: sessionString(r, "transaction"), Assertion: assertion}
	r.Session().Forget("transaction", "mfaOptions")
	res, err := client.VerifySession(r, req)
	if err != nil {
		return web.Abort(503)
	}
	switch result := res.(type) {
	case *coreapi.SessionCredentials:
		return finishLogin(r, result)
	case *coreapi.VerifySessionUnauthorized, *coreapi.VerifySessionForbidden:
		return loginPage(r, "Verification failed. Sign in again.")
	default:
		return web.Abort(503)
	}
}
func (b backend) logout(r *web.Request) *web.Response {
	client, fail := b.sessionClient(r)
	if fail != nil {
		return fail
	}
	res, err := client.LogoutSession(r)
	if err != nil {
		return web.Abort(503)
	}
	switch res.(type) {
	case *coreapi.LogoutSessionNoContent, *coreapi.LogoutSessionUnauthorized:
		return unauthorized(r)
	default:
		return web.Abort(503)
	}
}
