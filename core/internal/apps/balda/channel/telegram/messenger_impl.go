package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/deliverycmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliveryfmt"
	"github.com/baldaworks/balda/core/internal/apps/balda/redaction"
	"github.com/baldaworks/balda/core/internal/apps/balda/telegramfmt"
	openapi_types "github.com/oapi-codegen/runtime/types"
	"github.com/rs/zerolog"
	"github.com/tgbotkit/client"
	"github.com/tgbotkit/runtime/respond"
)

const telegramSendTimeout = 30 * time.Second

// Messenger handles all Telegram message sending for Balda.
type Messenger struct {
	client                 client.ClientWithResponsesInterface
	responder              *respond.Responder
	logger                 zerolog.Logger
	telegramFormattingMode string
}

type richDeliveryError struct {
	err      error
	fallback bool
}

func (e *richDeliveryError) Error() string {
	if e == nil || e.err == nil {
		return ""
	}
	return e.err.Error()
}

func (e *richDeliveryError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.err
}

type redactedTransportError struct {
	cause   error
	message string
}

func (e *redactedTransportError) Error() string {
	if e == nil {
		return ""
	}
	return e.message
}

func (e *redactedTransportError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.cause
}

// Bot API transport errors can embed the credential in their request URL.
// Keep only safe cancellation sentinels in the returned error chain.
func safeTelegramError(err error) error {
	if err == nil {
		return nil
	}
	safe := &redactedTransportError{message: redaction.Secrets(err.Error())}
	switch {
	case errors.Is(err, context.Canceled):
		safe.cause = context.Canceled
	case errors.Is(err, context.DeadlineExceeded):
		safe.cause = context.DeadlineExceeded
	}
	return safe
}

func richTransportError(action string, chatID int64, err error) error {
	return &richDeliveryError{err: telegramTransportError(action, chatID, err)}
}

func richNoResponseError(action string, chatID int64) error {
	return &richDeliveryError{err: telegramNoResponseError(action, chatID)}
}

func richFallbackError(action string, chatID int64, description string) error {
	return &richDeliveryError{
		err:      telegramHTTPError(action, chatID, http.StatusBadRequest, description),
		fallback: richFormattingRejected(description),
	}
}

func richFormattingRejected(description string) bool {
	description = strings.ToLower(strings.TrimSpace(description))
	if description == "" {
		return false
	}
	if strings.Contains(description, "can't parse") ||
		strings.Contains(description, "cant parse") ||
		strings.Contains(description, "parse entities") ||
		strings.Contains(description, "unsupported tag") ||
		strings.Contains(description, "invalid html") ||
		strings.Contains(description, "invalid markdown") {
		return true
	}
	return strings.Contains(description, "rich message") &&
		(strings.Contains(description, "invalid") ||
			strings.Contains(description, "malformed") ||
			strings.Contains(description, "rejected") ||
			strings.Contains(description, "unsupported"))
}

func richHTTPError(action string, chatID int64, statusCode int, description string) error {
	return &richDeliveryError{err: telegramHTTPError(action, chatID, statusCode, description)}
}

func telegramTransportError(action string, chatID int64, err error) error {
	if err == nil {
		return telegramNoResponseError(action, chatID)
	}
	return deliverycmd.AmbiguousError(fmt.Errorf("%s to chat %d: %w", action, chatID, safeTelegramError(err)))
}

func telegramNoResponseError(action string, chatID int64) error {
	return deliverycmd.AmbiguousError(fmt.Errorf("%s to chat %d: no response body", action, chatID))
}

func telegramHTTPError(action string, chatID int64, statusCode int, description string) error {
	description = redaction.Secrets(description)
	message := fmt.Sprintf("%s to chat %d: telegram HTTP %d", action, chatID, statusCode)
	if description != "" {
		message += ": " + description
	}
	err := errors.New(message)
	switch {
	case ambiguousTelegramHTTPStatus(statusCode):
		return deliverycmd.AmbiguousError(err)
	case retryableTelegramHTTPStatus(statusCode):
		return deliverycmd.RetryableError(err)
	default:
		return deliverycmd.PermanentError(err)
	}
}

func ambiguousTelegramHTTPStatus(statusCode int) bool {
	return statusCode == 0 || statusCode == http.StatusRequestTimeout || statusCode >= http.StatusInternalServerError
}

func retryableTelegramHTTPStatus(statusCode int) bool {
	return statusCode == http.StatusTooEarly || statusCode == http.StatusTooManyRequests
}

// AgentReplyResult carries provider delivery metadata for a final agent reply.
type AgentReplyResult struct {
	FirstMessageID int
	LastMessageID  int
	MessageCount   int
}

// NewMessenger creates a new Messenger.
func NewMessenger(client client.ClientWithResponsesInterface, logger zerolog.Logger) *Messenger {
	return &Messenger{
		client:                 client,
		responder:              respond.New(client),
		logger:                 logger.With().Str("component", "balda.messenger").Logger(),
		telegramFormattingMode: telegramfmt.ModeRichMarkdown,
	}
}

// SetAgentReplyFormattingMode sets balda.telegram.formatting_mode.
func (m *Messenger) SetAgentReplyFormattingMode(mode string) {
	m.SetTelegramFormattingMode(mode)
}

// SetTelegramFormattingMode sets balda.telegram.formatting_mode for outbound Telegram text.
func (m *Messenger) SetTelegramFormattingMode(mode string) {
	m.telegramFormattingMode = telegramfmt.NormalizeMode(mode)
}

// TelegramFormattingMode returns the normalized configured Telegram formatting mode.
func (m *Messenger) TelegramFormattingMode() string {
	if m == nil {
		return telegramfmt.ModeRichMarkdown
	}
	return telegramfmt.NormalizeMode(m.telegramFormattingMode)
}

// SendDraftPlain sends a plain-text draft (no parse_mode).
func (m *Messenger) SendDraftPlain(ctx context.Context, chatID int64, draftID int, text string, topicID int) error {
	return m.sendDraftPlainLegacy(ctx, chatID, draftID, text, topicID)
}

func (m *Messenger) sendDraftPlainLegacy(ctx context.Context, chatID int64, draftID int, text string, topicID int) error {
	m.logger.Debug().
		Int64("chat_id", chatID).
		Int("draft_id", draftID).
		Int("draft_text_bytes", len(text)).
		Msg("sending plain draft")
	req := client.SendMessageDraftJSONRequestBody{
		ChatId:  chatID,
		DraftId: draftID,
		Text:    &text,
	}
	if topicID != 0 {
		req.MessageThreadId = &topicID
	}

	sendCtx, cancel := telegramSendContext(ctx)
	defer cancel()

	resp, err := m.client.SendMessageDraftWithResponse(sendCtx, req)
	if err != nil {
		return telegramTransportError("sending plain draft", chatID, err)
	}
	if resp == nil {
		return telegramNoResponseError("sending plain draft", chatID)
	}
	if resp.JSON400 != nil {
		return telegramHTTPError("sending plain draft", chatID, http.StatusBadRequest, resp.JSON400.Description)
	}
	if resp.JSON401 != nil {
		return telegramHTTPError("sending plain draft", chatID, http.StatusUnauthorized, resp.JSON401.Description)
	}
	if resp.JSON200 == nil {
		return telegramHTTPError("sending plain draft", chatID, resp.StatusCode(), "")
	}
	return nil
}

// SendDraftMarkdown sends a Markdown draft using the supplied Telegram formatting mode.
func (m *Messenger) SendDraftMarkdown(ctx context.Context, chatID int64, draftID int, text string, topicID int) error {
	return m.SendDraftMarkdownWithMode(ctx, chatID, draftID, text, topicID, m.TelegramFormattingMode())
}

// SendDraftMarkdownWithMode sends a Markdown draft using the supplied formatting mode without mutating messenger state.
func (m *Messenger) SendDraftMarkdownWithMode(ctx context.Context, chatID int64, draftID int, text string, topicID int, mode string) error {
	switch telegramfmt.NormalizeMode(mode) {
	case telegramfmt.ModeRichMarkdown:
		return m.sendRichDraftWithFallback(ctx, chatID, draftID, richMarkdown(text), topicID, text)
	case telegramfmt.ModeRichHTML:
		return m.sendRichDraftWithFallback(ctx, chatID, draftID, richHTML(telegramfmt.HTML(text)), topicID, telegramfmt.HTMLPlainText(text))
	case telegramfmt.ModeNone:
		return m.sendDraftPlainLegacy(ctx, chatID, draftID, text, topicID)
	default:
		return fmt.Errorf("unsupported telegram formatting mode %q", mode)
	}
}

// SendPlain sends a plain-text message.
func (m *Messenger) SendPlain(ctx context.Context, chatID int64, text string, topicID int) error {
	_, err := m.sendPlainLegacy(ctx, chatID, text, topicID)
	return err
}

// SendPlainReply sends a plain-text message as a native Telegram reply.
func (m *Messenger) SendPlainReply(ctx context.Context, chatID int64, text string, topicID, replyToMessageID int) error {
	if replyToMessageID <= 0 {
		return fmt.Errorf("reply-to message id must be positive")
	}
	req := client.SendMessageJSONRequestBody{
		ChatId: chatID,
		Text:   text,
		ReplyParameters: &client.ReplyParameters{
			MessageId: &replyToMessageID,
		},
	}
	if topicID != 0 {
		req.MessageThreadId = &topicID
	}
	sendCtx, cancel := telegramSendContext(ctx)
	defer cancel()
	resp, err := m.client.SendMessageWithResponse(sendCtx, req)
	if err != nil {
		return fmt.Errorf("sending reply to message %d in chat %d: %w", replyToMessageID, chatID, safeTelegramError(err))
	}
	if resp.JSON400 != nil {
		return fmt.Errorf("sending reply to message %d in chat %d: %s", replyToMessageID, chatID, redaction.Secrets(resp.JSON400.Description))
	}
	if resp.JSON200 == nil {
		return fmt.Errorf("sending reply to message %d in chat %d: no response body", replyToMessageID, chatID)
	}
	return nil
}

func (m *Messenger) sendPlainLegacy(ctx context.Context, chatID int64, text string, topicID int) (int, error) {
	target := respond.ChatTarget{ChatID: chatID}
	if topicID != 0 {
		target.MessageThreadID = &topicID
	}
	sendCtx, cancel := telegramSendContext(ctx)
	defer cancel()

	msg, err := m.responder.SendText(sendCtx, target, text)
	if err != nil {
		return 0, fmt.Errorf("sending message to chat %d: %w", chatID, safeTelegramError(err))
	}
	if msg == nil {
		return 0, nil
	}
	return msg.MessageId, nil
}

// SendMarkdown sends Markdown using the configured current Telegram mode.
func (m *Messenger) SendMarkdown(ctx context.Context, chatID int64, text string, topicID int) error {
	return m.SendMarkdownWithMode(ctx, chatID, text, topicID, m.TelegramFormattingMode())
}

// SendMarkdownWithMode sends Markdown using the supplied formatting mode without mutating messenger state.
func (m *Messenger) SendMarkdownWithMode(ctx context.Context, chatID int64, text string, topicID int, mode string) error {
	switch telegramfmt.NormalizeMode(mode) {
	case telegramfmt.ModeRichMarkdown:
		_, err := m.sendRichMessageWithFallback(ctx, chatID, richMarkdown(text), topicID, func(ctx context.Context) (int, error) {
			return m.sendPlainLegacy(ctx, chatID, text, topicID)
		})
		return err
	case telegramfmt.ModeRichHTML:
		_, err := m.sendRichMessageWithFallback(ctx, chatID, richHTML(telegramfmt.HTML(text)), topicID, func(ctx context.Context) (int, error) {
			return m.sendPlainLegacy(ctx, chatID, telegramfmt.HTMLPlainText(text), topicID)
		})
		return err
	case telegramfmt.ModeNone:
		_, err := m.sendPlainLegacy(ctx, chatID, text, topicID)
		return err
	default:
		return fmt.Errorf("unsupported telegram formatting mode %q", mode)
	}
}

// SendAgentReply sends final model output with balda.telegram.formatting_mode.
func (m *Messenger) SendAgentReply(ctx context.Context, chatID int64, text string, topicID int) error {
	_, err := m.SendAgentReplyWithResult(ctx, chatID, text, topicID)
	return err
}

// SendAgentReplyWithResult sends final model output and returns provider message metadata.
func (m *Messenger) SendAgentReplyWithResult(ctx context.Context, chatID int64, text string, topicID int) (AgentReplyResult, error) {
	return m.SendAgentReplyWithResultAndMode(ctx, chatID, text, topicID, m.TelegramFormattingMode())
}

// SendAgentReplyWithResultAndMode sends final model output using the supplied formatting mode without mutating messenger state.
func (m *Messenger) SendAgentReplyWithResultAndMode(ctx context.Context, chatID int64, text string, topicID int, mode string) (AgentReplyResult, error) {
	message, err := telegramMessageForMode(text, mode)
	if err != nil {
		return AgentReplyResult{}, err
	}
	return m.SendAgentReplyMessageWithResult(ctx, chatID, message, topicID)
}

// SendAgentReplyMessageWithResult sends one registry-formatted Telegram message.
func (m *Messenger) SendAgentReplyMessageWithResult(ctx context.Context, chatID int64, message deliveryfmt.Message, topicID int) (AgentReplyResult, error) {
	switch message.Name {
	case deliveryfmt.NameTelegramRichHTML:
		messageID, err := m.sendRichMessageWithFallback(ctx, chatID, richHTML(message.Text), topicID, func(ctx context.Context) (int, error) {
			return m.sendPlainLegacy(ctx, chatID, message.PlainFallback, topicID)
		})
		if err != nil {
			return AgentReplyResult{}, err
		}
		return AgentReplyResult{FirstMessageID: messageID, LastMessageID: messageID, MessageCount: 1}, nil
	case deliveryfmt.NameTelegramRichMarkdown:
		messageID, err := m.sendRichMessageWithFallback(ctx, chatID, richMarkdown(message.Text), topicID, func(ctx context.Context) (int, error) {
			return m.sendPlainLegacy(ctx, chatID, message.PlainFallback, topicID)
		})
		if err != nil {
			return AgentReplyResult{}, err
		}
		return AgentReplyResult{FirstMessageID: messageID, LastMessageID: messageID, MessageCount: 1}, nil
	case deliveryfmt.NamePlainText:
		messageID, err := m.sendPlainLegacy(ctx, chatID, message.Text, topicID)
		if err != nil {
			return AgentReplyResult{}, err
		}
		return AgentReplyResult{FirstMessageID: messageID, LastMessageID: messageID, MessageCount: 1}, nil
	default:
		return AgentReplyResult{}, fmt.Errorf("unsupported telegram message format %q", message.Name)
	}
}

func telegramMessageForMode(text, mode string) (deliveryfmt.Message, error) {
	switch telegramfmt.NormalizeMode(mode) {
	case telegramfmt.ModeRichMarkdown:
		return deliveryfmt.Message{Name: deliveryfmt.NameTelegramRichMarkdown, Text: text, PlainFallback: text}, nil
	case telegramfmt.ModeRichHTML:
		return deliveryfmt.Message{
			Name:          deliveryfmt.NameTelegramRichHTML,
			Text:          telegramfmt.HTML(text),
			PlainFallback: telegramfmt.HTMLPlainText(text),
		}, nil
	case telegramfmt.ModeNone:
		return deliveryfmt.Message{Name: deliveryfmt.NamePlainText, Text: text, PlainFallback: text}, nil
	default:
		return deliveryfmt.Message{}, fmt.Errorf("unsupported telegram formatting mode %q", mode)
	}
}

func (m *Messenger) SendAgentReplyLastMessageIDAndMode(ctx context.Context, chatID int64, text string, topicID int, mode string) (int, error) {
	result, err := m.SendAgentReplyWithResultAndMode(ctx, chatID, text, topicID, mode)
	if err != nil {
		return 0, err
	}
	return result.LastMessageID, nil
}

// SendAgentReplyMessageLastMessageID sends one registry-formatted message.
func (m *Messenger) SendAgentReplyMessageLastMessageID(ctx context.Context, chatID int64, message deliveryfmt.Message, topicID int) (int, error) {
	result, err := m.SendAgentReplyMessageWithResult(ctx, chatID, message, topicID)
	if err != nil {
		return 0, err
	}
	return result.LastMessageID, nil
}

func (m *Messenger) SendPhotoByFileID(ctx context.Context, chatID int64, fileID, caption string, topicID int) error {
	req := client.SendPhotoJSONRequestBody{
		ChatId: chatID,
		Photo:  strings.TrimSpace(fileID),
	}
	if trimmed := strings.TrimSpace(caption); trimmed != "" {
		req.Caption = &trimmed
	}
	if topicID != 0 {
		req.MessageThreadId = &topicID
	}
	sendCtx, cancel := telegramSendContext(ctx)
	defer cancel()
	resp, err := m.client.SendPhotoWithResponse(sendCtx, req)
	if err != nil {
		return telegramTransportError("sending photo", chatID, err)
	}
	if resp == nil {
		return telegramNoResponseError("sending photo", chatID)
	}
	if resp.JSON400 != nil {
		return telegramHTTPError("sending photo", chatID, http.StatusBadRequest, resp.JSON400.Description)
	}
	if resp.JSON401 != nil {
		return telegramHTTPError("sending photo", chatID, http.StatusUnauthorized, resp.JSON401.Description)
	}
	if resp.JSON200 == nil {
		return telegramHTTPError("sending photo", chatID, resp.StatusCode(), "")
	}
	return nil
}

func (m *Messenger) SendDocumentByFileID(ctx context.Context, chatID int64, fileID, caption, _ string, topicID int) error {
	req := client.SendDocumentJSONRequestBody{
		ChatId:   chatID,
		Document: strings.TrimSpace(fileID),
	}
	if trimmed := strings.TrimSpace(caption); trimmed != "" {
		req.Caption = &trimmed
	}
	if topicID != 0 {
		req.MessageThreadId = &topicID
	}
	sendCtx, cancel := telegramSendContext(ctx)
	defer cancel()
	resp, err := m.client.SendDocumentWithResponse(sendCtx, req)
	if err != nil {
		return telegramTransportError("sending document", chatID, err)
	}
	if resp == nil {
		return telegramNoResponseError("sending document", chatID)
	}
	if resp.JSON400 != nil {
		return telegramHTTPError("sending document", chatID, http.StatusBadRequest, resp.JSON400.Description)
	}
	if resp.JSON401 != nil {
		return telegramHTTPError("sending document", chatID, http.StatusUnauthorized, resp.JSON401.Description)
	}
	if resp.JSON200 == nil {
		return telegramHTTPError("sending document", chatID, resp.StatusCode(), "")
	}
	return nil
}

func (m *Messenger) SendPhotoByPath(ctx context.Context, chatID int64, localPath, caption string, topicID int) error {
	file, err := mediaFileFromPath(localPath, filepath.Base(strings.TrimSpace(localPath)))
	if err != nil {
		return telegramTransportError("sending photo", chatID, err)
	}
	body, contentType, err := encodeMultipartPhoto(chatID, topicID, caption, file)
	if err != nil {
		return telegramTransportError("sending photo", chatID, err)
	}
	sendCtx, cancel := telegramSendContext(ctx)
	defer cancel()
	resp, err := m.client.SendPhotoWithBodyWithResponse(sendCtx, contentType, body)
	if err != nil {
		return telegramTransportError("sending photo", chatID, err)
	}
	if resp == nil {
		return telegramNoResponseError("sending photo", chatID)
	}
	if resp.JSON400 != nil {
		return telegramHTTPError("sending photo", chatID, http.StatusBadRequest, resp.JSON400.Description)
	}
	if resp.JSON401 != nil {
		return telegramHTTPError("sending photo", chatID, http.StatusUnauthorized, resp.JSON401.Description)
	}
	if resp.JSON200 == nil {
		return telegramHTTPError("sending photo", chatID, resp.StatusCode(), "")
	}
	return nil
}

func (m *Messenger) SendDocumentByPath(ctx context.Context, chatID int64, localPath, caption, fileName, _ string, topicID int) error {
	file, err := mediaFileFromPath(localPath, fileName)
	if err != nil {
		return telegramTransportError("sending document", chatID, err)
	}
	body, contentType, err := encodeMultipartDocument(chatID, topicID, caption, file)
	if err != nil {
		return telegramTransportError("sending document", chatID, err)
	}
	sendCtx, cancel := telegramSendContext(ctx)
	defer cancel()
	resp, err := m.client.SendDocumentWithBodyWithResponse(sendCtx, contentType, body)
	if err != nil {
		return telegramTransportError("sending document", chatID, err)
	}
	if resp == nil {
		return telegramNoResponseError("sending document", chatID)
	}
	if resp.JSON400 != nil {
		return telegramHTTPError("sending document", chatID, http.StatusBadRequest, resp.JSON400.Description)
	}
	if resp.JSON401 != nil {
		return telegramHTTPError("sending document", chatID, http.StatusUnauthorized, resp.JSON401.Description)
	}
	if resp.JSON200 == nil {
		return telegramHTTPError("sending document", chatID, resp.StatusCode(), "")
	}
	return nil
}

func mediaFileFromPath(localPath, fileName string) (openapi_types.File, error) {
	var file openapi_types.File
	path := strings.TrimSpace(localPath)
	if path == "" {
		return file, fmt.Errorf("local path is required")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return file, err
	}
	name := strings.TrimSpace(fileName)
	if name == "" {
		name = filepath.Base(path)
	}
	file.InitFromBytes(data, name)
	return file, nil
}

func encodeMultipartPhoto(chatID int64, topicID int, caption string, file openapi_types.File) (*bytes.Buffer, string, error) {
	return encodeMultipartMedia("photo", chatID, topicID, caption, file)
}

func encodeMultipartDocument(chatID int64, topicID int, caption string, file openapi_types.File) (*bytes.Buffer, string, error) {
	return encodeMultipartMedia("document", chatID, topicID, caption, file)
}

func encodeMultipartMedia(fieldName string, chatID int64, topicID int, caption string, file openapi_types.File) (*bytes.Buffer, string, error) {
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if err := writer.WriteField("chat_id", fmt.Sprintf("%d", chatID)); err != nil {
		return nil, "", err
	}
	if topicID != 0 {
		if err := writer.WriteField("message_thread_id", fmt.Sprintf("%d", topicID)); err != nil {
			return nil, "", err
		}
	}
	if trimmed := strings.TrimSpace(caption); trimmed != "" {
		if err := writer.WriteField("caption", trimmed); err != nil {
			return nil, "", err
		}
	}
	part, err := writer.CreateFormFile(fieldName, file.Filename())
	if err != nil {
		return nil, "", err
	}
	reader, err := file.Reader()
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = reader.Close() }()
	if _, err := io.Copy(part, reader); err != nil {
		return nil, "", err
	}
	if err := writer.Close(); err != nil {
		return nil, "", err
	}
	return &body, writer.FormDataContentType(), nil
}

// SendAgentReplyWithInlineKeyboardLastMessageIDAndMode sends a single final
// reply with Telegram-native controls. If Telegram rejects the controlled
// message, it retries with a self-contained text fallback.
func (m *Messenger) SendAgentReplyWithInlineKeyboardLastMessageIDAndMode(
	ctx context.Context,
	chatID int64,
	text string,
	topicID int,
	mode string,
	keyboard client.InlineKeyboardMarkup,
	fallbackText string,
) (int, error) {
	message, err := telegramMessageForMode(text, mode)
	if err != nil {
		return 0, err
	}
	return m.SendAgentReplyMessageWithInlineKeyboardLastMessageID(ctx, chatID, message, topicID, keyboard, fallbackText)
}

// SendAgentReplyMessageWithInlineKeyboardLastMessageID sends a typed message
// with controls and performs one parse-mode-free fallback only when Telegram
// explicitly rejects rich formatting.
func (m *Messenger) SendAgentReplyMessageWithInlineKeyboardLastMessageID(
	ctx context.Context,
	chatID int64,
	message deliveryfmt.Message,
	topicID int,
	keyboard client.InlineKeyboardMarkup,
	fallbackText string,
) (int, error) {
	messageID, err := m.sendAgentReplyMessageWithInlineKeyboard(ctx, chatID, message, topicID, keyboard)
	if err == nil {
		return messageID, nil
	}
	if !shouldFallbackRichSend(ctx, err) {
		return 0, err
	}
	m.logRichFallback(chatID, "question_controls")
	messageID, fallbackErr := m.sendPlainLegacy(ctx, chatID, fallbackText, topicID)
	if fallbackErr != nil {
		return 0, fmt.Errorf("send telegram question controls: %v; text fallback: %w", err, fallbackErr)
	}
	return messageID, nil
}

// SendEphemeralAgentReplyWithInlineKeyboardLastMessageIDAndMode sends a
// group/supergroup question visible only to receiverUserID. It deliberately
// has no public fallback.
func (m *Messenger) SendEphemeralAgentReplyWithInlineKeyboardLastMessageIDAndMode(
	ctx context.Context,
	chatID, receiverUserID int64,
	text string,
	topicID int,
	mode string,
	keyboard client.InlineKeyboardMarkup,
) (int, error) {
	message, err := telegramMessageForMode(text, mode)
	if err != nil {
		return 0, err
	}
	return m.SendEphemeralAgentReplyMessageWithInlineKeyboardLastMessageID(ctx, chatID, receiverUserID, message, topicID, keyboard)
}

// SendEphemeralAgentReplyMessageWithInlineKeyboardLastMessageID sends the
// provider's ephemeral question route as plain text because that route does
// not support Telegram rich messages.
func (m *Messenger) SendEphemeralAgentReplyMessageWithInlineKeyboardLastMessageID(
	ctx context.Context,
	chatID, receiverUserID int64,
	message deliveryfmt.Message,
	topicID int,
	keyboard client.InlineKeyboardMarkup,
) (int, error) {
	if receiverUserID <= 0 {
		return 0, fmt.Errorf("ephemeral telegram receiver is required")
	}
	text := message.PlainFallback
	if message.Name == deliveryfmt.NamePlainText {
		text = message.Text
	}
	return m.sendEphemeralMessageWithInlineKeyboard(ctx, chatID, receiverUserID, text, topicID, "", keyboard)
}

// SendEphemeralMessage sends a technical message visible only to receiverUserID.
// Provider or formatting errors are returned without a public fallback.
func (m *Messenger) SendEphemeralMessage(
	ctx context.Context,
	chatID, receiverUserID int64,
	message deliveryfmt.Message,
	topicID int,
) error {
	receiver, err := ephemeralReceiver(receiverUserID)
	if err != nil {
		return err
	}
	parameters := &client.EphemeralMessageParameters{ReceiverUserId: receiver}
	switch message.Name {
	case deliveryfmt.NameTelegramRichHTML:
		return m.sendEphemeralRichMessage(ctx, chatID, richHTML(message.Text), topicID, parameters)
	case deliveryfmt.NameTelegramRichMarkdown:
		return m.sendEphemeralRichMessage(ctx, chatID, richMarkdown(message.Text), topicID, parameters)
	case deliveryfmt.NamePlainText:
		return m.sendEphemeralPlainMessage(ctx, chatID, message.Text, topicID, parameters)
	default:
		return fmt.Errorf("unsupported telegram message format %q", message.Name)
	}
}

func ephemeralReceiver(receiverUserID int64) (int, error) {
	if receiverUserID <= 0 || int64(int(receiverUserID)) != receiverUserID {
		return 0, fmt.Errorf("ephemeral telegram receiver is invalid")
	}
	return int(receiverUserID), nil
}

func (m *Messenger) sendEphemeralPlainMessage(ctx context.Context, chatID int64, text string, topicID int, parameters *client.EphemeralMessageParameters) error {
	req := client.SendMessageJSONRequestBody{
		ChatId:                     chatID,
		Text:                       text,
		EphemeralMessageParameters: parameters,
	}
	if topicID != 0 {
		req.MessageThreadId = &topicID
	}
	sendCtx, cancel := telegramSendContext(ctx)
	defer cancel()
	resp, err := m.client.SendMessageWithResponse(sendCtx, req)
	if err != nil {
		return telegramTransportError("send ephemeral technical message", chatID, err)
	}
	if resp == nil {
		return telegramNoResponseError("send ephemeral technical message", chatID)
	}
	var result *client.Message
	if resp.JSON200 != nil {
		result = &resp.JSON200.Result
	}
	return validateEphemeralTechnicalResponse(chatID, resp.StatusCode(), result, resp.JSON400, resp.JSON401, false)
}

func (m *Messenger) sendEphemeralRichMessage(ctx context.Context, chatID int64, rich client.InputRichMessage, topicID int, parameters *client.EphemeralMessageParameters) error {
	req := client.SendRichMessageJSONRequestBody{
		ChatId:                     chatID,
		RichMessage:                rich,
		EphemeralMessageParameters: parameters,
	}
	if topicID != 0 {
		req.MessageThreadId = &topicID
	}
	sendCtx, cancel := telegramSendContext(ctx)
	defer cancel()
	resp, err := m.client.SendRichMessageWithResponse(sendCtx, req)
	if err != nil {
		return richTransportError("send ephemeral technical message", chatID, err)
	}
	if resp == nil {
		return richNoResponseError("send ephemeral technical message", chatID)
	}
	var result *client.Message
	if resp.JSON200 != nil {
		result = &resp.JSON200.Result
	}
	return validateEphemeralTechnicalResponse(chatID, resp.StatusCode(), result, resp.JSON400, resp.JSON401, true)
}

func validateEphemeralTechnicalResponse(chatID int64, statusCode int, result *client.Message, badRequest, unauthorized *client.ErrorResponse, rich bool) error {
	httpError := telegramHTTPError
	if rich {
		httpError = richHTTPError
	}
	if badRequest != nil {
		return httpError("send ephemeral technical message", chatID, http.StatusBadRequest, badRequest.Description)
	}
	if unauthorized != nil {
		return httpError("send ephemeral technical message", chatID, http.StatusUnauthorized, unauthorized.Description)
	}
	if result == nil {
		return httpError("send ephemeral technical message", chatID, statusCode, "")
	}
	if result.EphemeralMessageId == nil || *result.EphemeralMessageId <= 0 {
		return fmt.Errorf("send ephemeral technical message to chat %d: missing ephemeral message id", chatID)
	}
	return nil
}

func (m *Messenger) sendAgentReplyMessageWithInlineKeyboard(ctx context.Context, chatID int64, message deliveryfmt.Message, topicID int, keyboard client.InlineKeyboardMarkup) (int, error) {
	switch message.Name {
	case deliveryfmt.NameTelegramRichHTML:
		return m.sendRichMessageWithInlineKeyboard(ctx, chatID, richHTML(message.Text), topicID, keyboard)
	case deliveryfmt.NameTelegramRichMarkdown:
		return m.sendRichMessageWithInlineKeyboard(ctx, chatID, richMarkdown(message.Text), topicID, keyboard)
	case deliveryfmt.NamePlainText:
		return m.sendMessageWithInlineKeyboard(ctx, chatID, message.Text, topicID, "", keyboard)
	default:
		return 0, fmt.Errorf("unsupported telegram message format %q", message.Name)
	}
}

type sendRichMessageWithInlineKeyboardRequest struct {
	ChatID          int64                       `json:"chat_id"`
	RichMessage     client.InputRichMessage     `json:"rich_message"`
	MessageThreadID *int                        `json:"message_thread_id,omitempty"`
	ReplyMarkup     client.InlineKeyboardMarkup `json:"reply_markup"`
}

func (m *Messenger) sendRichMessageWithInlineKeyboard(ctx context.Context, chatID int64, rich client.InputRichMessage, topicID int, keyboard client.InlineKeyboardMarkup) (int, error) {
	request := sendRichMessageWithInlineKeyboardRequest{ChatID: chatID, RichMessage: rich, ReplyMarkup: keyboard}
	if topicID != 0 {
		request.MessageThreadID = &topicID
	}
	body, err := json.Marshal(request)
	if err != nil {
		return 0, fmt.Errorf("encode rich telegram question: %w", err)
	}
	sendCtx, cancel := telegramSendContext(ctx)
	defer cancel()
	resp, err := m.client.SendRichMessageWithBodyWithResponse(sendCtx, "application/json", bytes.NewReader(body))
	if err != nil {
		return 0, richTransportError("send rich telegram question", chatID, err)
	}
	if resp == nil {
		return 0, richNoResponseError("send rich telegram question", chatID)
	}
	if resp.JSON400 != nil {
		return 0, richFallbackError("send rich telegram question", chatID, resp.JSON400.Description)
	}
	if resp.JSON401 != nil {
		return 0, richHTTPError("send rich telegram question", chatID, http.StatusUnauthorized, resp.JSON401.Description)
	}
	if resp.JSON200 == nil {
		return 0, richHTTPError("send rich telegram question", chatID, resp.StatusCode(), "")
	}
	return resp.JSON200.Result.MessageId, nil
}

type sendMessageWithInlineKeyboardRequest struct {
	ChatID          int64                       `json:"chat_id"`
	Text            string                      `json:"text"`
	ParseMode       *string                     `json:"parse_mode,omitempty"`
	MessageThreadID *int                        `json:"message_thread_id,omitempty"`
	ReplyMarkup     client.InlineKeyboardMarkup `json:"reply_markup"`
}

type sendEphemeralMessageWithInlineKeyboardRequest struct {
	ChatID                     int64                              `json:"chat_id"`
	EphemeralMessageParameters *client.EphemeralMessageParameters `json:"ephemeral_message_parameters,omitempty"`
	Text                       string                             `json:"text"`
	ParseMode                  *string                            `json:"parse_mode,omitempty"`
	MessageThreadID            *int                               `json:"message_thread_id,omitempty"`
	ReplyMarkup                client.InlineKeyboardMarkup        `json:"reply_markup"`
}

func (m *Messenger) sendEphemeralMessageWithInlineKeyboard(ctx context.Context, chatID, receiverUserID int64, text string, topicID int, mode string, keyboard client.InlineKeyboardMarkup) (int, error) {
	receiver, err := ephemeralReceiver(receiverUserID)
	if err != nil {
		return 0, err
	}
	request := sendEphemeralMessageWithInlineKeyboardRequest{
		ChatID: chatID,
		EphemeralMessageParameters: &client.EphemeralMessageParameters{
			ReceiverUserId: receiver,
		},
		Text:        text,
		ReplyMarkup: keyboard,
	}
	if mode != "" {
		request.ParseMode = &mode
	}
	if topicID != 0 {
		request.MessageThreadID = &topicID
	}
	body, err := json.Marshal(request)
	if err != nil {
		return 0, fmt.Errorf("encode ephemeral telegram question: %w", err)
	}
	sendCtx, cancel := telegramSendContext(ctx)
	defer cancel()
	resp, err := m.client.SendMessageWithBodyWithResponse(sendCtx, "application/json", bytes.NewReader(body))
	if err != nil {
		return 0, telegramTransportError("send ephemeral telegram question", chatID, err)
	}
	if resp == nil {
		return 0, telegramNoResponseError("send ephemeral telegram question", chatID)
	}
	if resp.JSON400 != nil {
		return 0, telegramHTTPError("send ephemeral telegram question", chatID, http.StatusBadRequest, resp.JSON400.Description)
	}
	if resp.JSON401 != nil {
		return 0, telegramHTTPError("send ephemeral telegram question", chatID, http.StatusUnauthorized, resp.JSON401.Description)
	}
	if resp.JSON200 == nil {
		return 0, telegramHTTPError("send ephemeral telegram question", chatID, resp.StatusCode(), "")
	}
	if resp.JSON200.Result.EphemeralMessageId == nil || *resp.JSON200.Result.EphemeralMessageId <= 0 {
		return 0, fmt.Errorf("send ephemeral telegram question to chat %d: missing ephemeral message id", chatID)
	}
	return *resp.JSON200.Result.EphemeralMessageId, nil
}

func (m *Messenger) sendMessageWithInlineKeyboard(ctx context.Context, chatID int64, text string, topicID int, mode string, keyboard client.InlineKeyboardMarkup) (int, error) {
	request := sendMessageWithInlineKeyboardRequest{ChatID: chatID, Text: text, ReplyMarkup: keyboard}
	if mode != "" {
		request.ParseMode = &mode
	}
	if topicID != 0 {
		request.MessageThreadID = &topicID
	}
	body, err := json.Marshal(request)
	if err != nil {
		return 0, fmt.Errorf("encode telegram question: %w", err)
	}
	sendCtx, cancel := telegramSendContext(ctx)
	defer cancel()
	resp, err := m.client.SendMessageWithBodyWithResponse(sendCtx, "application/json", bytes.NewReader(body))
	if err != nil {
		return 0, telegramTransportError("send telegram question", chatID, err)
	}
	if resp == nil {
		return 0, telegramNoResponseError("send telegram question", chatID)
	}
	if resp.JSON400 != nil {
		return 0, telegramHTTPError("send telegram question", chatID, http.StatusBadRequest, resp.JSON400.Description)
	}
	if resp.JSON401 != nil {
		return 0, telegramHTTPError("send telegram question", chatID, http.StatusUnauthorized, resp.JSON401.Description)
	}
	if resp.JSON200 == nil {
		return 0, telegramHTTPError("send telegram question", chatID, resp.StatusCode(), "")
	}
	return resp.JSON200.Result.MessageId, nil
}

// ClearInlineKeyboard removes all inline controls from a Telegram message.
func (m *Messenger) ClearInlineKeyboard(ctx context.Context, chatID int64, messageID int) error {
	emptyMarkup := client.InlineKeyboardMarkup{}
	request := client.EditMessageReplyMarkupJSONRequestBody{
		ChatId:      &chatID,
		MessageId:   &messageID,
		ReplyMarkup: &emptyMarkup,
	}
	sendCtx, cancel := telegramSendContext(ctx)
	defer cancel()
	resp, err := m.client.EditMessageReplyMarkupWithResponse(sendCtx, request)
	if err != nil {
		return fmt.Errorf("clear inline keyboard from message %d: %w", messageID, safeTelegramError(err))
	}
	if resp == nil {
		return fmt.Errorf("clear inline keyboard from message %d: no response body", messageID)
	}
	if resp.JSON400 != nil {
		description := strings.TrimSpace(resp.JSON400.Description)
		if strings.Contains(strings.ToLower(description), "message is not modified") {
			return nil
		}
		return fmt.Errorf("clear inline keyboard from message %d: %s", messageID, redaction.Secrets(description))
	}
	if resp.JSON200 == nil {
		return fmt.Errorf("clear inline keyboard from message %d: no response body", messageID)
	}
	return nil
}

// DeleteMessage removes a regular Telegram message in full.
func (m *Messenger) DeleteMessage(ctx context.Context, chatID int64, messageID int) error {
	request := client.DeleteMessageJSONRequestBody{ChatId: chatID, MessageId: messageID}
	sendCtx, cancel := telegramSendContext(ctx)
	defer cancel()
	resp, err := m.client.DeleteMessageWithResponse(sendCtx, request)
	if err != nil {
		return fmt.Errorf("delete message %d: %w", messageID, safeTelegramError(err))
	}
	if resp == nil {
		return fmt.Errorf("delete message %d: no response body", messageID)
	}
	if resp.JSON400 != nil {
		description := strings.TrimSpace(resp.JSON400.Description)
		if strings.Contains(strings.ToLower(description), "message to delete not found") {
			return nil
		}
		return fmt.Errorf("delete message %d: %s", messageID, redaction.Secrets(description))
	}
	if resp.JSON200 == nil {
		return fmt.Errorf("delete message %d: no response body", messageID)
	}
	return nil
}

// DeleteEphemeralMessage removes a settled ephemeral question in full.
func (m *Messenger) DeleteEphemeralMessage(ctx context.Context, chatID, receiverUserID int64, ephemeralMessageID int) error {
	request := client.DeleteEphemeralMessageJSONRequestBody{
		ChatId:             chatID,
		ReceiverUserId:     int(receiverUserID),
		EphemeralMessageId: ephemeralMessageID,
	}
	sendCtx, cancel := telegramSendContext(ctx)
	defer cancel()
	resp, err := m.client.DeleteEphemeralMessageWithResponse(sendCtx, request)
	if err != nil {
		return fmt.Errorf("delete ephemeral message %d: %w", ephemeralMessageID, safeTelegramError(err))
	}
	if resp == nil {
		return fmt.Errorf("delete ephemeral message %d: no response body", ephemeralMessageID)
	}
	if resp.JSON400 != nil {
		description := strings.TrimSpace(resp.JSON400.Description)
		if strings.Contains(strings.ToLower(description), "message to delete not found") {
			return nil
		}
		return fmt.Errorf("delete ephemeral message %d: %s", ephemeralMessageID, redaction.Secrets(description))
	}
	if resp.JSON200 == nil {
		return fmt.Errorf("delete ephemeral message %d: no response body", ephemeralMessageID)
	}
	return nil
}

// AnswerCallbackQuery stops Telegram's loading state and optionally displays a
// notification or alert.
func (m *Messenger) AnswerCallbackQuery(ctx context.Context, callbackQueryID, text string, showAlert bool) error {
	request := client.AnswerCallbackQueryJSONRequestBody{CallbackQueryId: strings.TrimSpace(callbackQueryID)}
	if strings.TrimSpace(text) != "" {
		trimmed := strings.TrimSpace(text)
		request.Text = &trimmed
	}
	request.ShowAlert = &showAlert
	sendCtx, cancel := telegramSendContext(ctx)
	defer cancel()
	resp, err := m.client.AnswerCallbackQueryWithResponse(sendCtx, request)
	if err != nil {
		return fmt.Errorf("answer callback query: %w", safeTelegramError(err))
	}
	if resp == nil {
		return fmt.Errorf("answer callback query: no response body")
	}
	if resp.JSON400 != nil {
		return fmt.Errorf("answer callback query: %s", redaction.Secrets(resp.JSON400.Description))
	}
	if resp.JSON200 == nil {
		return fmt.Errorf("answer callback query: no response body")
	}
	return nil
}

func richMarkdown(text string) client.InputRichMessage {
	return client.InputRichMessage{Markdown: stringPtr(text)}
}

func richHTML(text string) client.InputRichMessage {
	return client.InputRichMessage{Html: stringPtr(text)}
}

func stringPtr(v string) *string {
	return &v
}

func (m *Messenger) sendRichDraftWithFallback(
	ctx context.Context,
	chatID int64,
	draftID int,
	rich client.InputRichMessage,
	topicID int,
	legacyText string,
) error {
	err := m.sendRichDraft(ctx, chatID, draftID, rich, topicID)
	if err == nil {
		return nil
	}
	if !shouldFallbackRichSend(ctx, err) {
		return err
	}
	m.logRichFallback(chatID, "draft")
	return m.sendDraftPlainLegacy(ctx, chatID, draftID, legacyText, topicID)
}

func (m *Messenger) sendRichDraft(ctx context.Context, chatID int64, draftID int, rich client.InputRichMessage, topicID int) error {
	m.logger.Debug().
		Int64("chat_id", chatID).
		Int("draft_id", draftID).
		Int("rich_payload_bytes", richPayloadBytes(rich)).
		Msg("sending rich draft")
	req := client.SendRichMessageDraftJSONRequestBody{
		ChatId:      chatID,
		DraftId:     draftID,
		RichMessage: rich,
	}
	if topicID != 0 {
		req.MessageThreadId = &topicID
	}

	sendCtx, cancel := telegramSendContext(ctx)
	defer cancel()

	resp, err := m.client.SendRichMessageDraftWithResponse(sendCtx, req)
	if err != nil {
		return richTransportError("sending rich draft", chatID, err)
	}
	if resp == nil {
		return richNoResponseError("sending rich draft", chatID)
	}
	if resp.JSON400 != nil {
		return richFallbackError("sending rich draft", chatID, resp.JSON400.Description)
	}
	if resp.JSON401 != nil {
		return richHTTPError("sending rich draft", chatID, http.StatusUnauthorized, resp.JSON401.Description)
	}
	if resp.JSON200 == nil {
		return richHTTPError("sending rich draft", chatID, resp.StatusCode(), "")
	}
	return nil
}

func (m *Messenger) sendRichMessageWithFallback(
	ctx context.Context,
	chatID int64,
	rich client.InputRichMessage,
	topicID int,
	fallback func(context.Context) (int, error),
) (int, error) {
	messageID, err := m.sendRichMessage(ctx, chatID, rich, topicID)
	if err == nil {
		return messageID, nil
	}
	if !shouldFallbackRichSend(ctx, err) {
		return 0, err
	}
	m.logRichFallback(chatID, "message")
	return fallback(ctx)
}

func (m *Messenger) logRichFallback(chatID int64, operation string) {
	m.logger.Warn().
		Str("transport", "telegram").
		Int64("chat_id", chatID).
		Str("operation", operation).
		Str("settlement_class", "format_rejected").
		Str("fallback", "plain").
		Int("http_status", http.StatusBadRequest).
		Msg("telegram rich format rejected; retrying as plain text")
}

func (m *Messenger) sendRichMessage(ctx context.Context, chatID int64, rich client.InputRichMessage, topicID int) (int, error) {
	m.logger.Debug().
		Int64("chat_id", chatID).
		Str("mode", telegramfmt.NormalizeMode(m.telegramFormattingMode)).
		Int("rich_payload_bytes", richPayloadBytes(rich)).
		Msg("sending rich telegram message")
	req := client.SendRichMessageJSONRequestBody{
		ChatId:      chatID,
		RichMessage: rich,
	}
	if topicID != 0 {
		req.MessageThreadId = &topicID
	}
	sendCtx, cancel := telegramSendContext(ctx)
	defer cancel()

	resp, err := m.client.SendRichMessageWithResponse(sendCtx, req)
	if err != nil {
		return 0, richTransportError("send rich message", chatID, err)
	}
	if resp == nil {
		return 0, richNoResponseError("send rich message", chatID)
	}
	if resp.JSON400 != nil {
		return 0, richFallbackError("send rich message", chatID, resp.JSON400.Description)
	}
	if resp.JSON401 != nil {
		return 0, richHTTPError("send rich message", chatID, http.StatusUnauthorized, resp.JSON401.Description)
	}
	if resp.JSON200 == nil {
		return 0, richHTTPError("send rich message", chatID, resp.StatusCode(), "")
	}
	return resp.JSON200.Result.MessageId, nil
}

func richPayloadBytes(rich client.InputRichMessage) int {
	switch {
	case rich.Markdown != nil:
		return len(*rich.Markdown)
	case rich.Html != nil:
		return len(*rich.Html)
	default:
		return 0
	}
}

func shouldFallbackRichSend(ctx context.Context, err error) bool {
	if err == nil {
		return false
	}
	if ctx != nil && ctx.Err() != nil {
		return false
	}
	var deliveryErr *richDeliveryError
	if !errors.As(err, &deliveryErr) {
		return false
	}
	return deliveryErr.fallback
}

// SendChatAction sends a chat action (e.g., "typing").
func (m *Messenger) SendChatAction(ctx context.Context, chatID int64, topicID int, action string) error {
	if chatID == 0 {
		return nil
	}
	req := client.SendChatActionJSONRequestBody{
		ChatId: chatID,
		Action: action,
	}
	if topicID != 0 {
		req.MessageThreadId = &topicID
	}

	sendCtx, cancel := telegramSendContext(ctx)
	defer cancel()

	resp, err := m.client.SendChatActionWithResponse(sendCtx, req)
	if err != nil {
		return fmt.Errorf("sending chat action %q to chat %d: %w", action, chatID, safeTelegramError(err))
	}
	if resp == nil {
		return fmt.Errorf("sending chat action %q to chat %d: no response body", action, chatID)
	}
	if resp.JSON400 != nil {
		return fmt.Errorf("sending chat action %q to chat %d: telegram HTTP %d: %s", action, chatID, http.StatusBadRequest, redaction.Secrets(resp.JSON400.Description))
	}
	if resp.JSON401 != nil {
		return fmt.Errorf("sending chat action %q to chat %d: telegram HTTP %d: %s", action, chatID, http.StatusUnauthorized, redaction.Secrets(resp.JSON401.Description))
	}
	if resp.JSON200 == nil {
		if resp.HTTPResponse != nil && resp.HTTPResponse.StatusCode >= http.StatusOK && resp.HTTPResponse.StatusCode < http.StatusMultipleChoices {
			m.logger.Debug().
				Int64("chat_id", chatID).
				Int("topic_id", topicID).
				Str("action", action).
				Msg("sending chat action succeeded")
			return nil
		}
		if resp.StatusCode() != 0 {
			return fmt.Errorf("sending chat action %q to chat %d: telegram HTTP %d", action, chatID, resp.StatusCode())
		}
		return fmt.Errorf("sending chat action %q to chat %d: no response body", action, chatID)
	}
	m.logger.Debug().
		Int64("chat_id", chatID).
		Int("topic_id", topicID).
		Str("action", action).
		Msg("sending chat action succeeded")
	return nil
}

func telegramSendContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithTimeout(ctx, telegramSendTimeout)
}
