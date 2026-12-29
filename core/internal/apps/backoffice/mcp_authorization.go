package backoffice

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/backoffice/security"
	"github.com/baldaworks/balda/core/internal/apps/balda/mcpcmd"
)

const (
	mcpOAuthAuthorizedPending = "authorized_pending"
	mcpOAuthInvalid           = "invalid"
	mcpOAuthForbidden         = "forbidden"
	mcpOAuthDenied            = "denied"
	mcpOAuthConflict          = "conflict"
	mcpOAuthEnded             = "ended"
	mcpOAuthUnavailable       = "unavailable"
)

// MCPAuthorizations consumes host-owned transient worker authorization flows.
// Protocol, grant installation and definition binding remain with mcpmanage.
type MCPAuthorizations interface {
	CreateAndBeginBrowser(ctx context.Context, creation mcpcmd.CreateDefinition, request mcpcmd.BeginAuthorization) (mcpcmd.Item, mcpcmd.BrowserAuthorization, error)
	CreateAndBeginDevice(ctx context.Context, creation mcpcmd.CreateDefinition, request mcpcmd.BeginAuthorization) (mcpcmd.Item, mcpcmd.DeviceAuthorization, error)
	BeginBrowser(ctx context.Context, request mcpcmd.BeginAuthorization) (mcpcmd.BrowserAuthorization, error)
	CompleteBrowser(ctx context.Context, callback mcpcmd.BrowserCallback) (mcpcmd.Item, error)
	BeginDevice(ctx context.Context, request mcpcmd.BeginAuthorization) (mcpcmd.DeviceAuthorization, error)
	Device(ctx context.Context, id string, authority mcpcmd.Authority) (mcpcmd.DeviceAuthorization, error)
	CurrentAttempt(ctx context.Context, connectionID string, authority mcpcmd.Authority) (mcpcmd.AuthorizationAttempt, bool, error)
	Cancel(ctx context.Context, id string, authority mcpcmd.Authority) error
	Disconnect(ctx context.Context, connectionID string, authority mcpcmd.Authority) error
	RetryAuthorization(ctx context.Context, request mcpcmd.SelectAuthorization) (mcpcmd.Item, error)
}

// ConfigureMCPAuthorizations wires native authorization before HTTP starts.
func (r *Runtime) ConfigureMCPAuthorizations(operations MCPAuthorizations) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.handlerStarted || operations == nil {
		return fmt.Errorf("MCP authorizations must be configured before Backoffice start")
	}
	r.mcpAuthorizations = operations
	return nil
}

func mcpAuthority(p security.Principal) mcpcmd.Authority {
	return mcpcmd.Authority{ServiceAccountDigest: p.ServiceAccountDigest, UserID: p.User.ID, UserVersion: p.User.Version, CredentialVersion: p.User.Credential.Version, MFAVersion: p.MFAVersion, SessionID: p.FamilyID, SessionVersion: p.Version, At: time.Now().UTC()}
}

func mcpCallbackOutcome(item mcpcmd.Item, err error) string {
	result := mcpOAuthUnavailable
	switch {
	case err == nil, item.Authorization == mcpcmd.GrantAuthorized:
		result = mcpOAuthAuthorizedPending
	case errors.Is(err, mcpcmd.ErrInvalid):
		result = mcpOAuthInvalid
	case errors.Is(err, mcpcmd.ErrForbidden):
		result = mcpOAuthForbidden
	case errors.Is(err, mcpcmd.ErrAuthRequired):
		result = mcpOAuthDenied
	case errors.Is(err, mcpcmd.ErrConflict):
		result = mcpOAuthConflict
	case errors.Is(err, mcpcmd.ErrNotFound), errors.Is(err, mcpcmd.ErrAuthAttempt):
		result = mcpOAuthEnded
	}
	return result
}
