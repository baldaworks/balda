// Package integrations owns the application policy for managed connections.
package integrations

import (
	"context"

	"github.com/baldaworks/balda/core/internal/apps/balda/integrationcmd"
)

// Store commits a change only if the expected version still matches.
// A successful mutation returns the committed revision.
type Store interface {
	SetEnabled(ctx context.Context, change integrationcmd.SetEnabled) (integrationcmd.Revision, error)
}

// Runtime reconciles a single committed revision with its live client.
// The client owner must ignore superseded revisions, including late starts.
type Runtime interface {
	Disable(revision integrationcmd.Revision) error
	Apply(ctx context.Context, revision integrationcmd.Revision) error
}
