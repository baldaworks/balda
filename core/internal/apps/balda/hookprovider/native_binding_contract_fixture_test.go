package hookprovider

import (
	"context"

	"github.com/baldaworks/balda/core/internal/apps/balda/hookcmd"
)

type runnerFunc func(context.Context, hookcmd.Event) (hookcmd.Result, error)

func (f runnerFunc) Run(ctx context.Context, event hookcmd.Event) (hookcmd.Result, error) {
	return f(ctx, event)
}
