package routes

import (
	"net/http"
	"net/url"
	"regexp"
	"time"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"go.laravel.com/inertia"
	"go.laravel.com/routing"
	"go.laravel.com/web"
)

var mcpConnectionID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,128}$`)

func (b backend) mcpAuthorizationRoutes(router *routing.Router) {
	router.Post("/mcp/oauth/attempts", b.mcpBeginAuthorization)
	router.Get("/mcp/oauth/attempts/{attempt}/status", b.mcpAuthorizationStatus)
	router.Get("/mcp/connections/{id}/oauth/browser", b.mcpDetail)
	router.Get("/mcp/connections/{id}/oauth/device", b.mcpDetail)
	router.Post("/mcp/oauth/attempts/{attempt}/cancel", b.mcpCancelAuthorization)
	router.Get("/mcp/oauth/device/{attempt}", b.mcpDeviceAuthorization)
	router.Get("/mcp/oauth/return", mcpOAuthReturn)
	router.Post("/mcp/connections/{id}/oauth/disconnect", b.mcpDisconnectAuthorization)
	router.Post("/mcp/connections/{id}/oauth/retry", b.mcpRetryAuthorization)
}

type mcpAuthorizationInput struct {
	Flow             coreapi.MCPBeginAuthorizationFlow             `json:"flow"`
	ConnectionID     string                                        `json:"connection_id"`
	Definition       *coreapi.MCPConnectionForm                    `json:"definition"`
	ClientID         string                                        `json:"client_id"`
	ClientAuthMethod coreapi.MCPBeginAuthorizationClientAuthMethod `json:"client_auth_method"`
	ClientSecret     string                                        `json:"client_secret"`
	Scopes           []string                                      `json:"scopes"`
}

func (b backend) mcpBeginAuthorization(r *web.Request) *web.Response {
	// Refresh before starting so a nearly expired access token cannot
	// truncate a ten-minute handoff or rotate during device polling.
	httpClient := *b.http
	httpClient.Timeout = 20 * time.Second
	b.http = &httpClient
	client, fail := b.authenticatedFor(r, 10*time.Minute+httpClient.Timeout)
	if fail != nil {
		return fail
	}
	var input mcpAuthorizationInput
	if err := r.BindInto(&input); err != nil {
		return mcpAuthorizationJSON(http.StatusBadRequest, "Review the authorization fields.")
	}
	req := &coreapi.MCPBeginAuthorization{Flow: input.Flow, ClientID: input.ClientID,
		ClientAuthMethod: input.ClientAuthMethod, ClientSecret: input.ClientSecret, Scopes: input.Scopes}
	if input.ConnectionID != "" {
		req.ConnectionID.SetTo(input.ConnectionID)
	}
	if input.Definition != nil {
		req.Definition.SetTo(*input.Definition)
	}
	res, err := client.BeginMCPAuthorization(r, req)
	if err != nil {
		return mcpAuthorizationJSON(http.StatusServiceUnavailable, "The response was unavailable. Check the current connection before retrying.")
	}
	switch result := res.(type) {
	case *coreapi.MCPAuthorizationStarted:
		attempt := url.PathEscape(result.ID)
		path := mcpPath + "/oauth/attempts/" + attempt
		payload := inertia.Props{"expiresAt": result.ExpiresAt, "cancelPath": path + "/cancel", "connectionPath": mcpConnectionPath(result.ConnectionID)}
		if browser, ok := result.Browser.Get(); ok {
			payload["redirect"] = browser.AuthorizationURL
			payload["statusPath"] = path + "/status"
		} else if device, ok := result.Device.Get(); ok {
			payload["device"] = &device
			payload["statusPath"] = mcpPath + "/oauth/device/" + attempt
			payload["pollPath"] = path + "/status"
		} else {
			return mcpAuthorizationJSON(http.StatusServiceUnavailable, "Authorization is temporarily unavailable.")
		}
		return web.JSON(payload).WithHeader("Cache-Control", "no-store").WithHeader("Referrer-Policy", "no-referrer")
	case *coreapi.MCPConnectionCommitted:
		message := "The connection was saved. Open it to retry authorization."
		if input.Flow == coreapi.MCPBeginAuthorizationFlowDevice {
			message = "The connection was saved. Device authorization could not start. Check client support or use the browser link."
		}
		return web.JSON(inertia.Props{
			"message": message, "connection": mcpConnectionPath(result.ID),
		}).WithStatus(http.StatusAccepted).WithHeader("Cache-Control", "no-store")
	case *coreapi.BeginMCPAuthorizationUnauthorized:
		return unauthorized(r)
	case *coreapi.BeginMCPAuthorizationForbidden:
		return mcpAuthorizationJSON(http.StatusForbidden, "Your authorization context changed or this connection does not support this action.")
	case *coreapi.BeginMCPAuthorizationBadRequest:
		if input.Flow == coreapi.MCPBeginAuthorizationFlowDevice {
			return mcpAuthorizationJSON(http.StatusBadRequest, "Enter a registered client ID and check the device authorization settings.")
		}
		return mcpAuthorizationJSON(http.StatusBadRequest, "Review the transport, client settings and provider targets.")
	case *coreapi.BeginMCPAuthorizationNotFound:
		return mcpAuthorizationJSON(http.StatusNotFound, "This connection is unavailable.")
	case *coreapi.BeginMCPAuthorizationConflict:
		return mcpAuthorizationJSON(http.StatusConflict, "The connection or its authorization changed. Reopen it before trying again.")
	case *coreapi.BeginMCPAuthorizationUnprocessableEntity:
		if input.Flow == coreapi.MCPBeginAuthorizationFlowDevice {
			return mcpAuthorizationJSON(http.StatusUnprocessableEntity, "The issuer or client does not allow device authorization. Check the client settings or use the browser link.")
		}
		return mcpAuthorizationJSON(http.StatusUnprocessableEntity, "The issuer could not start this authorization. Check the client and flow settings.")
	}
	return mcpAuthorizationJSON(http.StatusServiceUnavailable, "Authorization is temporarily unavailable.")
}

func mcpAuthorizationJSON(status int, message string) *web.Response {
	return web.JSON(inertia.Props{"message": message}).WithStatus(status).WithHeader("Cache-Control", "no-store")
}

func (b backend) mcpAuthorizationStatus(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	res, err := client.GetMCPDeviceAuthorization(r, coreapi.GetMCPDeviceAuthorizationParams{ID: r.PathValue("attempt")})
	if err != nil {
		return mcpAuthorizationJSON(http.StatusServiceUnavailable, "Authorization status is unavailable.")
	}
	switch result := res.(type) {
	case *coreapi.MCPDeviceStatus:
		return web.JSON(inertia.Props{"status": result.Status, "connectionPath": mcpConnectionPath(result.ConnectionID)}).WithHeader("Cache-Control", "no-store")
	case *coreapi.GetMCPDeviceAuthorizationNotFound:
		return web.JSON(inertia.Props{"status": "expired"}).WithHeader("Cache-Control", "no-store")
	case *coreapi.GetMCPDeviceAuthorizationUnauthorized:
		return unauthorized(r)
	case *coreapi.GetMCPDeviceAuthorizationForbidden:
		return mcpAuthorizationJSON(http.StatusForbidden, "Only the initiating session can check this attempt.")
	default:
		return mcpAuthorizationJSON(http.StatusServiceUnavailable, "Authorization status is unavailable.")
	}
}

func (b backend) mcpDeviceAuthorization(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	id := r.PathValue("attempt")
	res, err := client.GetMCPDeviceAuthorization(r, coreapi.GetMCPDeviceAuthorizationParams{ID: id})
	if err != nil {
		return web.Abort(http.StatusServiceUnavailable)
	}
	switch result := res.(type) {
	case *coreapi.MCPDeviceStatus:
		return inertia.Render("MCPDevice", inertia.Props{"status": result.Status, "expiresAt": result.ExpiresAt,
			"cancelPath":     mcpPath + "/oauth/attempts/" + url.PathEscape(result.ID) + "/cancel",
			"connectionPath": mcpConnectionPath(result.ConnectionID),
		}).WithHeader("Cache-Control", "no-store").WithHeader("Referrer-Policy", "no-referrer")
	case *coreapi.GetMCPDeviceAuthorizationNotFound:
		return inertia.Render("MCPDevice", inertia.Props{"status": "expired", "connectionPath": mcpPath}).
			WithHeader("Cache-Control", "no-store")
	case *coreapi.GetMCPDeviceAuthorizationUnauthorized:
		return unauthorized(r)
	case *coreapi.GetMCPDeviceAuthorizationForbidden:
		return web.Abort(http.StatusForbidden)
	default:
		return web.Abort(http.StatusServiceUnavailable)
	}
}

func mcpOAuthReturn(r *web.Request) *web.Response {
	query := r.URL.Query()
	location := ""
	if id := query.Get("connection"); mcpConnectionID.MatchString(id) {
		location = mcpConnectionPath(id)
	}
	var message string
	switch query.Get("result") {
	case "authorized_pending":
		message = "Authorization was saved. You can close this tab. The connection will update in Balda."
	case "invalid":
		message = "The authorization response was invalid. Ask the administrator for a new link."
	case "forbidden":
		message = "The initiating session changed. Ask the administrator for a new link."
	case "denied":
		message = "Authorization was denied. Ask the administrator for a new link."
	case "conflict":
		message = "The connection or authorization changed. Ask the administrator to check the connection."
	case "ended":
		message = "This link has expired or was already used. Ask the administrator for a new link if needed."
	default:
		message = "Authorization could not complete. Ask the administrator to check the connection."
	}
	return web.View("mcp-return", map[string]string{"Message": message, "Location": location}).
		WithHeader("Cache-Control", "no-store").WithHeader("Referrer-Policy", "no-referrer")
}

func (b backend) mcpCancelAuthorization(r *web.Request) *web.Response {
	client, fail := b.mcpMutationClient(r)
	if fail != nil {
		return fail
	}
	res, err := client.CancelMCPAuthorization(r, coreapi.CancelMCPAuthorizationParams{ID: r.PathValue("attempt")})
	if err != nil {
		return web.Redirect(mcpPath).WithError("mcp", "Check whether the attempt is still pending before trying again.")
	}
	switch res.(type) {
	case *coreapi.CancelMCPAuthorizationNoContent, *coreapi.CancelMCPAuthorizationNotFound:
		return web.Redirect(mcpPath)
	case *coreapi.CancelMCPAuthorizationUnauthorized:
		return unauthorized(r)
	case *coreapi.CancelMCPAuthorizationForbidden:
		return web.Abort(http.StatusForbidden)
	default:
		return web.Redirect(mcpPath).WithError("mcp", "Authorization could not be cancelled. Check the current connection.")
	}
}

func (b backend) mcpDisconnectAuthorization(r *web.Request) *web.Response {
	client, fail := b.mcpMutationClient(r)
	if fail != nil {
		return fail
	}
	id := r.PathValue("id")
	location := mcpConnectionPath(id)
	var input coreapi.MCPRevokeAuthorization
	if err := r.BindInto(&input); err != nil {
		return web.Redirect(location).WithError("mcp", "Confirm revoking authorization.")
	}
	res, err := client.DisconnectMCPAuthorization(r, &input, coreapi.DisconnectMCPAuthorizationParams{ID: id})
	if err == nil {
		switch res.(type) {
		case *coreapi.DisconnectMCPAuthorizationNoContent:
			return web.Redirect(location)
		case *coreapi.DisconnectMCPAuthorizationUnauthorized:
			return unauthorized(r)
		case *coreapi.DisconnectMCPAuthorizationForbidden:
			return web.Abort(http.StatusForbidden)
		case *coreapi.DisconnectMCPAuthorizationBadRequest:
			return web.Redirect(location).WithError("mcp", "Confirm revoking authorization.")
		}
	}
	return web.Redirect(location).WithError("mcp", "Check the current authorization before trying revocation again.")
}

func (b backend) mcpRetryAuthorization(r *web.Request) *web.Response {
	client, fail := b.mcpMutationClient(r)
	if fail != nil {
		return fail
	}
	id := r.PathValue("id")
	location := mcpConnectionPath(id)
	var input coreapi.MCPRetryAuthorization
	if err := r.BindInto(&input); err != nil {
		return web.Redirect(location).WithError("mcp", "Reopen the connection before retrying tool attachment.")
	}
	res, err := client.RetryMCPAuthorization(r, &input, coreapi.RetryMCPAuthorizationParams{ID: id})
	if err == nil {
		switch res.(type) {
		case *coreapi.RetryMCPAuthorizationNoContent:
			return web.Redirect(location)
		case *coreapi.RetryMCPAuthorizationUnauthorized:
			return unauthorized(r)
		case *coreapi.RetryMCPAuthorizationForbidden:
			return web.Abort(http.StatusForbidden)
		case *coreapi.RetryMCPAuthorizationConflict:
			return web.Redirect(location).WithError("conflict", "The connection changed. Reopen it before retrying.")
		}
	}
	return web.Redirect(location).WithError("mcp", "Tool attachment could not be retried. Check current authorization.")
}
