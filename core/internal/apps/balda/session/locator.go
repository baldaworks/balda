package session

import (
	"context"
	"fmt"
	"strings"

	"github.com/baldaworks/balda/core/internal/apps/balda/deliverycmd"
	baldastate "github.com/baldaworks/balda/core/internal/apps/balda/state"
	"github.com/google/uuid"
)

type SessionLocator = deliverycmd.Locator

// NewSessionLocator builds a canonical session locator.
func NewSessionLocator(channelType, addressKey, addressJSON, sessionID string) (SessionLocator, error) {
	return deliverycmd.NewLocator(channelType, addressKey, addressJSON, sessionID)
}

// LocatorFromRecord reconstructs a session locator from persisted metadata.
func LocatorFromRecord(record baldastate.SessionRecord) (SessionLocator, error) {
	loc, err := NewSessionLocator(record.ChannelType, record.AddressKey, record.AddressJSON, record.SessionID)
	loc.IntegrationID = record.IntegrationID
	return loc, err
}

// ResolveLocator preserves imported session IDs. For a new address, concurrent
// first messages and commands must agree on one ID even before the first write.
func (m *Manager) ResolveLocator(ctx context.Context, loc SessionLocator) (SessionLocator, error) {
	if loc.IntegrationID == "" {
		return loc, nil
	}
	if m == nil {
		return SessionLocator{}, fmt.Errorf("session manager is required")
	}
	return ResolveLocator(ctx, m.sessionStore, loc)
}

// ResolveLocator also supports passive destination selection before a manager starts.
func ResolveLocator(ctx context.Context, store baldastate.SessionStore, loc SessionLocator) (SessionLocator, error) {
	if loc.IntegrationID == "" {
		return loc, nil
	}
	id, err := uuid.Parse(loc.IntegrationID)
	if err != nil || id == uuid.Nil || id.String() != loc.IntegrationID ||
		strings.TrimSpace(loc.ChannelType) == "" || strings.TrimSpace(loc.AddressKey) == "" {
		return SessionLocator{}, fmt.Errorf("invalid integration address")
	}
	if store == nil {
		return SessionLocator{}, fmt.Errorf("session metadata store is required")
	}
	saved, found, err := store.GetByAddress(ctx, loc.IntegrationID, loc.ChannelType, loc.AddressKey)
	if err != nil {
		return SessionLocator{}, fmt.Errorf("resolve session address: %w", err)
	}
	if found {
		loc.SessionID = saved.SessionID
		return loc, nil
	}
	// A UUID namespace keeps opaque addresses out of actor and filesystem keys.
	address := fmt.Sprintf("%d:%s%s", len(loc.ChannelType), loc.ChannelType, loc.AddressKey)
	loc.SessionID = "integration-" + uuid.NewSHA1(id, []byte(address)).String()
	if _, taken, err := store.GetBySessionID(ctx, loc.SessionID); err != nil {
		return SessionLocator{}, fmt.Errorf("check session identity: %w", err)
	} else if taken {
		// A concurrent first write may have committed between the two reads.
		saved, found, err = store.GetByAddress(ctx, loc.IntegrationID, loc.ChannelType, loc.AddressKey)
		if err != nil || !found || saved.SessionID != loc.SessionID {
			return SessionLocator{}, fmt.Errorf("conflicting session identity")
		}
	}
	return loc, nil
}
