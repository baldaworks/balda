package backoffice

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"github.com/baldaworks/balda/core/internal/apps/backoffice/access"
	"github.com/baldaworks/balda/core/internal/apps/backoffice/internal/projection"
	"github.com/baldaworks/balda/core/internal/apps/backoffice/security"
	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
)

type accessActorKey struct{}

func accessActor(p security.Principal) access.Actor {
	return access.Actor{User: p.User, SessionID: p.FamilyID, ServiceAccountDigest: p.ServiceAccountDigest}
}

func coreAccessActor(ctx context.Context) (access.Actor, error) {
	actor, ok := ctx.Value(accessActorKey{}).(access.Actor)
	if !ok {
		return access.Actor{}, security.ErrForbidden
	}
	return actor, nil
}

func coreAccessError(err error) error {
	switch {
	case errors.Is(err, usercmd.ErrForbidden):
		return security.ErrForbidden
	case errors.Is(err, usercmd.ErrBotImpactAcknowledgementRequired):
		return usercmd.ErrInvalid
	case errors.Is(err, usercmd.ErrLastAdministrator), errors.Is(err, usercmd.ErrPrimaryConflict):
		return usercmd.ErrConflict
	default:
		return accountError(err)
	}
}

func projectAccessUser(user usercmd.User) coreapi.AccessUser {
	u := projection.ProjectUser(user)
	view := coreapi.AccessUser{
		ID: u.ID, DisplayName: u.DisplayName, Username: u.Username, Role: coreapi.AccessRole(u.Role), Status: coreapi.AccessStatus(u.Status),
		Primary: u.Primary, Version: coreapi.ScheduleVersion(strconv.FormatUint(u.Version, 10)),
		CredentialVersion: coreapi.ScheduleVersion(strconv.FormatUint(u.CredentialVersion, 10)), CredentialState: u.CredentialState,
		Bindings: make([]coreapi.AccessBinding, 0, len(u.Bindings)),
	}
	for _, binding := range u.Bindings {
		view.Bindings = append(view.Bindings, coreapi.AccessBinding{
			IntegrationID: integrationString(binding.IntegrationID),
			ID:            binding.ID, Channel: binding.ChannelType, Principal: binding.Principal, DisplayName: binding.DisplayName,
			ProviderUsername: binding.ProviderUsername, ProviderFirstName: binding.ProviderFirstName,
		})
	}
	return view
}

func (a *coreApplication) ListAccessUsers(ctx context.Context, params coreapi.ListAccessUsersParams) (coreapi.ListAccessUsersRes, error) {
	actor, err := coreAccessActor(ctx)
	if err != nil {
		return nil, err
	}
	all, err := a.access.ListUsers(ctx, actor)
	if err != nil {
		return nil, coreAccessError(err)
	}
	query := strings.ToLower(strings.TrimSpace(params.Q.Or("")))
	role, filterRole := params.Role.Get()
	status, filterStatus := params.Status.Get()
	users := slices.DeleteFunc(all, func(user usercmd.User) bool {
		return filterRole && string(user.Role) != string(role) ||
			filterStatus && string(user.Status) != string(status) ||
			!strings.Contains(strings.ToLower(user.DisplayName+" "+user.Username), query)
	})
	slices.SortFunc(users, func(first, second usercmd.User) int {
		if order := strings.Compare(first.NormalizedUsername, second.NormalizedUsername); order != 0 {
			return order
		}
		return strings.Compare(first.ID, second.ID)
	})
	if params.Sort.Or(coreapi.ListAccessUsersSortAsc) == coreapi.ListAccessUsersSortDesc {
		slices.Reverse(users)
	}
	total := len(users)
	page, size := params.Page.Or(1), params.PerPage.Or(10)
	start := total
	if page-1 <= total/size {
		start = (page - 1) * size
	}
	users = users[start : start+min(size, total-start)]
	items := make([]coreapi.AccessUser, 0, len(users))
	for _, user := range users {
		items = append(items, projectAccessUser(user))
	}
	return &coreapi.AccessUserPage{Items: items, Total: total}, nil
}

func (a *coreApplication) GetAccessUser(ctx context.Context, params coreapi.GetAccessUserParams) (coreapi.GetAccessUserRes, error) {
	actor, err := coreAccessActor(ctx)
	if err != nil {
		return nil, err
	}
	if params.UserID == "self" {
		params.UserID = actor.User.ID
	}
	user, err := a.access.GetUser(ctx, actor, params.UserID)
	if err != nil {
		return nil, coreAccessError(err)
	}
	page, err := a.access.ListSessions(ctx, actor, user.ID, usercmd.PageRequest{
		AfterID: params.AfterSession.Or(""), Limit: sessionPageSize,
	})
	if err != nil {
		return nil, coreAccessError(err)
	}
	channels, err := a.accessBindingChannels(ctx, user)
	if err != nil {
		return nil, coreAccessError(err)
	}
	result := &coreapi.AccessUserDetails{
		User: projectAccessUser(user), Own: user.ID == actor.User.ID, Channels: channels, Sessions: projectAccountSessions(page, actor.SessionID),
	}
	if page.NextAfterID != "" {
		result.NextSession.SetTo(page.NextAfterID)
	}
	return result, nil
}

func (a *coreApplication) CreateAccessUser(ctx context.Context, request *coreapi.CreateAccessUserRequest) (coreapi.CreateAccessUserRes, error) {
	actor, err := coreAccessActor(ctx)
	if err != nil {
		return nil, err
	}
	password := []byte(request.TemporaryPassword)
	defer clear(password)
	user, err := a.access.CreateUser(ctx, actor, access.CreateInput{
		DisplayName: request.DisplayName, Username: request.Username, TemporaryPassword: password,
		Role: usercmd.Role(request.Role), Status: usercmd.UserStatus(request.Status),
	})
	if err != nil {
		return nil, coreAccessError(err)
	}
	res := projectAccessUser(user)
	return &res, nil
}

func (a *coreApplication) UpdateAccessUser(ctx context.Context, request *coreapi.UpdateAccessUserRequest, params coreapi.UpdateAccessUserParams) (coreapi.UpdateAccessUserRes, error) {
	actor, err := coreAccessActor(ctx)
	if err != nil {
		return nil, err
	}
	version, err := parseFormVersion(string(request.ExpectedVersion))
	if err != nil {
		return nil, usercmd.ErrInvalid
	}
	user, err := a.access.UpdateUser(ctx, actor, access.UpdateInput{
		UserID: params.UserID, DisplayName: request.DisplayName, Username: request.Username,
		Role: usercmd.Role(request.Role), Status: usercmd.UserStatus(request.Status), ExpectedVersion: version,
		AcknowledgeBotAccessImpact: request.ConfirmBotImpact,
	})
	if err != nil {
		return nil, coreAccessError(err)
	}
	res := projectAccessUser(user)
	return &res, nil
}

func (a *coreApplication) ResetAccessCredential(ctx context.Context, request *coreapi.ResetAccessCredentialRequest, params coreapi.ResetAccessCredentialParams) (coreapi.ResetAccessCredentialRes, error) {
	actor, err := coreAccessActor(ctx)
	if err != nil {
		return nil, err
	}
	userVersion, err := parseFormVersion(string(request.ExpectedUserVersion))
	if err != nil {
		return nil, usercmd.ErrInvalid
	}
	credentialVersion, err := parseFormVersion(string(request.ExpectedCredentialVersion))
	if err != nil || !request.Confirm {
		return nil, usercmd.ErrInvalid
	}
	password := []byte(request.TemporaryPassword)
	defer clear(password)
	if err := a.access.ResetCredential(ctx, actor, access.CredentialInput{
		UserID: params.UserID, ExpectedUserVersion: userVersion, ExpectedCredentialVersion: credentialVersion,
		TemporaryPassword: password, ConfirmCurrent: true,
	}); err != nil {
		return nil, coreAccessError(err)
	}
	return &coreapi.ResetAccessCredentialNoContent{}, nil
}

func (a *coreApplication) RemoveAccessBinding(ctx context.Context, request *coreapi.RemoveAccessBindingRequest, params coreapi.RemoveAccessBindingParams) (coreapi.RemoveAccessBindingRes, error) {
	actor, err := coreAccessActor(ctx)
	if err != nil {
		return nil, err
	}
	version, err := parseFormVersion(string(request.ExpectedVersion))
	if err != nil {
		return nil, usercmd.ErrInvalid
	}
	if err := a.access.RemoveBinding(ctx, actor, access.BindingRemoval{
		UserID: params.UserID, BindingID: params.BindingID, ExpectedVersion: version, ConfirmImpact: request.ConfirmBotImpact,
	}); err != nil {
		return nil, coreAccessError(err)
	}
	return &coreapi.RemoveAccessBindingNoContent{}, nil
}

func (a *coreApplication) RevokeAccessSession(ctx context.Context, request *coreapi.RevokeAccountSessionRequest, params coreapi.RevokeAccessSessionParams) (coreapi.RevokeAccessSessionRes, error) {
	actor, err := coreAccessActor(ctx)
	if err != nil {
		return nil, err
	}
	if err := a.access.RevokeSession(ctx, actor, params.UserID, params.SessionID, request.ConfirmCurrent); err != nil {
		return nil, coreAccessError(err)
	}
	return &coreapi.RevokeAccessSessionNoContent{}, nil
}
