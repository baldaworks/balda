package telegramref

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/baldaworks/balda/core/internal/apps/balda/deliverycmd"
)

const (
	telegramSessionIDPrefix = "tg"
	ChannelType             = "telegram"
)

// LocatorAddress is the Telegram-specific transport address payload.
type LocatorAddress struct {
	ChatID  int64 `json:"chat_id"`
	TopicID int   `json:"topic_id"`
}

// NewLocator builds a canonical session locator for Telegram transport.
func NewLocator(chatID int64, topicID int) deliverycmd.Locator {
	address := LocatorAddress{ChatID: chatID, TopicID: topicID}
	raw, _ := json.Marshal(address)
	channelType := ChannelType
	addressKey := fmt.Sprintf("%d:%d", chatID, topicID)
	addressJSON := string(raw)
	sessionID := fmt.Sprintf("%s-%d-%d", telegramSessionIDPrefix, chatID, topicID)

	locator, err := deliverycmd.NewLocator(channelType, addressKey, addressJSON, sessionID)
	if err != nil {
		return deliverycmd.Locator{
			ChannelType: channelType,
			AddressKey:  addressKey,
			AddressJSON: addressJSON,
			SessionID:   sessionID,
		}
	}
	return locator
}

// LocatorFromAddressKey rebuilds a canonical Telegram locator from "<chat_id>:<topic_id>".
func LocatorFromAddressKey(addressKey string) (deliverycmd.Locator, error) {
	trimmed := strings.TrimSpace(addressKey)
	chatPart, topicPart, ok := strings.Cut(trimmed, ":")
	if !ok {
		return deliverycmd.Locator{}, fmt.Errorf("telegram address key %q must be <chat_id>:<topic_id>", addressKey)
	}
	chatID, err := strconv.ParseInt(strings.TrimSpace(chatPart), 10, 64)
	if err != nil {
		return deliverycmd.Locator{}, fmt.Errorf("parse telegram chat_id from %q: %w", addressKey, err)
	}
	topicID, err := strconv.Atoi(strings.TrimSpace(topicPart))
	if err != nil {
		return deliverycmd.Locator{}, fmt.Errorf("parse telegram topic_id from %q: %w", addressKey, err)
	}
	return NewLocator(chatID, topicID), nil
}

// DecodeLocator decodes a Telegram locator payload from canonical session locator fields.
func DecodeLocator(locator deliverycmd.Locator) (LocatorAddress, bool, error) {
	if strings.TrimSpace(locator.ChannelType) != ChannelType {
		return LocatorAddress{}, false, nil
	}

	var address LocatorAddress
	if err := json.Unmarshal([]byte(locator.AddressJSON), &address); err != nil {
		return LocatorAddress{}, true, fmt.Errorf("decode telegram address: %w", err)
	}
	return address, true, nil
}

// ClassifyLocatorScope classifies a Telegram locator without changing its
// exact locator-key isolation boundary. Positive chat IDs are direct chats;
// negative chat IDs are shared groups/channels. A zero chat ID is invalid.
func ClassifyLocatorScope(locator deliverycmd.Locator) (deliverycmd.LocatorScopeKind, error) {
	address, ok, err := DecodeLocator(locator)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", fmt.Errorf("locator channel type %q is not Telegram", locator.ChannelType)
	}
	switch {
	case address.ChatID > 0:
		return deliverycmd.LocatorScopePersonal, nil
	case address.ChatID < 0:
		return deliverycmd.LocatorScopeGroup, nil
	default:
		return "", fmt.Errorf("telegram locator chat_id must be non-zero")
	}
}

// UserID returns a Telegram transport user identifier.
func UserID(userID int64) string {
	return fmt.Sprintf("%s-%d", telegramSessionIDPrefix, userID)
}

// ParseUserID decodes a canonical Telegram transport user identifier.
func ParseUserID(value string) (int64, error) {
	prefix := telegramSessionIDPrefix + "-"
	trimmed := strings.TrimSpace(value)
	if !strings.HasPrefix(trimmed, prefix) {
		return 0, fmt.Errorf("telegram user id %q must start with %q", value, prefix)
	}
	userID, err := strconv.ParseInt(strings.TrimPrefix(trimmed, prefix), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("parse telegram user id %q: %w", value, err)
	}
	if userID <= 0 {
		return 0, fmt.Errorf("telegram user id %q must be positive", value)
	}
	return userID, nil
}
