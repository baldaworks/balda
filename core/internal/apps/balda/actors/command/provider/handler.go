// Package provider owns the transport-neutral /provider command policy.
package provider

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
	"github.com/baldaworks/balda/core/internal/apps/balda/providerapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/session"
	"github.com/baldaworks/go-actorlayer"
	actortransport "github.com/baldaworks/go-actorlayer/transport"
)

const (
	commandName             = "provider"
	operationIDPrefix       = "provider-command:v1:"
	detachedDeliveryTimeout = 5 * time.Second
	sessionRecoveryRequired = "recovery_required"
	sessionRecoveryReady    = "ready"
	msgDenied               = "Only the bot owner or collaborators can use this command."
	msgUnavailable          = "Provider control is currently unavailable. The current provider was not changed."
	msgRecoveryRequired     = "This session requires recovery before its provider can be changed."
	msgUnsupported          = "Provider switching is not supported for this session. The current provider was not changed."
	msgIncompatible         = "Conversation context is incompatible with provider fast-forward. The current provider was not changed."
	msgBusy                 = "This session is busy. The current provider was not changed."
	msgConflict             = "The provider change conflicts with another request. The current provider was not changed."
)

// SessionReader reads committed session metadata without restoring a runtime.
type SessionReader interface {
	GetSessionInfo(ctx context.Context, sessionID string) (session.TopicSessionInfo, error)
}

// ProviderSubmitter queues a provider switch through the session turn admission path.
type ProviderSubmitter interface {
	Submit(ctx context.Context, request providerapp.Request) (<-chan providerapp.Completion, int, error)
}

// Handler handles the transport-neutral /provider command.
type Handler struct {
	sessions        SessionReader
	providers       ProviderSubmitter
	dispatcher      actortransport.Dispatcher
	deliveryTimeout time.Duration
}

// New creates a provider command handler.
func New(sessions SessionReader, providers ProviderSubmitter, dispatcher actortransport.Dispatcher) *Handler {
	return &Handler{
		sessions: sessions, providers: providers, dispatcher: dispatcher,
		deliveryTimeout: detachedDeliveryTimeout,
	}
}

// Name returns the canonical command name.
func (*Handler) Name() string { return commandName }

// Handle reads committed provider metadata or queues one provider switch.
func (h *Handler) Handle(ctx context.Context, env actorlayer.Envelope, payload commandcmd.Payload) error {
	if !hasSessionAccess(payload) {
		return h.respond(ctx, env.ID, payload, msgDenied, "provider-denied")
	}

	args := strings.Fields(payload.Args)
	if len(args) > 1 || (len(args) == 1 && namedSelector(args[0])) {
		return h.respond(ctx, env.ID, payload, usage(payload), "provider-usage")
	}
	if len(args) == 0 {
		return h.read(ctx, env.ID, payload)
	}
	return h.switchProvider(ctx, env.ID, payload, args[0])
}

func (h *Handler) read(ctx context.Context, envelopeID string, payload commandcmd.Payload) error {
	if h.sessions == nil {
		return h.respond(ctx, envelopeID, payload, msgUnavailable, "provider-unavailable")
	}
	info, err := h.sessions.GetSessionInfo(ctx, payload.Locator.SessionID)
	if errors.Is(err, session.ErrRuntimeRecoveryRequired) {
		return h.respond(ctx, envelopeID, payload, msgRecoveryRequired, "provider-recovery-required")
	}
	if err != nil {
		return h.respond(ctx, envelopeID, payload, msgUnavailable, "provider-unavailable")
	}
	if strings.EqualFold(strings.TrimSpace(info.Status), sessionRecoveryRequired) ||
		(info.Recovery != "" && !strings.EqualFold(strings.TrimSpace(info.Recovery), sessionRecoveryReady)) {
		return h.respond(ctx, envelopeID, payload, msgRecoveryRequired, "provider-recovery-required")
	}
	return h.respond(ctx, envelopeID, payload, providerStateMessage(info), "provider-current")
}

func providerStateMessage(info session.TopicSessionInfo) string {
	pid := strings.TrimSpace(info.ProviderID)
	if pid == "" {
		pid = "unknown"
	}
	model := strings.TrimSpace(info.Model)
	if model == "" {
		model = "unknown"
	}
	if outcome := strings.TrimSpace(info.Outcome); outcome != "" {
		return fmt.Sprintf("Provider: %s.\nModel: %s.\nContext state: %s.", pid, model, outcome)
	}
	return fmt.Sprintf("Provider: %s.\nModel: %s.", pid, model)
}

func (h *Handler) switchProvider(ctx context.Context, envelopeID string, payload commandcmd.Payload, target string) error {
	if h.providers == nil || strings.TrimSpace(envelopeID) == "" {
		return h.respond(ctx, envelopeID, payload, msgUnavailable, "provider-unavailable")
	}
	completion, _, err := h.providers.Submit(ctx, providerapp.Request{
		OperationID: providerOperationID(envelopeID),
		SessionID:   payload.Locator.SessionID,
		ProviderID:  target,
	})
	if err != nil {
		if errors.Is(err, providerapp.ErrConflict) {
			return h.respond(ctx, envelopeID, payload, msgConflict, "provider-conflict")
		}
		return h.respond(ctx, envelopeID, payload, msgUnavailable, "provider-unavailable")
	}
	if completion == nil {
		return h.respond(ctx, envelopeID, payload, msgUnavailable, "provider-unavailable")
	}

	completed, ok := awaitCompletion(ctx, completion)
	if !ok {
		return h.respond(ctx, envelopeID, payload, msgUnavailable, "provider-unavailable")
	}
	if completed.Result.Status == session.ProviderSwitchRecoveryRequired {
		return h.respond(ctx, envelopeID, payload, msgRecoveryRequired, "provider-recovery-required")
	}
	if completed.Err != nil {
		return h.respond(ctx, envelopeID, payload, msgUnavailable, "provider-unavailable")
	}
	text, suffix := resultMessage(completed.Result)
	return h.respond(ctx, envelopeID, payload, text, suffix)
}

func resultMessage(result session.ProviderSwitchResult) (string, string) {
	pid := strings.TrimSpace(result.ProviderID)
	model := strings.TrimSpace(result.EffectiveModel)
	switch result.Status {
	case session.ProviderSwitchSwitchedPreserved:
		if pid != "" && model != "" {
			return fmt.Sprintf("Provider switched to %s (default model: %s). Conversation context was preserved.", pid, model), "provider-switched-preserved"
		}
		if pid != "" {
			return fmt.Sprintf("Provider switched to %s. Conversation context was preserved.", pid), "provider-switched-preserved"
		}
	case session.ProviderSwitchSwitchedReset:
		if pid != "" && model != "" {
			return fmt.Sprintf("Provider switched to %s (default model: %s). Conversation context was reset in a fresh session epoch.", pid, model), "provider-switched-reset"
		}
		if pid != "" {
			return fmt.Sprintf("Provider switched to %s. Conversation context was reset in a fresh session epoch.", pid), "provider-switched-reset"
		}
	case session.ProviderSwitchUnchanged:
		if pid != "" {
			return fmt.Sprintf("Provider is already %s. No change was made.", pid), "provider-unchanged"
		}
	case session.ProviderSwitchUnsupported:
		return msgUnsupported, "provider-unsupported"
	case session.ProviderSwitchIncompatible:
		return msgIncompatible, "provider-incompatible"
	case session.ProviderSwitchBusy:
		return msgBusy, "provider-busy"
	case session.ProviderSwitchConflict:
		return msgConflict, "provider-conflict"
	case session.ProviderSwitchUnavailable:
		return msgUnavailable, "provider-unavailable"
	case session.ProviderSwitchRecoveryRequired:
		return msgRecoveryRequired, "provider-recovery-required"
	}
	return msgUnavailable, "provider-unavailable"
}

func (h *Handler) respond(ctx context.Context, operationID string, payload commandcmd.Payload, text, suffix string) error {
	deliveryCtx := ctx
	cancel := func() {}
	if ctx.Err() != nil {
		timeout := h.deliveryTimeout
		if timeout <= 0 {
			timeout = detachedDeliveryTimeout
		}
		deliveryCtx, cancel = context.WithTimeout(context.WithoutCancel(ctx), timeout)
	}
	defer cancel()
	if err := commandactor.SendPlain(deliveryCtx, h.dispatcher, operationID, payload.Locator, text, suffix); err != nil {
		return actorlayer.TransientError(fmt.Errorf("send provider command response: %w", err))
	}
	return nil
}

func awaitCompletion(ctx context.Context, completion <-chan providerapp.Completion) (providerapp.Completion, bool) {
	select {
	case completed, ok := <-completion:
		return completed, ok
	default:
	}

	select {
	case completed, ok := <-completion:
		return completed, ok
	case <-ctx.Done():
		select {
		case completed, ok := <-completion:
			return completed, ok
		default:
			return providerapp.Completion{}, false
		}
	}
}

func providerOperationID(envelopeID string) string {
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
		return "Usage: /provider [provider-id]"
	}
	return "Usage: " + root + " provider [provider-id]"
}
