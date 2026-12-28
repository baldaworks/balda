package webhookapp

import (
	"context"

	webhookapi "github.com/baldaworks/balda/api/webhook"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliverycmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/envelopetarget"
	"github.com/baldaworks/balda/core/internal/apps/balda/turncmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/webhookcmd"
	actortransport "github.com/baldaworks/go-actorlayer/transport"
)

type Request = webhookcmd.Request
type Result = webhookapi.Result
type TargetNotFoundError = webhookapi.TargetNotFoundError
type QueueFullError = webhookapi.QueueFullError
type DispatchFailedError = webhookapi.DispatchFailedError
type InvalidRequestError = webhookapi.InvalidRequestError

var (
	IsTargetNotFound = webhookapi.IsTargetNotFound
	IsQueueFull      = webhookapi.IsQueueFull
	IsDispatchFailed = webhookapi.IsDispatchFailed
	IsInvalidRequest = webhookapi.IsInvalidRequest
)

// TargetResolver resolves a destination reference for application policy.
type TargetResolver interface {
	ResolveTarget(ctx context.Context, target envelopetarget.Target) (envelopetarget.Resolved, error)
}

type TargetResolverFunc func(ctx context.Context, target envelopetarget.Target) (envelopetarget.Resolved, error)

func (f TargetResolverFunc) ResolveTarget(ctx context.Context, target envelopetarget.Target) (envelopetarget.Resolved, error) {
	return f(ctx, target)
}

func NewDestinationTargetResolver(resolver envelopetarget.DestinationResolver) TargetResolver {
	return destinationResolver{resolver}
}

type destinationResolver struct {
	resolver envelopetarget.DestinationResolver
}

func (r destinationResolver) ResolveTarget(ctx context.Context, target envelopetarget.Target) (envelopetarget.Resolved, error) {
	return envelopetarget.Resolve(ctx, r.resolver, target)
}

func (r destinationResolver) RestoreTarget(ctx context.Context, loc deliverycmd.Locator) (deliverycmd.Locator, error) {
	return envelopetarget.Restore(ctx, r.resolver, loc)
}

// JobPublisher is the durable JobActor publication port.
type JobPublisher interface {
	PublishWebhookJob(ctx context.Context, payload turncmd.SessionTurnPayload, routeName string, requestID string) (*actortransport.DispatchReceipt, string, error)
}

type JobPublisherFunc func(ctx context.Context, payload turncmd.SessionTurnPayload, routeName string, requestID string) (*actortransport.DispatchReceipt, string, error)

func (f JobPublisherFunc) PublishWebhookJob(ctx context.Context, payload turncmd.SessionTurnPayload, routeName string, requestID string) (*actortransport.DispatchReceipt, string, error) {
	return f(ctx, payload, routeName, requestID)
}
