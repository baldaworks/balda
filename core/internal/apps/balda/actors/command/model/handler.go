// Package model owns the transport-neutral model command policy.
package model

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	commandactor "github.com/baldaworks/balda/core/internal/apps/balda/actors/command"
	"github.com/baldaworks/balda/core/internal/apps/balda/commandcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliveryfmt"
	"github.com/baldaworks/balda/core/internal/apps/balda/modelapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/modelfmt"
	"github.com/baldaworks/balda/core/internal/apps/balda/session"
	"github.com/baldaworks/go-actorlayer"
	actortransport "github.com/baldaworks/go-actorlayer/transport"
)

const (
	commandName             = "model"
	operationIDPrefix       = "model-command:v1:"
	detachedDeliveryTimeout = 5 * time.Second
	msgDenied               = "Only the bot owner or collaborators can use this command."
	msgUnavailable          = "Model control is currently unavailable. The current model was not changed."
	msgRecoveryRequired     = "This session requires recovery before its model can be changed."
	msgUnsupported          = "This provider does not support changing the model. The current model was not changed."
	msgIncompatible         = "That model is incompatible with this provider. The current model was not changed."
	msgRejected             = "The provider rejected that model. The current model was not changed."
	msgBusy                 = "This session is busy. The current model was not changed."
	msgConflict             = "The model change conflicts with another request. The current model was not changed."
)

// ModelInspector reads exact-session model state and available models without
// mutating durable metadata or provider model state.
type ModelInspector interface {
	Inspect(ctx context.Context, sessionID string) (modelfmt.Response, error)
}

// ModelSubmitter queues a model change through the session turn admission path.
type ModelSubmitter interface {
	Submit(ctx context.Context, request modelapp.Request) (<-chan modelapp.Completion, int, error)
}

// Handler handles the /model command.
type Handler struct {
	inspector       ModelInspector
	models          ModelSubmitter
	registry        deliveryfmt.StructuredMessageRegistry
	dispatcher      actortransport.Dispatcher
	deliveryTimeout time.Duration
}

// New creates a model command handler.
func New(
	inspector ModelInspector,
	models ModelSubmitter,
	registry deliveryfmt.StructuredMessageRegistry,
	dispatcher actortransport.Dispatcher,
) *Handler {
	return &Handler{
		inspector: inspector, models: models, registry: registry, dispatcher: dispatcher,
		deliveryTimeout: detachedDeliveryTimeout,
	}
}

// Name returns the canonical command name.
func (*Handler) Name() string { return commandName }

// Handle reads committed requested/active model state or queues one
// same-provider model change.
func (h *Handler) Handle(ctx context.Context, env actorlayer.Envelope, payload commandcmd.Payload) error {
	if !hasSessionAccess(payload) {
		return h.respond(ctx, env.ID, payload, msgDenied, "model-denied")
	}

	args := strings.Fields(payload.Args)
	if len(args) > 1 || len(args) == 1 && namedSelector(args[0]) {
		return h.respond(ctx, env.ID, payload, usage(payload), "model-usage")
	}
	if len(args) == 0 {
		return h.read(ctx, env.ID, payload)
	}
	return h.change(ctx, env.ID, payload, args[0])
}

func (h *Handler) read(ctx context.Context, envelopeID string, payload commandcmd.Payload) error {
	if h.inspector == nil {
		return h.respond(ctx, envelopeID, payload, msgUnavailable, "model-unavailable")
	}
	response, err := h.inspector.Inspect(ctx, payload.Locator.SessionID)
	if errors.Is(err, session.ErrRuntimeRecoveryRequired) {
		return h.respond(ctx, envelopeID, payload, msgRecoveryRequired, "model-recovery-required")
	}
	if err != nil {
		return h.respond(ctx, envelopeID, payload, msgUnavailable, "model-unavailable")
	}
	return h.respondStructured(ctx, envelopeID, payload, response, "model-current")
}

func (h *Handler) change(ctx context.Context, envelopeID string, payload commandcmd.Payload, target string) error {
	if h.models == nil || strings.TrimSpace(envelopeID) == "" {
		return h.respond(ctx, envelopeID, payload, msgUnavailable, "model-unavailable")
	}
	completion, _, err := h.models.Submit(ctx, modelapp.Request{
		OperationID: modelOperationID(envelopeID),
		SessionID:   payload.Locator.SessionID,
		Model:       target,
	})
	if err != nil {
		if errors.Is(err, modelapp.ErrConflict) {
			return h.respond(ctx, envelopeID, payload, msgConflict, "model-conflict")
		}
		return h.respond(ctx, envelopeID, payload, msgUnavailable, "model-unavailable")
	}
	if completion == nil {
		return h.respond(ctx, envelopeID, payload, msgUnavailable, "model-unavailable")
	}

	completed, ok := awaitCompletion(ctx, completion)
	if !ok {
		return h.respond(ctx, envelopeID, payload, msgUnavailable, "model-unavailable")
	}
	if completed.Result.Status == session.ModelChangeRecoveryRequired {
		return h.respond(ctx, envelopeID, payload, msgRecoveryRequired, "model-recovery-required")
	}
	if completed.Err != nil {
		return h.respond(ctx, envelopeID, payload, msgUnavailable, "model-unavailable")
	}
	if response, suffix, ok := structuredChangeResponse(completed.Result); ok {
		return h.respondStructured(ctx, envelopeID, payload, response, suffix)
	}
	text, suffix := resultMessage(completed.Result)
	return h.respond(ctx, envelopeID, payload, text, suffix)
}

func structuredChangeResponse(result session.ModelChangeResult) (modelfmt.Response, string, bool) {
	effectiveModel := strings.TrimSpace(result.EffectiveModel)
	if effectiveModel == "" {
		return modelfmt.Response{}, "", false
	}
	var outcome, suffix string
	switch result.Status {
	case session.ModelChangeChangedLive:
		outcome, suffix = modelfmt.OutcomeChangedLive, "model-changed-live"
	case session.ModelChangeChangedReplacement:
		outcome, suffix = modelfmt.OutcomeChangedReplacement, "model-changed-replacement"
	default:
		return modelfmt.Response{}, "", false
	}
	return modelfmt.Response{Change: &modelfmt.ChangeResult{
		Outcome: outcome, EffectiveModel: effectiveModel, ContextPreserved: true,
	}}, suffix, true
}

func resultMessage(result session.ModelChangeResult) (string, string) {
	switch result.Status {
	case session.ModelChangeChangedLive, session.ModelChangeChangedReplacement:
		return msgUnavailable, "model-unavailable"
	case session.ModelChangeUnsupported:
		return msgUnsupported, "model-unsupported"
	case session.ModelChangeIncompatible:
		return msgIncompatible, "model-incompatible"
	case session.ModelChangeRejected:
		return msgRejected, "model-rejected"
	case session.ModelChangeBusy:
		return msgBusy, "model-busy"
	case session.ModelChangeConflict:
		return msgConflict, "model-conflict"
	case session.ModelChangeUnavailable:
		return msgUnavailable, "model-unavailable"
	case session.ModelChangeRecoveryRequired:
		return msgRecoveryRequired, "model-recovery-required"
	}
	return msgUnavailable, "model-unavailable"
}

func (h *Handler) respond(ctx context.Context, operationID string, payload commandcmd.Payload, text, suffix string) error {
	deliveryCtx, cancel := h.responseContext(ctx)
	defer cancel()
	if err := commandactor.SendPlain(deliveryCtx, h.dispatcher, operationID, payload.Locator, text, suffix); err != nil {
		return actorlayer.TransientError(fmt.Errorf("send model command response: %w", err))
	}
	return nil
}

func (h *Handler) respondStructured(
	ctx context.Context,
	operationID string,
	payload commandcmd.Payload,
	response modelfmt.Response,
	suffix string,
) error {
	if err := modelfmt.Validate(response); err != nil {
		return actorlayer.TransientError(fmt.Errorf("validate model command response: %w", err))
	}
	if h.registry == nil {
		return actorlayer.TransientError(errors.New("structured message registry is required"))
	}
	envelope := deliveryfmt.StructuredEnvelope[modelfmt.Response]{
		Descriptor: modelfmt.ResponseDescriptor, Body: response,
	}
	transport := strings.ToLower(strings.TrimSpace(payload.Locator.ChannelType))
	presentation, err := h.registry.RenderStructured(ctx, transport, modelfmt.ResponseDescriptor.Type, envelope)
	if err != nil {
		return actorlayer.TransientError(fmt.Errorf("render model command response: %w", err))
	}
	if strings.TrimSpace(presentation.Text) == "" {
		return actorlayer.TransientError(errors.New("render model command response: empty presentation"))
	}
	deliveryCtx, cancel := h.responseContext(ctx)
	defer cancel()
	if err := commandactor.SendStructured(deliveryCtx, h.dispatcher, operationID, payload.Locator, presentation, suffix); err != nil {
		return actorlayer.TransientError(fmt.Errorf("send model command response: %w", err))
	}
	return nil
}

func (h *Handler) responseContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if ctx.Err() != nil {
		timeout := h.deliveryTimeout
		if timeout <= 0 {
			timeout = detachedDeliveryTimeout
		}
		return context.WithTimeout(context.WithoutCancel(ctx), timeout)
	}
	return ctx, func() {}
}

func awaitCompletion(ctx context.Context, completion <-chan modelapp.Completion) (modelapp.Completion, bool) {
	select {
	case completed, ok := <-completion:
		return completed, ok
	default:
	}

	select {
	case completed, ok := <-completion:
		return completed, ok
	case <-ctx.Done():
		// A completion that became ready with cancellation is authoritative. The
		// final non-blocking read removes select's randomized tie-breaking.
		select {
		case completed, ok := <-completion:
			return completed, ok
		default:
			return modelapp.Completion{}, false
		}
	}
}

func modelOperationID(envelopeID string) string {
	digest := sha256.Sum256([]byte(envelopeID))
	return operationIDPrefix + hex.EncodeToString(digest[:])
}

func hasSessionAccess(payload commandcmd.Payload) bool {
	return payload.Access.SessionCommands || payload.Access.Owner || payload.Access.Collaborator || payload.Access.WorkspaceMember
}

func namedSelector(target string) bool {
	return strings.Contains(target, "=") || strings.HasPrefix(target, "--")
}

func usage(payload commandcmd.Payload) string {
	root := strings.TrimSpace(payload.Invocation.Root)
	if root == "" || root == "/" {
		return "Usage: /model [model-id]"
	}
	return "Usage: " + root + " model [model-id]"
}
