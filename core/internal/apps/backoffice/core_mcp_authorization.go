package backoffice

import (
	"context"
	"strings"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"github.com/baldaworks/balda/core/internal/apps/backoffice/internal/projection"
	"github.com/baldaworks/balda/core/internal/apps/balda/mcpcmd"
)

func (a *coreApplication) mcpAuthorizationActor(ctx context.Context) (mcpcmd.Authority, error) {
	if a.mcpAuthorizations == nil {
		return mcpcmd.Authority{}, mcpcmd.ErrUnavailable
	}
	return a.mcpActor(ctx)
}

func (a *coreApplication) requireMCPAuthorization(ctx context.Context, id string) error {
	item, err := a.mcp.Get(ctx, id)
	if err != nil {
		return err
	}
	if !projection.ProjectMCPEditor(item, nil, false).AuthorizationAvailable {
		return mcpcmd.ErrForbidden
	}
	return nil
}

func (a *coreApplication) BeginMCPAuthorization(ctx context.Context, req *coreapi.MCPBeginAuthorization) (coreapi.BeginMCPAuthorizationRes, error) {
	actor, err := a.mcpAuthorizationActor(ctx)
	if err != nil {
		return nil, err
	}
	if req.Flow == coreapi.MCPBeginAuthorizationFlowDevice && strings.TrimSpace(req.ClientID) == "" {
		return nil, mcpcmd.ErrInvalid
	}
	id := req.ConnectionID.Or("")
	form, hasDefinition := req.Definition.Get()
	creating := id == ""
	if creating != hasDefinition {
		return nil, mcpcmd.ErrInvalid
	}
	request := mcpcmd.BeginAuthorization{ConnectionID: id, Scopes: req.Scopes, ClientID: req.ClientID,
		ClientAuthMethod: string(req.ClientAuthMethod), ClientSecret: req.ClientSecret, Authority: actor}
	var creation mcpcmd.CreateDefinition
	if creating {
		definition, values, err := coreMCPDefinition(&form)
		if err != nil {
			return nil, err
		}
		creation = mcpcmd.CreateDefinition{PublicID: form.PublicID, Definition: definition, Values: values, Enabled: true, Authority: actor}
	} else if err := a.requireMCPAuthorization(ctx, id); err != nil {
		return nil, err
	}

	var item mcpcmd.Item
	switch req.Flow {
	case coreapi.MCPBeginAuthorizationFlowBrowser:
		var started mcpcmd.BrowserAuthorization
		if creating {
			item, started, err = a.mcpAuthorizations.CreateAndBeginBrowser(ctx, creation, request)
		} else {
			started, err = a.mcpAuthorizations.BeginBrowser(ctx, request)
		}
		if err == nil {
			p := ctx.Value(mcpPrincipalKey{}).(mcpPrincipal)
			result, handoffErr := a.mcpBrowserHandoffs.begin(started, p)
			if handoffErr == nil {
				return result, nil
			}
			_ = a.mcpAuthorizations.Cancel(context.WithoutCancel(ctx), started.ID, actor)
			err = handoffErr
		}
	case coreapi.MCPBeginAuthorizationFlowDevice:
		var started mcpcmd.DeviceAuthorization
		if creating {
			item, started, err = a.mcpAuthorizations.CreateAndBeginDevice(ctx, creation, request)
		} else {
			started, err = a.mcpAuthorizations.BeginDevice(ctx, request)
		}
		if err == nil {
			result := &coreapi.MCPAuthorizationStarted{ID: started.ID, ConnectionID: started.ConnectionID, ExpiresAt: started.ExpiresAt}
			result.Device.SetTo(coreapi.MCPDeviceInstructions{VerificationURI: started.VerificationURI,
				VerificationURIComplete: started.VerificationURIComplete, UserCode: started.UserCode})
			return result, nil
		}
	default:
		return nil, mcpcmd.ErrInvalid
	}
	if item.Connection.ID != "" {
		return &coreapi.MCPConnectionCommitted{ID: item.Connection.ID}, nil
	}
	return nil, err
}

func (a *coreApplication) GetMCPDeviceAuthorization(ctx context.Context, params coreapi.GetMCPDeviceAuthorizationParams) (coreapi.GetMCPDeviceAuthorizationRes, error) {
	actor, err := a.mcpAuthorizationActor(ctx)
	if err != nil {
		return nil, err
	}
	// The existing private progress endpoint serves both worker flows.
	if status, err := a.mcpBrowserHandoffs.status(params.ID, actor); err != nil || status != nil {
		if err != nil {
			return nil, err
		}
		return status, nil
	}
	device, err := a.mcpAuthorizations.Device(ctx, params.ID, actor)
	if err != nil {
		return nil, err
	}
	return &coreapi.MCPDeviceStatus{
		ID: device.ID, ConnectionID: device.ConnectionID, ExpiresAt: device.ExpiresAt,
		Status: coreapi.MCPDeviceStatusStatus(device.Status),
	}, nil
}

func (a *coreApplication) CancelMCPAuthorization(ctx context.Context, params coreapi.CancelMCPAuthorizationParams) (coreapi.CancelMCPAuthorizationRes, error) {
	actor, err := a.mcpAuthorizationActor(ctx)
	if err != nil {
		return nil, err
	}
	if err := a.mcpAuthorizations.Cancel(ctx, params.ID, actor); err != nil {
		return nil, err
	}
	a.mcpBrowserHandoffs.forget(params.ID, "")
	return &coreapi.CancelMCPAuthorizationNoContent{}, nil
}

func (a *coreApplication) DisconnectMCPAuthorization(ctx context.Context, req *coreapi.MCPRevokeAuthorization, params coreapi.DisconnectMCPAuthorizationParams) (coreapi.DisconnectMCPAuthorizationRes, error) {
	actor, err := a.mcpAuthorizationActor(ctx)
	if err != nil {
		return nil, err
	}
	if !req.Confirm {
		return nil, mcpcmd.ErrInvalid
	}
	if err := a.requireMCPAuthorization(ctx, params.ID); err != nil {
		return nil, err
	}
	if err := a.mcpAuthorizations.Disconnect(ctx, params.ID, actor); err != nil {
		return nil, err
	}
	a.mcpBrowserHandoffs.forget("", params.ID)
	return &coreapi.DisconnectMCPAuthorizationNoContent{}, nil
}

func (a *coreApplication) RetryMCPAuthorization(ctx context.Context, req *coreapi.MCPRetryAuthorization, params coreapi.RetryMCPAuthorizationParams) (coreapi.RetryMCPAuthorizationRes, error) {
	actor, err := a.mcpAuthorizationActor(ctx)
	if err != nil {
		return nil, err
	}
	if err := a.requireMCPAuthorization(ctx, params.ID); err != nil {
		return nil, err
	}
	if _, err := a.mcpAuthorizations.RetryAuthorization(ctx, mcpcmd.SelectAuthorization{
		ConnectionID: params.ID, ExpectedRevisionID: req.ExpectedRevision, Authority: actor,
	}); err != nil {
		return nil, err
	}
	return &coreapi.RetryMCPAuthorizationNoContent{}, nil
}
