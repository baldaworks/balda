package deliverycmd

import (
	"fmt"
	"strings"
)

// LocatorScopeKind is the transport-neutral classification returned by a
// concrete locator codec. IntegrationID and the address identify the conversation;
// this value is descriptive policy metadata only.
type LocatorScopeKind string

const (
	// LocatorScopePersonal identifies a direct/private conversation.
	LocatorScopePersonal LocatorScopeKind = "personal"
	// LocatorScopeGroup identifies a shared group, channel, or stream. A
	// topic/thread is a locator partition, not an audience classification.
	LocatorScopeGroup LocatorScopeKind = "group"
)

// Locator identifies a delivery target without exposing transport-specific tuples.
type Locator struct {
	IntegrationID string `json:"integration_id,omitempty"`
	ChannelType   string `json:"channel_type"`
	AddressKey    string `json:"address_key"`
	AddressJSON   string `json:"address_json"`
	SessionID     string `json:"session_id"`
}

// NewLocator builds a canonical delivery locator.
func NewLocator(channelType, addressKey, addressJSON, sessionID string) (Locator, error) {
	locator := Locator{
		ChannelType: strings.TrimSpace(channelType),
		AddressKey:  strings.TrimSpace(addressKey),
		AddressJSON: strings.TrimSpace(addressJSON),
		SessionID:   strings.TrimSpace(sessionID),
	}
	if locator.ChannelType == "" {
		return Locator{}, fmt.Errorf("channel_type is required")
	}
	if locator.AddressKey == "" {
		return Locator{}, fmt.Errorf("address_key is required")
	}
	if locator.AddressJSON == "" {
		return Locator{}, fmt.Errorf("address_json is required")
	}
	if locator.SessionID == "" {
		return Locator{}, fmt.Errorf("session_id is required")
	}
	return locator, nil
}

// DeliveryActorKey returns the canonical actor key for channel delivery work.
func (locator Locator) DeliveryActorKey() string {
	channelType := strings.ToLower(strings.TrimSpace(locator.ChannelType))
	addressKey := strings.TrimSpace(locator.AddressKey)
	if channelType != "" && addressKey != "" {
		return locator.ScopedKey(channelType + ":" + addressKey)
	}
	for _, candidate := range []string{addressKey, strings.TrimSpace(locator.SessionID), channelType, "telegram"} {
		if candidate != "" {
			return locator.ScopedKey(candidate)
		}
	}
	return ""
}

// ScopedKey partitions transport-local identifiers. Empty IDs preserve existing queued work.
func (locator Locator) ScopedKey(key string) string {
	if locator.IntegrationID == "" || key == "" {
		return key
	}
	return "integration/" + locator.IntegrationID + "/" + key
}
