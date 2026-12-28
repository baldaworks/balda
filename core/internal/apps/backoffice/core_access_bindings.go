package backoffice

import (
	"context"
	"slices"
	"strconv"
	"time"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"github.com/baldaworks/balda/core/internal/apps/backoffice/internal/projection"
	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
)

func (a *coreApplication) accessBindingChannels(ctx context.Context, user usercmd.User) ([]coreapi.AccessBindingChannel, error) {
	var pending []usercmd.BindingInvitation
	if a.invites != nil {
		var err error
		pending, err = a.invites.Pending(ctx, user.ID)
		if err != nil {
			return nil, err
		}
	}

	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if a.channels == nil {
		return []coreapi.AccessBindingChannel{}, nil
	}
	choices := a.channels.List()
	names := map[string]string{}
	if a.integrations != nil {
		items, err := a.integrations.Inventory(ctx)
		if err != nil {
			return nil, err
		}
		for _, item := range items {
			names[string(item.ID)] = item.DisplayName
		}
	}
	result := make([]coreapi.AccessBindingChannel, 0, len(choices))
	for _, info := range choices {
		channel := info.Integration.Selector()
		if info.Integration.Key == "" {
			if known, err := a.channels.Refresh(ctx, channel); err == nil {
				info = known
			}
		}
		form := projection.ProjectBindingForm(info, user, "", pending, time.Now().UTC())
		view := coreapi.AccessBindingChannel{Channel: channel, ChannelType: integrationString(info.Integration.ChannelType),
			IntegrationID: integrationString(info.Integration.IntegrationID), IntegrationName: integrationString(names[channel]), BotName: form.BotName, BotUsername: form.BotUsername,
			Endpoint: string(form.Endpoint), Ready: form.Ready && a.invites != nil, Disabled: form.Disabled, Active: form.Active,
			Pending: make([]coreapi.AccessInvitation, 0, len(form.Pending))}
		for _, invitation := range form.Pending {
			view.Pending = append(view.Pending, coreapi.AccessInvitation{
				ID: invitation.ID, Version: coreapi.ScheduleVersion(strconv.FormatUint(invitation.Version, 10)),
				ExpiresAt: invitation.ExpiresAt, Current: invitation.Current, Expired: invitation.Expired,
			})
		}
		result = append(result, view)
	}
	return result, nil
}

func (a *coreApplication) IssueAccessInvitation(ctx context.Context, request *coreapi.IssueAccessInvitationRequest, params coreapi.IssueAccessInvitationParams) (coreapi.IssueAccessInvitationRes, error) {
	actor, err := coreAccessActor(ctx)
	if err != nil {
		return nil, err
	}
	if a.channels == nil {
		return nil, usercmd.ErrNotFound
	}
	if a.invites == nil {
		return nil, coreAccessError(usercmd.ErrBindingInvitationUnavailable)
	}
	version, err := parseFormVersion(string(request.ExpectedVersion))
	if err != nil {
		return nil, usercmd.ErrInvalid
	}
	info, ok := a.channels.Get(params.Channel)
	if !ok {
		return nil, usercmd.ErrNotFound
	}
	if info.Integration.Key == "" {
		return nil, coreAccessError(usercmd.ErrBindingInvitationUnavailable)
	}
	invitationActor := usercmd.InvitationActor{UserID: actor.User.ID, SessionID: actor.SessionID, ServiceAccountDigest: actor.ServiceAccountDigest}
	issued, err := a.invites.Issue(ctx, invitationActor, params.UserID, version, info.Integration, request.Replace)
	if err != nil {
		return nil, coreAccessError(err)
	}
	form := projection.ProjectBindingForm(info, usercmd.User{}, "", nil, time.Now().UTC())
	reveal := projection.ProjectBindingReveal(form, issued)
	return &coreapi.AccessInvitationReveal{
		Payload: reveal.Payload, Command: reveal.Command, DmCommand: reveal.DMCommand,
		BotURL: string(reveal.BotURL), ExpiresAt: reveal.ExpiresAt,
	}, nil
}

func (a *coreApplication) CancelAccessInvitation(ctx context.Context, request *coreapi.CancelAccessInvitationRequest, params coreapi.CancelAccessInvitationParams) (coreapi.CancelAccessInvitationRes, error) {
	actor, err := coreAccessActor(ctx)
	if err != nil {
		return nil, err
	}
	if a.invites == nil {
		return nil, usercmd.ErrNotFound
	}
	version, err := parseFormVersion(string(request.Version))
	if err != nil || !request.Confirm {
		return nil, usercmd.ErrInvalid
	}
	pending, err := a.invites.Pending(ctx, params.UserID)
	if err != nil {
		return nil, coreAccessError(err)
	}
	if !slices.ContainsFunc(pending, func(i usercmd.BindingInvitation) bool {
		return i.ID == params.InvitationID && i.Integration.Selector() == params.Channel
	}) {
		return nil, usercmd.ErrNotFound
	}
	invitationActor := usercmd.InvitationActor{UserID: actor.User.ID, SessionID: actor.SessionID, ServiceAccountDigest: actor.ServiceAccountDigest}
	if err := a.invites.Cancel(ctx, invitationActor, params.UserID, params.InvitationID, version); err != nil {
		return nil, coreAccessError(err)
	}
	return &coreapi.CancelAccessInvitationNoContent{}, nil
}

func (a *coreApplication) RefreshAccessBindingChannel(ctx context.Context, params coreapi.RefreshAccessBindingChannelParams) (coreapi.RefreshAccessBindingChannelRes, error) {
	if _, err := coreAccessActor(ctx); err != nil {
		return nil, err
	}
	if a.channels == nil {
		return nil, coreAccessError(usercmd.ErrBindingInvitationUnavailable)
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if _, err := a.channels.Refresh(ctx, params.Channel); err != nil {
		return nil, coreAccessError(err)
	}
	return &coreapi.RefreshAccessBindingChannelNoContent{}, nil
}
