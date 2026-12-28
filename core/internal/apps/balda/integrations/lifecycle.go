package integrations

import (
	"context"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/integrationcmd"
)

// Lifecycle coordinates durable admission changes and asynchronous activation.
type Lifecycle struct {
	store   Store
	runtime Runtime
}

func NewLifecycle(store Store, runtime Runtime) *Lifecycle {
	return &Lifecycle{store: store, runtime: runtime}
}

// SetEnabled returns the committed revision even if reconciliation failed.
// A disconnected caller cannot cancel the handoff after the write commits.
func (s *Lifecycle) SetEnabled(ctx context.Context, change integrationcmd.SetEnabled) (integrationcmd.Revision, error) {
	rev, err := s.store.SetEnabled(ctx, change)
	if err != nil {
		return integrationcmd.Revision{}, err
	}
	if !change.Enabled {
		return rev, s.runtime.Disable(rev)
	}
	apply, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return rev, s.runtime.Apply(apply, rev)
}

// Retry does not edit settings or create another connection.
func (s *Lifecycle) Retry(ctx context.Context, retry integrationcmd.Retry) error {
	return s.runtime.Apply(ctx, retry.Expected)
}
