package backoffice

import (
	"context"
	"encoding/json"
	"errors"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"github.com/baldaworks/balda/core/internal/apps/backoffice/internal/projection"
	"github.com/baldaworks/balda/core/internal/apps/backoffice/security"
	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
)

type accountAuthorityKey struct{}

type accountAuthority struct {
	Token     string
	Principal security.Principal
}

func coreAccountAuthority(ctx context.Context) (accountAuthority, error) {
	authority, ok := ctx.Value(accountAuthorityKey{}).(accountAuthority)
	if !ok {
		return accountAuthority{}, security.ErrUnauthenticated
	}
	return authority, nil
}

func accountError(err error) error {
	switch {
	case errors.Is(err, usercmd.ErrCurrentSessionConfirmationRequired):
		return usercmd.ErrInvalid
	case errors.Is(err, usercmd.ErrInvalid), errors.Is(err, usercmd.ErrConflict), errors.Is(err, usercmd.ErrNotFound):
		return err
	default:
		return sessionError(err)
	}
}

func (a *coreApplication) GetAccount(ctx context.Context, params coreapi.GetAccountParams) (coreapi.GetAccountRes, error) {
	authority, err := coreAccountAuthority(ctx)
	if err != nil {
		return nil, err
	}
	sessions, err := a.security.ListSessions(ctx, authority.Token, "", usercmd.PageRequest{
		AfterID: params.AfterSession.Or(""), Limit: sessionPageSize,
	})
	if err != nil {
		return nil, accountError(err)
	}

	user := projection.ProjectUser(authority.Principal.User)
	result := &coreapi.Account{
		Username: user.Username, DisplayName: user.DisplayName, Role: user.Role,
		Bindings: make([]coreapi.AccountBinding, 0, len(user.Bindings)), Sessions: projectAccountSessions(sessions, authority.Principal.FamilyID),
	}
	for _, binding := range user.Bindings {
		result.Bindings = append(result.Bindings, coreapi.AccountBinding{
			Channel: binding.ChannelType, Principal: binding.Principal, DisplayName: binding.DisplayName,
			ProviderUsername: binding.ProviderUsername, ProviderFirstName: binding.ProviderFirstName,
		})
	}

	if sessions.NextAfterID != "" {
		result.NextSession.SetTo(sessions.NextAfterID)
	}
	if authority.Principal.User.Role == usercmd.RoleAdministrator {
		status, err := a.security.MFAStatus(ctx, authority.Token)
		if err != nil {
			return nil, accountError(err)
		}
		factor := coreapi.AccountPasskeyStatus{Enabled: status.Enabled, Available: status.Available}
		if !status.CreatedAt.IsZero() {
			factor.CreatedAt.SetTo(status.CreatedAt)
		}
		if !status.LastUsedAt.IsZero() {
			factor.LastUsedAt.SetTo(status.LastUsedAt)
		}
		result.Passkey.SetTo(factor)
	}
	return result, nil
}

func (a *coreApplication) ReplaceAccountPassword(ctx context.Context, request *coreapi.AccountPasswordRequest) (coreapi.ReplaceAccountPasswordRes, error) {
	authority, err := coreAccountAuthority(ctx)
	if err != nil {
		return nil, err
	}
	c, err := a.security.ReplacePassword(ctx, authority.Token, []byte(request.CurrentPassword), []byte(request.NewPassword))
	if err != nil {
		return nil, accountError(err)
	}
	return credentialResponse(c), nil
}

func (a *coreApplication) RevokeAccountSession(ctx context.Context, request *coreapi.RevokeAccountSessionRequest, params coreapi.RevokeAccountSessionParams) (coreapi.RevokeAccountSessionRes, error) {
	authority, err := coreAccountAuthority(ctx)
	if err != nil {
		return nil, err
	}
	if err := a.security.RevokeSession(ctx, authority.Token, params.SessionID, request.ConfirmCurrent); err != nil {
		return nil, accountError(err)
	}
	return &coreapi.RevokeAccountSessionNoContent{}, nil
}

func (a *coreApplication) StartAccountPasskey(ctx context.Context, request *coreapi.StartAccountPasskeyRequest) (coreapi.StartAccountPasskeyRes, error) {
	authority, err := coreAccountAuthority(ctx)
	if err != nil {
		return nil, err
	}
	var challenge security.CeremonyStart
	switch request.Mode {
	case coreapi.AccountPasskeyModeEnable:
		challenge, err = a.security.BeginEnable(ctx, authority.Token, []byte(request.Password), request.Browser, request.Csrf)
	case coreapi.AccountPasskeyModeReplace:
		challenge, err = a.security.BeginReplace(ctx, authority.Token, []byte(request.Password), request.Confirm, request.Browser, request.Csrf)
	default:
		return nil, usercmd.ErrInvalid
	}
	if err != nil {
		return nil, accountError(err)
	}
	data, err := json.Marshal(challenge.Options)
	if err != nil {
		return nil, err
	}
	result := &coreapi.AccountPasskeyChallenge{Transaction: challenge.Transaction}
	if err := json.Unmarshal(data, &result.Options); err != nil {
		return nil, err
	}
	return result, nil
}

func (a *coreApplication) FinishAccountPasskey(ctx context.Context, request *coreapi.FinishAccountPasskeyRequest) (coreapi.FinishAccountPasskeyRes, error) {
	authority, err := coreAccountAuthority(ctx)
	if err != nil {
		return nil, err
	}
	data, err := json.Marshal(request.Attestation)
	if err != nil || len(request.Attestation) == 0 {
		return nil, usercmd.ErrInvalid
	}
	var credentials security.Credentials
	switch request.Mode {
	case coreapi.AccountPasskeyModeEnable:
		credentials, err = a.security.FinishEnable(ctx, authority.Token, request.Transaction, request.Browser, request.Csrf, data)
	case coreapi.AccountPasskeyModeReplace:
		credentials, err = a.security.FinishReplace(ctx, authority.Token, request.Transaction, request.Browser, request.Csrf, data)
	default:
		return nil, usercmd.ErrInvalid
	}
	if err != nil {
		return nil, accountError(err)
	}
	return credentialResponse(credentials), nil
}

func (a *coreApplication) DisableAccountPasskey(ctx context.Context, request *coreapi.DisableAccountPasskeyRequest) (coreapi.DisableAccountPasskeyRes, error) {
	authority, err := coreAccountAuthority(ctx)
	if err != nil {
		return nil, err
	}
	c, err := a.security.Disable(ctx, authority.Token, []byte(request.Password), request.Confirm)
	if err != nil {
		return nil, accountError(err)
	}
	return credentialResponse(c), nil
}

func projectAccountSessions(page usercmd.SessionPage, currentID string) []coreapi.AccountSession {
	result := make([]coreapi.AccountSession, 0, len(page.Sessions))
	for _, session := range page.Sessions {
		result = append(result, coreapi.AccountSession{
			ID: session.ID, Assurance: string(session.Assurance), Current: session.ID == currentID,
			CreatedAt: session.CreatedAt, LastSeenAt: session.LastSeenAt, ExpiresAt: session.ExpiresAt,
			Device: session.DeviceLabel, Peer: session.ConnectionPeer,
		})
	}
	return result
}
