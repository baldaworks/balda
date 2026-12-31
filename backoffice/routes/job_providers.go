package routes

import (
	"net/http"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"go.laravel.com/inertia"
	"go.laravel.com/validation"
	"go.laravel.com/web"
)

// Older forms omit the provider. An explicit empty value clears the selection.
func jobProviderID(field validation.Sometimes[string]) coreapi.OptString {
	if id, sent := field.Get(); sent {
		return coreapi.NewOptString(id)
	}
	return coreapi.OptString{}
}

func jobProviderOptions(r *web.Request, client *coreapi.Client, props inertia.Props) *web.Response {
	res, err := client.ListJobProviders(r)
	if err != nil {
		return web.Abort(http.StatusServiceUnavailable)
	}
	switch page := res.(type) {
	case *coreapi.JobProviders:
		props["providers"] = page.Items
		props["defaultProviderID"] = page.DefaultProviderID.Or("")
		return nil
	case *coreapi.ListJobProvidersUnauthorized:
		return unauthorized(r)
	case *coreapi.ListJobProvidersForbidden:
		return web.Abort(http.StatusForbidden)
	default:
		return web.Abort(http.StatusServiceUnavailable)
	}
}
