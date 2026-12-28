package webhookfx

import (
	"context"

	"github.com/baldaworks/balda/internal/apps/balda/webhookcmd"
)

type contributionAcceptor struct{ count int }

func (a *contributionAcceptor) Accept(_ context.Context, request webhookcmd.Request) (webhookcmd.Result, error) {
	a.count++
	return webhookcmd.Result{RequestID: request.RequestID, MessageID: "accepted"}, nil
}
