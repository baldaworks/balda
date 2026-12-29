package handlersfx

import (
	"context"

	"github.com/baldaworks/balda/core/internal/apps/balda/commandcmd"
)

type recordingCommandIngress struct {
	requests []commandcmd.Request
}

func (r *recordingCommandIngress) PublishCommand(_ context.Context, req commandcmd.Request) error {
	r.requests = append(r.requests, req)
	return nil
}
