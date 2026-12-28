//go:build integration || e2e

package backoffice

import (
	"context"

	"github.com/baldaworks/balda/core/internal/apps/balda/deliverycmd"
)

type managementSink struct{}

func (managementSink) Deliver(context.Context, deliverycmd.Locator, deliverycmd.Operation) (deliverycmd.Result, error) {
	return deliverycmd.Result{}, nil
}
