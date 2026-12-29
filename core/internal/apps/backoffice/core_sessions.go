package backoffice

import (
	"context"
	"encoding/json"
	"errors"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"github.com/baldaworks/balda/core/internal/apps/backoffice/security"
	"github.com/baldaworks/balda/core/internal/apps/balda/schedulecmd"
)

type logoutTokenKey struct{}

func credentialResponse(c security.Credentials) *coreapi.SessionCredentials {
	return &coreapi.SessionCredentials{
		AccessToken: c.AccessToken, RefreshToken: c.RefreshToken, CsrfToken: c.CSRFToken,
		AccessExpiresAt: c.AccessExpiresAt, RefreshExpiresAt: c.RefreshExpiresAt, Assurance: string(c.Assurance),
	}
}

func sessionError(err error) error {
	switch {
	case errors.Is(err, security.ErrUnauthenticated), errors.Is(err, security.ErrForbidden), errors.Is(err, security.ErrRefreshConcurrent):
		return err
	default:
		return schedulecmd.ErrUnavailable
	}
}

func (a *coreApplication) LoginSession(ctx context.Context, req *coreapi.LoginRequest) (coreapi.LoginSessionRes, error) {
	credentials, err := a.security.LoginWithBrowser(ctx, req.Username, []byte(req.Password), req.Browser, req.Csrf)
	if err != nil {
		return nil, sessionError(err)
	}
	if credentials.Pending == nil {
		return credentialResponse(credentials), nil
	}
	return pendingResponse(*credentials.Pending)
}

func pendingResponse(challenge security.CeremonyStart) (*coreapi.PendingLogin, error) {
	options, err := json.Marshal(challenge.Options)
	if err != nil {
		return nil, err
	}
	pending := &coreapi.PendingLogin{Transaction: challenge.Transaction}
	if err := json.Unmarshal(options, &pending.Options); err != nil {
		return nil, err
	}
	return pending, nil
}

func (a *coreApplication) StartPasskeyLogin(ctx context.Context, req *coreapi.StartPasskeyLoginRequest) (coreapi.StartPasskeyLoginRes, error) {
	challenge, err := a.security.BeginPasskeyLogin(ctx, req.Browser, req.Csrf)
	if err != nil {
		return nil, sessionError(err)
	}
	return pendingResponse(challenge)
}

func (a *coreApplication) FinishPasskeyLogin(ctx context.Context, req *coreapi.VerifyRequest) (coreapi.FinishPasskeyLoginRes, error) {
	assertion, err := json.Marshal(req.Assertion)
	if err != nil {
		return nil, err
	}
	credentials, err := a.security.FinishPasskeyLogin(ctx, req.Transaction, req.Browser, req.Csrf, assertion)
	if err != nil {
		return nil, sessionError(err)
	}
	return credentialResponse(credentials), nil
}

func (a *coreApplication) VerifySession(ctx context.Context, req *coreapi.VerifyRequest) (coreapi.VerifySessionRes, error) {
	assertion, err := json.Marshal(req.Assertion)
	if err != nil {
		return nil, err
	}
	credentials, err := a.security.FinishLogin(ctx, req.Transaction, req.Browser, req.Csrf, assertion)
	if err != nil {
		return nil, sessionError(err)
	}
	return credentialResponse(credentials), nil
}

func (a *coreApplication) RefreshSession(ctx context.Context, req *coreapi.RefreshRequest) (coreapi.RefreshSessionRes, error) {
	credentials, err := a.security.Refresh(ctx, req.RefreshToken, req.CsrfToken)
	if err != nil {
		return nil, sessionError(err)
	}
	return credentialResponse(credentials), nil
}

func (a *coreApplication) LogoutSession(ctx context.Context) (coreapi.LogoutSessionRes, error) {
	token, ok := ctx.Value(logoutTokenKey{}).(string)
	if !ok {
		return &coreapi.LogoutSessionUnauthorized{}, nil
	}
	if err := a.security.Logout(ctx, token); err != nil {
		return nil, sessionError(err)
	}
	return &coreapi.LogoutSessionNoContent{}, nil
}
