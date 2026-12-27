package routes

import (
	"encoding/json"
	"net/http"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"go.laravel.com/web"
)

// The handle stays in the encrypted Laravel session, separate from password MFA.
const passkeyLoginKey = "passkeyLoginTransaction"

func (b backend) startPasskeyLogin(r *web.Request) *web.Response {
	session := r.Session()
	session.Forget(passkeyLoginKey, "transaction", "mfaOptions")
	client, err := b.client("")
	if err == nil {
		res, err := client.StartPasskeyLogin(r, &coreapi.StartPasskeyLoginRequest{Browser: session.ID(), Csrf: session.Token()})
		if err == nil {
			switch challenge := res.(type) {
			case *coreapi.PendingLogin:
				session.Put(passkeyLoginKey, challenge.Transaction)
				return web.JSON(challenge.Options).WithHeader("Cache-Control", "no-store")
			case *coreapi.StartPasskeyLoginTooManyRequests:
				return web.JSON(nil).WithStatus(http.StatusTooManyRequests).WithHeader("Cache-Control", "no-store")
			}
		}
	}
	return web.JSON(nil).WithStatus(http.StatusServiceUnavailable).WithHeader("Cache-Control", "no-store")
}

func (b backend) finishPasskeyLogin(r *web.Request) *web.Response {
	const (
		failed      = "Passkey sign-in failed or expired. Try again or sign in with your password."
		unavailable = "Passkey sign-in is temporarily unavailable. Try again later."
	)
	transaction := sessionString(r, passkeyLoginKey)
	r.Session().Forget(passkeyLoginKey)
	var input struct {
		Assertion string `json:"assertion"`
	}
	var assertion coreapi.VerifyRequestAssertion
	if transaction == "" || r.BindInto(&input) != nil || len(input.Assertion) > 128<<10 ||
		json.Unmarshal([]byte(input.Assertion), &assertion) != nil || len(assertion) == 0 {
		return web.Redirect("/login").WithError("passkey", failed)
	}
	client, err := b.client("")
	if err != nil {
		return web.Redirect("/login").WithError("passkey", unavailable)
	}
	res, err := client.FinishPasskeyLogin(r, &coreapi.VerifyRequest{
		Browser: r.Session().ID(), Csrf: r.Session().Token(), Transaction: transaction, Assertion: assertion,
	})
	if err != nil {
		return web.Redirect("/login").WithError("passkey", unavailable)
	}
	switch result := res.(type) {
	case *coreapi.SessionCredentials:
		return finishLogin(r, result)
	case *coreapi.FinishPasskeyLoginUnauthorized, *coreapi.FinishPasskeyLoginForbidden:
		return web.Redirect("/login").WithError("passkey", failed)
	case *coreapi.FinishPasskeyLoginTooManyRequests:
		return web.Redirect("/login").WithError("passkey", "Too many sign-in attempts. Try again in a minute.")
	default:
		return web.Redirect("/login").WithError("passkey", unavailable)
	}
}
