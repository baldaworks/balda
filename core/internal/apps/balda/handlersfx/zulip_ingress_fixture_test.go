package handlersfx

import (
	"context"

	"github.com/baldaworks/balda/core/internal/apps/balda/commandfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/runtimecatalogcmd"
)

type fixedZulipSnapshotResolver struct{}

func (fixedZulipSnapshotResolver) ResolveEffectiveSnapshot(context.Context, commandfx.SnapshotRequest) (runtimecatalogcmd.SnapshotID, error) {
	return "snapshot-1", nil
}
