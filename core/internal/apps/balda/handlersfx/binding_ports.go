package handlersfx

import (
	"context"

	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
)

type bindingInvitationAdmitter interface {
	Consume(ctx context.Context, proof usercmd.BindingProof) (string, error)
}

type bindingChannelRegistry interface {
	Get(channel string) (usercmd.BindingChannel, bool)
	Register(info usercmd.BindingChannel) error
	Refresh(ctx context.Context, channel string) (usercmd.BindingChannel, error)
}
