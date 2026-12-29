package webhookfx

import (
	"context"

	webhookapi "github.com/baldaworks/balda/api/webhook"
	"github.com/baldaworks/balda/core/internal/apps/balda/webhookcmd"
)

type contributionAcceptor struct{ count int }

func (a *contributionAcceptor) Accept(_ context.Context, request webhookcmd.Request) (webhookapi.Result, error) {
	a.count++
	return webhookapi.Result{RequestID: request.RequestID, MessageID: "accepted"}, nil
}
