package zulip

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/deliverycmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliveryfmt"
	"github.com/rs/zerolog"
)

var _ deliverycmd.Adapter = (*Adapter)(nil)

var (
	markdownImagePattern = regexp.MustCompile(`!\[([^\]]*)\]\(([^)]+)\)`)
	markdownLinkPattern  = regexp.MustCompile(`\[([^\]]+)\]\(([^)]+)\)`)
)

// Adapter implements channel.ChannelAdapter for the Zulip transport.
type Adapter struct {
	integrationID string
	client        *Client
	logger        zerolog.Logger

	typingMu               sync.Mutex
	typingThrottleInterval time.Duration
	typingLastSentAt       map[string]time.Time
	now                    func() time.Time
}

// NewAdapter creates a new Zulip channel adapter.
func NewAdapter(client *Client, logger zerolog.Logger) *Adapter {
	return &Adapter{
		client:           client,
		logger:           logger.With().Str("component", "balda.channel.zulip").Logger(),
		typingLastSentAt: make(map[string]time.Time),
		now:              time.Now,
	}
}

// NewManagedAdapter limits this REST client to one connection.
func NewManagedAdapter(id string, client *Client, logger zerolog.Logger) *Adapter {
	adapter := NewAdapter(client, logger)
	adapter.integrationID = id
	return adapter
}

// Deliver executes one semantic Zulip delivery operation.
func (a *Adapter) Deliver(ctx context.Context, locator deliverycmd.Locator, operation deliverycmd.Operation) (deliverycmd.Result, error) {
	if a.integrationID != "" && (locator.IntegrationID != a.integrationID || locator.ChannelType != ChannelType) {
		return deliverycmd.Result{}, deliverycmd.PermanentError(fmt.Errorf("zulip connection mismatch"))
	}
	var err error
	result := deliverycmd.Result{}
	switch operation.Kind {
	case deliverycmd.OperationPlain:
		err = a.SendPlain(ctx, locator, operation.Text)
	case deliverycmd.OperationMarkdown:
		if operation.Message != nil {
			_, err = a.sendMessage(ctx, locator, *operation.Message)
		} else {
			err = a.SendMarkdownWithFormat(ctx, locator, operation.DeliveryFormat, operation.Text)
		}
	case deliverycmd.OperationAgentReply:
		if operation.Message != nil {
			result.ProviderMessageID, err = a.sendMessage(ctx, locator, *operation.Message)
		} else {
			result.ProviderMessageID, err = a.SendAgentReplyWithProviderMessageIDAndFormat(ctx, locator, operation.DeliveryFormat, operation.Text)
		}
	case deliverycmd.OperationDraft:
		err = a.SendDraftPlain(ctx, locator, operation.DraftID, operation.Text)
	case deliverycmd.OperationTyping:
		err = a.SendTyping(ctx, locator)
	case deliverycmd.OperationProgress:
		err = a.SendProgress(ctx, locator, operation.Progress)
	default:
		err = fmt.Errorf("unsupported zulip delivery operation %q", operation.Kind)
	}
	return result, err
}

func (a *Adapter) sendMessage(ctx context.Context, locator deliverycmd.Locator, message deliveryfmt.Message) (string, error) {
	var (
		messageID int
		err       error
	)
	switch message.Name {
	case deliveryfmt.NameZulipMarkdown:
		messageID, err = a.sendWithPlainFallback(ctx, locator, message.Text, message.PlainFallback)
	case deliveryfmt.NamePlainText:
		messageID, err = a.send(ctx, locator, message.Text)
	default:
		return "", fmt.Errorf("unsupported zulip message format %q", message.Name)
	}
	if err != nil || messageID <= 0 {
		return "", err
	}
	return strconv.Itoa(messageID), nil
}

func (a *Adapter) SetTypingThrottleInterval(interval time.Duration) {
	if a == nil {
		return
	}
	a.typingMu.Lock()
	defer a.typingMu.Unlock()
	a.typingThrottleInterval = interval
}

func (a *Adapter) shouldSendTyping(locator deliverycmd.Locator) bool {
	if a == nil {
		return false
	}
	a.typingMu.Lock()
	defer a.typingMu.Unlock()
	if a.typingThrottleInterval <= 0 {
		return true
	}
	now := time.Now()
	if a.now != nil {
		now = a.now()
	}
	key := locator.SessionID
	if last, ok := a.typingLastSentAt[key]; ok && now.Sub(last) < a.typingThrottleInterval {
		return false
	}
	a.typingLastSentAt[key] = now
	return true
}

// SendPlain sends a plain text message to the locator.
func (a *Adapter) SendPlain(
	ctx context.Context,
	locator deliverycmd.Locator,
	text string,
) error {
	_, err := a.send(ctx, locator, text)
	return err
}

// SendMarkdown sends a Markdown message to the locator.
func (a *Adapter) SendMarkdown(
	ctx context.Context,
	locator deliverycmd.Locator,
	text string,
) error {
	return a.SendMarkdownWithFormat(ctx, locator, "", text)
}

// SendMarkdownWithFormat sends a Markdown message using Zulip's delivery capability.
func (a *Adapter) SendMarkdownWithFormat(
	ctx context.Context,
	locator deliverycmd.Locator,
	format deliveryfmt.DeliveryFormat,
	text string,
) error {
	if deliveryfmt.NormalizeDeliveryFormat(format) == deliveryfmt.DeliveryFormatNone {
		return a.SendPlain(ctx, locator, plainTextFallback(text))
	}
	_, err := a.sendWithPlainFallback(ctx, locator, text, plainTextFallback(text))
	return err
}

// SendAgentReply sends agent output to the locator.
func (a *Adapter) SendAgentReply(
	ctx context.Context,
	locator deliverycmd.Locator,
	text string,
) error {
	_, err := a.sendWithPlainFallback(ctx, locator, text, plainTextFallback(text))
	return err
}

// SendAgentReplyWithProviderMessageID sends agent output and returns the
// Zulip message ID as a string.
func (a *Adapter) SendAgentReplyWithProviderMessageID(
	ctx context.Context,
	locator deliverycmd.Locator,
	text string,
) (string, error) {
	return a.SendAgentReplyWithProviderMessageIDAndFormat(ctx, locator, "", text)
}

// SendAgentReplyWithProviderMessageIDAndFormat sends agent output using Zulip's delivery capability.
func (a *Adapter) SendAgentReplyWithProviderMessageIDAndFormat(
	ctx context.Context,
	locator deliverycmd.Locator,
	format deliveryfmt.DeliveryFormat,
	text string,
) (string, error) {
	if deliveryfmt.NormalizeDeliveryFormat(format) == deliveryfmt.DeliveryFormatNone {
		msgID, err := a.send(ctx, locator, plainTextFallback(text))
		if err != nil {
			return "", err
		}
		if msgID <= 0 {
			return "", nil
		}
		return strconv.Itoa(msgID), nil
	}
	msgID, err := a.sendWithPlainFallback(ctx, locator, text, plainTextFallback(text))
	if err != nil {
		return "", err
	}
	if msgID <= 0 {
		return "", nil
	}
	return strconv.Itoa(msgID), nil
}

// SendDraftPlain is a no-op for Zulip, which has no draft/edit-in-place concept.
func (a *Adapter) SendDraftPlain(
	_ context.Context,
	_ deliverycmd.Locator,
	_ int,
	_ string,
) error {
	return nil
}

// SendTyping sends a typing indicator to the locator.
func (a *Adapter) SendTyping(
	ctx context.Context,
	locator deliverycmd.Locator,
) error {
	if err := a.validateReady(); err != nil {
		return err
	}
	if !a.shouldSendTyping(locator) {
		return nil
	}
	address, ok, err := DecodeLocator(locator)
	if err != nil {
		return fmt.Errorf("decode zulip locator for typing: %w", err)
	}
	if !ok {
		return fmt.Errorf("unsupported channel type %q for zulip typing", locator.ChannelType)
	}
	switch address.Type {
	case addressTypeStream:
		return a.client.SendStreamTyping(ctx, address.StreamID, address.Topic)
	case addressTypeDM:
		return a.client.SendDirectTyping(ctx, address.UserID)
	default:
		return fmt.Errorf("unsupported zulip address type %q for typing", address.Type)
	}
}

// SendProgress renders semantic progress updates for Zulip.
func (a *Adapter) SendProgress(ctx context.Context, locator deliverycmd.Locator, progress deliverycmd.Progress) error {
	if progress.Policy.Typing {
		if err := a.SendTyping(ctx, locator); err != nil {
			a.logger.Warn().Err(err).Str("session_id", locator.SessionID).Msg("zulip typing progress sugar failed")
		}
	}
	if !progress.Visible {
		return nil
	}
	switch progress.Kind {
	case deliverycmd.ProgressStatus, deliverycmd.ProgressTechnical:
		return a.SendPlain(ctx, locator, progress.Text)
	case deliverycmd.ProgressThinking:
		return nil
	case deliverycmd.ProgressPlanUpdate:
		return a.SendPlain(ctx, locator, progress.Text)
	default:
		return fmt.Errorf("unsupported zulip progress kind %q", progress.Kind)
	}
}

func (a *Adapter) send(
	ctx context.Context,
	locator deliverycmd.Locator,
	text string,
) (int, error) {
	if err := a.validateReady(); err != nil {
		return 0, err
	}
	address, ok, err := DecodeLocator(locator)
	if err != nil {
		return 0, fmt.Errorf("decode zulip locator: %w", err)
	}
	if !ok {
		return 0, fmt.Errorf("unsupported channel type %q", locator.ChannelType)
	}
	switch address.Type {
	case addressTypeStream:
		return a.client.SendStreamMessage(ctx, address.StreamID, address.Topic, text)
	case addressTypeDM:
		return a.client.SendDirectMessage(ctx, address.UserID, text)
	default:
		return 0, fmt.Errorf("unsupported zulip address type %q", address.Type)
	}
}

func (a *Adapter) validateReady() error {
	if a == nil || a.client == nil {
		return fmt.Errorf("zulip adapter client is required")
	}
	return nil
}

func (a *Adapter) sendWithPlainFallback(
	ctx context.Context,
	locator deliverycmd.Locator,
	text string,
	plainFallback string,
) (int, error) {
	msgID, err := a.send(ctx, locator, text)
	if err == nil {
		return msgID, nil
	}
	if !isContentRejectedError(err) {
		return 0, err
	}
	fallback := strings.TrimSpace(plainFallback)
	if strings.TrimSpace(fallback) == "" || fallback == text {
		return 0, err
	}
	a.logger.Warn().Err(err).Str("session_id", locator.SessionID).Msg("zulip rejected markdown content, retrying as plain text")
	msgID, fallbackErr := a.send(ctx, locator, fallback)
	if fallbackErr != nil {
		return 0, errors.Join(
			fmt.Errorf("zulip content rejected before plain text fallback: %w", err),
			fmt.Errorf("send zulip plain text fallback after content rejection: %w", fallbackErr),
		)
	}
	return msgID, nil
}

func plainTextFallback(text string) string {
	fallback := markdownImagePattern.ReplaceAllString(text, "$1: $2")
	fallback = markdownLinkPattern.ReplaceAllString(fallback, "$1 ($2)")
	fallback = strings.ReplaceAll(fallback, "**", "")
	fallback = strings.ReplaceAll(fallback, "__", "")
	fallback = strings.ReplaceAll(fallback, "`", "")
	return strings.TrimSpace(fallback)
}
