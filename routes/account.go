package routes

import (
	"encoding/json"
	"net/http"
	"net/url"
	"time"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"go.laravel.com/inertia"
	"go.laravel.com/routing"
	"go.laravel.com/web"
)

const accountPath = "/v2/account"
const passwordPath = accountPath + "/password"

func restrictedSession(r *web.Request) bool {
	return sessionString(r, "assurance") == "restricted"
}

func (b backend) accountRoutes(router *routing.Router) {
	router = router.Middleware(web.MiddlewareFunc(browserSessionOnly))
	router.Get("/account", b.account)
	router.Get("/account/password", b.requiredPassword)
	router.Post("/account/password", b.replacePassword)
	router.Post("/account/sessions/{session_id}/revoke", b.revokeSession)
	router.Post("/account/passkey/start", b.startPasskey)
	router.Post("/account/passkey/finish", b.finishPasskey)
	router.Post("/account/passkey/disable", b.disablePasskey)
	router.Post("/account/passkey/cancel", func(r *web.Request) *web.Response {
		r.Session().Forget("passkeyMode", "passkeyTransaction", "passkeyOptions")
		return web.Redirect(accountPath)
	})
}

func (b backend) account(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	params := coreapi.GetAccountParams{}
	if after := r.URL.Query().Get("after_session"); after != "" {
		params.AfterSession.SetTo(after)
	}
	res, err := client.GetAccount(r, params)
	if err != nil {
		return web.Abort(http.StatusServiceUnavailable)
	}
	switch account := res.(type) {
	case *coreapi.Account:
		props := inertia.Props{
			"profile": inertia.Props{"username": account.Username, "display_name": account.DisplayName, "role": account.Role, "bindings": account.Bindings},
		}
		props["sessions"] = projectSessions(account.Sessions)
		if next := account.NextSession.Or(""); next != "" {
			props["next"] = accountPath + "?after_session=" + url.QueryEscape(next)
		}
		if passkey, ok := account.Passkey.Get(); ok {
			props["passkey"] = inertia.Props{
				"available": passkey.Available, "enabled": passkey.Enabled,
				"created_at": utcTime(passkey.CreatedAt), "last_used_at": utcTime(passkey.LastUsedAt),
			}
		}
		if options := sessionString(r, "passkeyOptions"); options != "" {
			props["passkeyOptions"] = json.RawMessage(options)
		}
		return inertia.Render("Account", props)
	case *coreapi.GetAccountUnauthorized:
		return unauthorized(r)
	case *coreapi.GetAccountForbidden:
		return web.Abort(http.StatusForbidden)
	case *coreapi.GetAccountBadRequest:
		return web.Abort(http.StatusBadRequest)
	default:
		return web.Abort(http.StatusServiceUnavailable)
	}
}

func (b backend) requiredPassword(r *web.Request) *web.Response {
	_, fail := b.sessionClient(r)
	if fail != nil {
		return fail
	}
	if !restrictedSession(r) {
		return web.Redirect(accountPath)
	}
	return inertia.Render("Password")
}

func replaceCredentials(r *web.Request, credentials *coreapi.SessionCredentials, target string) *web.Response {
	r.Session().Invalidate()
	saveCredentials(r, credentials)
	inertia.ClearHistory(r)
	return web.Redirect(target)
}

func (b backend) replacePassword(r *web.Request) *web.Response {
	client, fail := b.sessionClient(r)
	if fail != nil {
		return fail
	}
	location, target := accountPath, accountPath
	if restrictedSession(r) {
		location, target = passwordPath, "/v2"
	}
	var input coreapi.AccountPasswordRequest
	if err := r.BindInto(&input); err != nil {
		return web.Redirect(location).WithError("password", "Enter the current and new passwords.")
	}
	res, err := client.ReplaceAccountPassword(r, &input)
	if err == nil {
		switch result := res.(type) {
		case *coreapi.SessionCredentials:
			return replaceCredentials(r, result, target)
		case *coreapi.ReplaceAccountPasswordUnauthorized:
			return web.Redirect(location).WithError("password", "The current password is incorrect or the session expired.")
		case *coreapi.ReplaceAccountPasswordBadRequest:
			return web.Redirect(location).WithError("password", "The new password does not meet the password requirements.")
		case *coreapi.ReplaceAccountPasswordConflict:
			return web.Redirect(location).WithError("password", "The account changed. Review your session before trying again.")
		case *coreapi.ReplaceAccountPasswordForbidden:
			return web.Abort(http.StatusForbidden)
		}
	}
	return web.Redirect(location).WithError("password", "The password could not be changed. Try again.")
}

func (b backend) revokeSession(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	var input coreapi.RevokeAccountSessionRequest
	if err := r.BindInto(&input); err != nil {
		return web.Redirect(accountPath).WithError("sessions", "Confirm the session revocation before continuing.")
	}
	res, err := client.RevokeAccountSession(r, &input, coreapi.RevokeAccountSessionParams{SessionID: r.PathValue("session_id")})
	if err == nil {
		switch res.(type) {
		case *coreapi.RevokeAccountSessionNoContent:
			if input.ConfirmCurrent {
				return unauthorized(r)
			}
			return web.Redirect(accountPath)
		case *coreapi.RevokeAccountSessionUnauthorized:
			return unauthorized(r)
		case *coreapi.RevokeAccountSessionForbidden:
			return web.Abort(http.StatusForbidden)
		case *coreapi.RevokeAccountSessionNotFound, *coreapi.RevokeAccountSessionConflict:
			return web.Redirect(accountPath).WithError("sessions", "The session changed. Review the current session list.")
		}
	}
	return web.Redirect(accountPath).WithError("sessions", "The session could not be revoked.")
}

func (b backend) startPasskey(r *web.Request) *web.Response {
	client, fail := b.authenticatedFor(r, 2*time.Minute)
	if fail != nil {
		return fail
	}
	var input coreapi.StartAccountPasskeyRequest
	if err := r.BindInto(&input); err != nil {
		return web.Redirect(accountPath).WithError("passkey", "Enter the current password and confirm the passkey action.")
	}
	input.Browser, input.Csrf = r.Session().ID(), r.Session().Token()
	res, err := client.StartAccountPasskey(r, &input)
	if err == nil {
		switch result := res.(type) {
		case *coreapi.AccountPasskeyChallenge:
			data, err := json.Marshal(result.Options)
			if err != nil {
				return web.Abort(http.StatusServiceUnavailable)
			}
			r.Session().Put("passkeyMode", string(input.Mode))
			r.Session().Put("passkeyOptions", string(data))
			r.Session().Put("passkeyTransaction", result.Transaction)
			return web.Redirect(accountPath)
		case *coreapi.StartAccountPasskeyUnauthorized:
			return web.Redirect(accountPath).WithError("passkey", "The current password is incorrect or the session expired.")
		case *coreapi.StartAccountPasskeyForbidden:
			return web.Abort(http.StatusForbidden)
		}
	}
	return web.Redirect(accountPath).WithError("passkey", "Passkey registration could not start. Review your account and try again.")
}

func (b backend) finishPasskey(r *web.Request) *web.Response {
	// The ceremony is bound to the browser family version at registration start.
	client, fail := b.authenticatedFor(r, 0)
	if fail != nil {
		return fail
	}
	var raw struct {
		Attestation string `json:"attestation"`
	}
	if err := r.BindInto(&raw); err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	input := coreapi.FinishAccountPasskeyRequest{
		Transaction: sessionString(r, "passkeyTransaction"), Mode: coreapi.AccountPasskeyMode(sessionString(r, "passkeyMode")),
		Browser: r.Session().ID(), Csrf: r.Session().Token(),
	}
	if input.Transaction == "" || len(raw.Attestation) > 96<<10 ||
		json.Unmarshal([]byte(raw.Attestation), &input.Attestation) != nil || len(input.Attestation) == 0 {
		return web.Redirect(accountPath).WithError("passkey", "Start passkey registration again.")
	}
	r.Session().Forget("passkeyMode", "passkeyTransaction", "passkeyOptions")
	res, err := client.FinishAccountPasskey(r, &input)
	if err == nil {
		if credentials, ok := res.(*coreapi.SessionCredentials); ok {
			return replaceCredentials(r, credentials, accountPath)
		}
	}
	return web.Redirect(accountPath).WithError("passkey", "The passkey could not be verified. Start registration again.")
}

func (b backend) disablePasskey(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	var input coreapi.DisableAccountPasskeyRequest
	if err := r.BindInto(&input); err != nil {
		return web.Redirect(accountPath).WithError("passkey", "Enter the current password and confirm disabling the passkey.")
	}
	res, err := client.DisableAccountPasskey(r, &input)
	if err == nil {
		switch result := res.(type) {
		case *coreapi.SessionCredentials:
			return replaceCredentials(r, result, accountPath)
		case *coreapi.DisableAccountPasskeyUnauthorized:
			return web.Redirect(accountPath).WithError("passkey", "The current password is incorrect or the session expired.")
		case *coreapi.DisableAccountPasskeyForbidden:
			return web.Abort(http.StatusForbidden)
		}
	}
	return web.Redirect(accountPath).WithError("passkey", "The passkey could not be disabled. Review your account and try again.")
}

func projectSessions(sessions []coreapi.AccountSession) []inertia.Props {
	rows := make([]inertia.Props, 0, len(sessions))
	for _, session := range sessions {
		rows = append(rows, inertia.Props{
			"id": session.ID, "current": session.Current,
			"created_at":   utcTime(coreapi.NewOptDateTime(session.CreatedAt)),
			"last_seen_at": utcTime(coreapi.NewOptDateTime(session.LastSeenAt)),
			"expires_at":   utcTime(coreapi.NewOptDateTime(session.ExpiresAt)),
			"device":       session.Device, "peer": session.Peer, "assurance": session.Assurance,
		})
	}
	return rows
}
