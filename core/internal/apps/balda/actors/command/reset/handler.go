// Package reset owns the transport-neutral fresh-lifetime command policy.
package reset

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	commandactor "github.com/baldaworks/balda/core/internal/apps/balda/actors/command"
	"github.com/baldaworks/balda/core/internal/apps/balda/commandcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliveryfmt"
	"github.com/baldaworks/balda/core/internal/apps/balda/lifetimeapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/sessionfmt"
	"github.com/baldaworks/go-actorlayer"
	actortransport "github.com/baldaworks/go-actorlayer/transport"
)

const (
	commandName             = "reset"
	operationIDPrefix       = "fresh-lifetime-command:v1:"
	detachedDeliveryTimeout = 5 * time.Second
	msgDenied               = "Only the bot owner or collaborators can use this command."
	msgConflict             = "A fresh conversation request conflicts with another session operation. No new reset was started."
	msgUnavailable          = "A fresh conversation is currently unavailable. No new reset was started."
	msgInterrupted          = "The fresh conversation outcome is unconfirmed because the request was interrupted. Check /status before retrying /reset or /new."
	msgRecoveryRequired     = "This session requires recovery before another fresh conversation can be started."
)

// LifetimeSubmitter queues a fresh local lifetime through the session FIFO.
type LifetimeSubmitter interface {
	Submit(ctx context.Context, request lifetimeapp.Request) (<-chan lifetimeapp.Completion, int, error)
}

// Handler handles the bare /reset command and its /new alias.
type Handler struct {
	lifetimes       LifetimeSubmitter
	registry        deliveryfmt.StructuredMessageRegistry
	dispatcher      actortransport.Dispatcher
	deliveryTimeout time.Duration
}

// New constructs the fresh-lifetime command handler.
func New(lifetimes LifetimeSubmitter, registry deliveryfmt.StructuredMessageRegistry, dispatcher actortransport.Dispatcher) *Handler {
	return &Handler{lifetimes: lifetimes, registry: registry, dispatcher: dispatcher, deliveryTimeout: detachedDeliveryTimeout}
}

// Name returns the canonical command name.
func (*Handler) Name() string { return commandName }

// Handle authorizes and validates the command before submitting any session work.
func (h *Handler) Handle(ctx context.Context, env actorlayer.Envelope, payload commandcmd.Payload) error {
	if !hasSessionAccess(payload) {
		return h.respondPlain(ctx, env.ID, payload, msgDenied, "fresh-lifetime-denied")
	}
	if strings.TrimSpace(payload.Args) != "" {
		return h.respondPlain(ctx, env.ID, payload, "Usage: "+usage(payload), "fresh-lifetime-usage")
	}
	if h.lifetimes == nil || strings.TrimSpace(env.ID) == "" {
		return h.respondPlain(ctx, env.ID, payload, msgUnavailable, "fresh-lifetime-unavailable")
	}

	completion, _, err := h.lifetimes.Submit(ctx, lifetimeapp.Request{
		OperationID: lifetimeOperationID(env.ID),
		SessionID:   payload.Locator.SessionID,
		Command:     commandAlias(payload.Name),
	})
	if err != nil || completion == nil {
		return h.respondPlain(ctx, env.ID, payload, msgUnavailable, "fresh-lifetime-unavailable")
	}
	completed, ok := awaitCompletion(ctx, completion)
	if !ok {
		return h.respondPlain(ctx, env.ID, payload, msgInterrupted, "fresh-lifetime-interrupted")
	}
	if completed.Result.Status == lifetimeapp.StatusReset {
		return h.respondReset(ctx, env.ID, payload, completed.Result)
	}
	message, suffix := resultMessage(completed.Result)
	return h.respondPlain(ctx, env.ID, payload, message, suffix)
}

func resultMessage(result lifetimeapp.Result) (string, string) {
	switch result.Status {
	case lifetimeapp.StatusConflict:
		return msgConflict, "fresh-lifetime-conflict"
	case lifetimeapp.StatusUnavailable:
		return msgUnavailable, "fresh-lifetime-unavailable"
	case lifetimeapp.StatusInterrupted:
		return msgInterrupted, "fresh-lifetime-interrupted"
	case lifetimeapp.StatusRecoveryRequired:
		return msgRecoveryRequired, "fresh-lifetime-recovery-required"
	default:
		return msgUnavailable, "fresh-lifetime-unavailable"
	}
}

func (h *Handler) respondReset(ctx context.Context, operationID string, payload commandcmd.Payload, result lifetimeapp.Result) error {
	deliveryCtx, cancel := h.deliveryContext(ctx)
	defer cancel()
	presentation, err := h.renderReset(deliveryCtx, payload, result)
	if err != nil {
		return actorlayer.TransientError(fmt.Errorf("render fresh lifetime command response: %w", err))
	}
	if err := commandactor.SendStructured(deliveryCtx, h.dispatcher, operationID, payload.Locator, presentation, "fresh-lifetime-reset"); err != nil {
		return actorlayer.TransientError(fmt.Errorf("send fresh lifetime command response: %w", err))
	}
	return nil
}

func (h *Handler) renderReset(ctx context.Context, payload commandcmd.Payload, result lifetimeapp.Result) (deliveryfmt.StructuredPresentation, error) {
	if h.registry == nil {
		return deliveryfmt.StructuredPresentation{}, fmt.Errorf("structured message registry is required")
	}
	if result.Activation == nil || result.Activation.SessionID != strings.TrimSpace(payload.Locator.SessionID) {
		return deliveryfmt.StructuredPresentation{}, fmt.Errorf("fresh lifetime activation receipt is invalid")
	}
	notice, err := sessionfmt.NewNotice(*result.Activation)
	if err != nil {
		return deliveryfmt.StructuredPresentation{}, fmt.Errorf("project fresh lifetime activation notice: %w", err)
	}
	typed, err := notice.Envelope()
	if err != nil {
		return deliveryfmt.StructuredPresentation{}, fmt.Errorf("encode fresh lifetime activation notice: %w", err)
	}
	transport := strings.ToLower(strings.TrimSpace(payload.Locator.ChannelType))
	return h.registry.RenderStructured(ctx, transport, sessionfmt.NoticeDescriptor.Type, typed)
}

func (h *Handler) respondPlain(ctx context.Context, operationID string, payload commandcmd.Payload, text, suffix string) error {
	deliveryCtx, cancel := h.deliveryContext(ctx)
	defer cancel()
	if err := commandactor.SendPlain(deliveryCtx, h.dispatcher, operationID, payload.Locator, text, suffix); err != nil {
		return actorlayer.TransientError(fmt.Errorf("send fresh lifetime command response: %w", err))
	}
	return nil
}

func (h *Handler) deliveryContext(ctx context.Context) (context.Context, context.CancelFunc) {
	deliveryCtx := ctx
	cancel := func() {}
	if ctx.Err() != nil {
		timeout := h.deliveryTimeout
		if timeout <= 0 {
			timeout = detachedDeliveryTimeout
		}
		deliveryCtx, cancel = context.WithTimeout(context.WithoutCancel(ctx), timeout)
	}
	return deliveryCtx, cancel
}

func awaitCompletion(ctx context.Context, completion <-chan lifetimeapp.Completion) (lifetimeapp.Completion, bool) {
	select {
	case completed, ok := <-completion:
		return completed, ok
	default:
	}

	select {
	case completed, ok := <-completion:
		return completed, ok
	case <-ctx.Done():
		// Prefer authoritative completion when cancellation and completion race.
		select {
		case completed, ok := <-completion:
			return completed, ok
		default:
			return lifetimeapp.Completion{}, false
		}
	}
}

func lifetimeOperationID(envelopeID string) string {
	digest := sha256.Sum256([]byte(strings.TrimSpace(envelopeID)))
	return operationIDPrefix + hex.EncodeToString(digest[:])
}

func commandAlias(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	if name == "new" {
		return "new"
	}
	return commandName
}

func hasSessionAccess(payload commandcmd.Payload) bool {
	return payload.Access.SessionCommands || payload.Access.Owner || payload.Access.Collaborator || payload.Access.WorkspaceMember
}

func usage(payload commandcmd.Payload) string {
	name := commandAlias(payload.Name)
	root := strings.TrimSpace(payload.Invocation.Root)
	if root == "" || root == "/" {
		return "/" + name
	}
	return root + " " + name
}
