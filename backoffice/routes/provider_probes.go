package routes

import (
	coreapi "github.com/baldaworks/balda/api/core/gen"
	"go.laravel.com/web"
	"net/http"
)

// Only the target or one typed selection crosses the browser boundary.
func (b backend) providerProbe(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	var result any
	var err error
	handle := r.PathValue("handle")
	switch r.Method {
	case http.MethodPost:
		var input struct {
			ID         string                  `json:"id"`
			Type       string                  `json:"type"`
			Version    coreapi.ProviderVersion `json:"expected_version"`
			Edit       bool                    `json:"edit"`
			BinaryPath string                  `json:"binary_path"`
			SSH        string                  `json:"ssh_connection_id"`
			Registry   string                  `json:"registry_id"`
		}
		if err := r.BindInto(&input); err != nil {
			return web.Abort(http.StatusBadRequest)
		}
		target := &coreapi.ProbeTarget{ID: input.ID, Type: input.Type, ExpectedVersion: input.Version, Edit: input.Edit}
		if input.BinaryPath != "" {
			target.BinaryPath.SetTo(input.BinaryPath)
		}
		if input.SSH != "" {
			target.SSHConnectionID.SetTo(input.SSH)
		}
		if input.Registry != "" {
			target.RegistryID.SetTo(input.Registry)
		}
		result, err = client.OpenProviderProbe(r, target)
	case http.MethodGet:
		result, err = client.ReadProviderProbe(r, coreapi.ReadProviderProbeParams{Handle: handle})
	case http.MethodDelete:
		result, err = client.CloseProviderProbe(r, coreapi.CloseProviderProbeParams{Handle: handle})
	case http.MethodPatch:
		var input struct {
			ID        string `json:"id"`
			Revision  int64  `json:"revision"`
			Selection string `json:"selection"`
			Boolean   *bool  `json:"boolean"`
			Reset     bool   `json:"reset"`
		}
		if err := r.BindInto(&input); err != nil {
			return web.Abort(http.StatusBadRequest)
		}
		change := &coreapi.ProbeChange{ID: input.ID, Revision: input.Revision}
		if input.Selection != "" {
			change.Selection.SetTo(input.Selection)
		}
		if input.Boolean != nil {
			change.Boolean.SetTo(*input.Boolean)
		}
		if input.Reset {
			change.Reset.SetTo(true)
		}
		result, err = client.ChangeProviderProbe(r, change, coreapi.ChangeProviderProbeParams{Handle: handle})
	}
	status := http.StatusServiceUnavailable
	var data any
	if err == nil {
		switch v := result.(type) {
		case *coreapi.ProviderProbe:
			status = http.StatusOK
			data = v
		case *coreapi.CloseProviderProbeNoContent:
			status = http.StatusOK
		case *coreapi.OpenProviderProbeUnauthorized, *coreapi.ChangeProviderProbeUnauthorized, *coreapi.ReadProviderProbeUnauthorized, *coreapi.CloseProviderProbeUnauthorized:
			status = 401
		case *coreapi.OpenProviderProbeForbidden, *coreapi.ChangeProviderProbeForbidden, *coreapi.ReadProviderProbeForbidden, *coreapi.CloseProviderProbeForbidden:
			status = 403
		case *coreapi.OpenProviderProbeConflict, *coreapi.ChangeProviderProbeConflict, *coreapi.ReadProviderProbeConflict, *coreapi.CloseProviderProbeConflict:
			status = 409
		case *coreapi.OpenProviderProbeNotFound, *coreapi.ChangeProviderProbeNotFound, *coreapi.ReadProviderProbeNotFound, *coreapi.CloseProviderProbeNotFound:
			status = 404
		case *coreapi.OpenProviderProbeGone, *coreapi.ChangeProviderProbeGone, *coreapi.ReadProviderProbeGone, *coreapi.CloseProviderProbeGone:
			status = 410
		case *coreapi.OpenProviderProbeUnprocessableEntity, *coreapi.ChangeProviderProbeUnprocessableEntity, *coreapi.ReadProviderProbeUnprocessableEntity, *coreapi.CloseProviderProbeUnprocessableEntity:
			status = 422
		case *coreapi.OpenProviderProbeTooManyRequests, *coreapi.ChangeProviderProbeTooManyRequests, *coreapi.ReadProviderProbeTooManyRequests, *coreapi.CloseProviderProbeTooManyRequests:
			status = 429
		}
	}
	return web.JSON(data).WithStatus(status).WithHeader("Cache-Control", "no-store")
}
