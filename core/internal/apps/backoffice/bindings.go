package backoffice

import (
	"context"

	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
)

// BindingInvitations is Backoffice's port to the shared invitation use case.
type BindingInvitations interface {
	Issue(ctx context.Context, actor usercmd.InvitationActor, userID string, version uint64, integration usercmd.BindingIntegration, replace bool) (usercmd.IssuedBindingInvitation, error)
	Pending(ctx context.Context, userID string) ([]usercmd.BindingInvitation, error)
	Cancel(ctx context.Context, actor usercmd.InvitationActor, userID, id string, version uint64) error
}

// BindingChannels reads or retries identity from configured transport adapters.
type BindingChannels interface {
	List() []usercmd.BindingChannel
	Get(channel string) (usercmd.BindingChannel, bool)
	Refresh(ctx context.Context, channel string) (usercmd.BindingChannel, error)
}
