package hookcmd

import "context"

// Attempt is the allowlisted execution evidence. Correlation is a digest, never a raw event.
type Attempt struct {
	ID, EffectiveID, PluginID, Revision, Name, Digest string
	Version                                           int64
	Event                                             EventName
	Source, Correlation                               string
}

// ExecutionAudit reserves and completes durable audit entries around execution.
type ExecutionAudit interface {
	BeginHookExecution(ctx context.Context, attempt Attempt) error
	FinishHookExecution(ctx context.Context, id, outcome, bucket string) error
}
