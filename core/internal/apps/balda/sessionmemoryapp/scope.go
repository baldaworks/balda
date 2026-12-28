package sessionmemoryapp

import (
	"context"
	"encoding/base64"
	"fmt"
	"strings"

	"github.com/baldaworks/balda/core/internal/apps/balda/deliverycmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/locatorref"
	"github.com/baldaworks/balda/core/sessionmemory"
	"github.com/google/uuid"
)

// This reserved channel is never accepted as an external locator.
const memoryNamespace = "balda.memory.v1"

// OriginLookup returns the permanent owner of pre-import memory (possibly
// empty) and whether the channel is now managed. Deletion never frees a key.
type OriginLookup func(ctx context.Context, channel string) (owner string, managed bool, err error)

// WithOrigins binds a live lookup so a completed import takes effect without
// rebuilding the resolver. All capture and MCP paths share this mapping.
func (r ScopeResolver) WithOrigins(lookup OriginLookup) ScopeResolver {
	r.origin = lookup
	return r
}

// Classify validates the public locator without consulting storage.
func (r ScopeResolver) Classify(locator deliverycmd.Locator) (sessionmemory.ScopeKind, error) {
	channelType := strings.TrimSpace(locator.ChannelType)
	addressKey := strings.TrimSpace(locator.AddressKey)
	if channelType == "" || channelType != locator.ChannelType || channelType == memoryNamespace || strings.Contains(channelType, ":") || channelType != strings.ToLower(channelType) ||
		addressKey == "" || addressKey != locator.AddressKey || strings.TrimSpace(locator.AddressJSON) == "" ||
		strings.TrimSpace(locator.SessionID) == "" {
		return "", sessionmemory.PermanentError(
			sessionmemory.CodeInvalidScope,
			"locator must contain canonical channel, address, address payload, and session identity",
			nil,
		)
	}
	key := locatorref.Format(locator)
	if key == "" || strings.ContainsAny(key, "\r\n\t") {
		return "", sessionmemory.PermanentError(
			sessionmemory.CodeInvalidScope,
			"locator does not have a canonical scope key",
			nil,
		)
	}
	classifier := r.classifiers[channelType]
	if classifier == nil {
		return "", sessionmemory.PermanentError(
			sessionmemory.CodeUnsupportedScope,
			fmt.Sprintf("no session-memory classifier is registered for %q", channelType),
			nil,
		)
	}
	kind, err := classifier(locator)
	if err != nil {
		return "", sessionmemory.PermanentError(
			sessionmemory.CodeUnsupportedScope,
			"locator scope classification failed closed",
			err,
		)
	}
	return scopeKindFromLocatorKind(kind)
}

// Resolve selects the exact partition before publishing an export or accessing
// memory. Queued exports retain this scope and never consult current routing.
func (r ScopeResolver) Resolve(ctx context.Context, locator deliverycmd.Locator) (sessionmemory.Scope, error) {
	kind, err := r.Classify(locator)
	if err != nil {
		return sessionmemory.Scope{}, err
	}
	key, err := r.partition(ctx, locator)
	if err != nil {
		return sessionmemory.Scope{}, err
	}
	scope := sessionmemory.Scope{Key: key, Kind: kind}
	if err := scope.Validate(); err != nil {
		return sessionmemory.Scope{}, err
	}
	return scope, nil
}

func (r ScopeResolver) partition(ctx context.Context, loc deliverycmd.Locator) (string, error) {
	var owner string
	var managed bool
	if r.origin != nil {
		var err error
		owner, managed, err = r.origin(ctx, loc.ChannelType)
		if err != nil {
			return "", sessionmemory.RetryableError(sessionmemory.CodeUnavailable, "memory origin is unavailable", err)
		}
	}
	if loc.IntegrationID == "" && !managed && owner == "" {
		return locatorref.Format(loc), nil
	}
	id, err := uuid.Parse(loc.IntegrationID)
	if err != nil || id == uuid.Nil || id.String() != loc.IntegrationID || r.origin == nil {
		return "", sessionmemory.PermanentError(sessionmemory.CodeInvalidScope, "memory requires a canonical integration identity", nil)
	}
	if owner == loc.IntegrationID {
		return locatorref.Format(loc), nil
	}
	// Raw URL encoding cannot contain the separator. The UUID is canonical.
	encode := base64.RawURLEncoding.EncodeToString
	return memoryNamespace + ":" + encode([]byte(loc.ChannelType)) + "." + id.String() + "." + encode([]byte(loc.AddressKey)), nil
}
