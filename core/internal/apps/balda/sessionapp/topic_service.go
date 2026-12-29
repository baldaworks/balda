package sessionapp

import (
	"context"
	"fmt"
	"strings"

	"github.com/baldaworks/balda/core/internal/apps/balda/deliverycmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/locatorref"
	"github.com/baldaworks/balda/core/internal/apps/balda/telegramref"
)

// TelegramTopicChannel is the minimal port needed for Telegram forum topic management.
type TelegramTopicChannel interface {
	CreateTopicLocator(ctx context.Context, origin deliverycmd.Locator, chatID int64, topicName string) (deliverycmd.Locator, error)
	CloseTopic(ctx context.Context, locator deliverycmd.Locator) error
}

// TopicService coordinates transport-specific topic locator creation and closing.
type TopicService struct {
	resolve  func(context.Context, deliverycmd.Locator) (deliverycmd.Locator, error)
	telegram TelegramTopicChannel
}

// NewTopicService creates a new TopicService.
func NewTopicService(telegram TelegramTopicChannel) *TopicService {
	return &TopicService{telegram: telegram}
}

// CreateTopic creates a topic locator for the specified transport origin.
func (s *TopicService) CreateTopic(ctx context.Context, locator deliverycmd.Locator, topicName string) (deliverycmd.Locator, error) {
	switch locator.ChannelType {
	case telegramref.ChannelType:
		if s == nil || s.telegram == nil {
			return deliverycmd.Locator{}, fmt.Errorf("telegram channel is unavailable")
		}
		address, ok, err := telegramref.DecodeLocator(locator)
		if err != nil || !ok {
			return deliverycmd.Locator{}, fmt.Errorf("invalid telegram locator: %w", err)
		}
		created, err := s.telegram.CreateTopicLocator(ctx, locator, address.ChatID, fmt.Sprintf("Balda: %s", strings.TrimSpace(topicName)))
		if err != nil {
			return deliverycmd.Locator{}, err
		}
		return s.resolveTopic(ctx, created)
	case string(deliverycmd.ChannelTypeZulip):
		streamID, ok := locatorref.ZulipStreamID(locator)
		if !ok {
			return deliverycmd.Locator{}, fmt.Errorf("could not determine stream ID from current context")
		}
		created, err := locatorref.NewZulipStreamLocator(streamID, strings.TrimSpace(topicName))
		if err != nil {
			return deliverycmd.Locator{}, err
		}
		created.IntegrationID = locator.IntegrationID
		return s.resolveTopic(ctx, created)
	default:
		return deliverycmd.Locator{}, fmt.Errorf("topic creation is not supported for transport %q", locator.ChannelType)
	}
}

// CloseTopic closes/deletes the forum topic if supported by the transport.
func (s *TopicService) CloseTopic(ctx context.Context, locator deliverycmd.Locator) error {
	switch locator.ChannelType {
	case telegramref.ChannelType:
		if s == nil || s.telegram == nil {
			return nil
		}
		return s.telegram.CloseTopic(ctx, locator)
	case string(deliverycmd.ChannelTypeZulip):
		return nil
	default:
		return nil
	}
}

// IsTopic returns true if the locator points to an existing topic thread.
func (s *TopicService) IsTopic(locator deliverycmd.Locator) bool {
	switch locator.ChannelType {
	case telegramref.ChannelType:
		address, ok, err := telegramref.DecodeLocator(locator)
		return ok && err == nil && address.TopicID > 0
	case string(deliverycmd.ChannelTypeZulip):
		_, ok := locatorref.ZulipStreamID(locator)
		return ok
	default:
		return false
	}
}

func (s *TopicService) resolveTopic(ctx context.Context, loc deliverycmd.Locator) (deliverycmd.Locator, error) {
	if loc.IntegrationID == "" {
		return loc, nil
	}
	if s == nil || s.resolve == nil {
		return deliverycmd.Locator{}, fmt.Errorf("topic session resolver is required")
	}
	return s.resolve(ctx, loc)
}
