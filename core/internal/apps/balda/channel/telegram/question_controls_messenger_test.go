//go:build unit || (!integration && !e2e)

package telegram

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/deliverycmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliveryfmt"
	"github.com/baldaworks/balda/core/internal/apps/balda/telegramfmt"
	"github.com/rs/zerolog"
	"github.com/tgbotkit/client"
)

type inlineKeyboardClient struct {
	client.ClientWithResponsesInterface
	richBody              []byte
	messageBody           []byte
	richBodyError         error
	richBodyResponse      *client.SendRichMessageResponse
	richFallback          []client.SendRichMessageJSONRequestBody
	editRequests          []client.EditMessageReplyMarkupJSONRequestBody
	deleteMessageRequests []client.DeleteMessageJSONRequestBody
	deleteRequests        []client.DeleteEphemeralMessageJSONRequestBody
	answers               []client.AnswerCallbackQueryJSONRequestBody
	messages              []client.SendMessageJSONRequestBody
}

func (f *inlineKeyboardClient) DeleteMessageWithResponse(_ context.Context, body client.DeleteMessageJSONRequestBody, _ ...client.RequestEditorFn) (*client.DeleteMessageResponse, error) {
	f.deleteMessageRequests = append(f.deleteMessageRequests, body)
	return &client.DeleteMessageResponse{JSON200: &struct {
		Ok     client.DeleteMessage200Ok `json:"ok"`
		Result bool                      `json:"result"`
	}{Ok: true, Result: true}}, nil
}

func (f *inlineKeyboardClient) DeleteEphemeralMessageWithResponse(_ context.Context, body client.DeleteEphemeralMessageJSONRequestBody, _ ...client.RequestEditorFn) (*client.DeleteEphemeralMessageResponse, error) {
	f.deleteRequests = append(f.deleteRequests, body)
	return &client.DeleteEphemeralMessageResponse{JSON200: &struct {
		Ok     client.DeleteEphemeralMessage200Ok `json:"ok"`
		Result bool                               `json:"result"`
	}{Ok: true, Result: true}}, nil
}

func (f *inlineKeyboardClient) EditMessageReplyMarkupWithResponse(_ context.Context, body client.EditMessageReplyMarkupJSONRequestBody, _ ...client.RequestEditorFn) (*client.EditMessageReplyMarkupResponse, error) {
	f.editRequests = append(f.editRequests, body)
	return &client.EditMessageReplyMarkupResponse{JSON400: &client.ErrorResponse{Description: "Bad Request: message is not modified"}}, nil
}

func (f *inlineKeyboardClient) AnswerCallbackQueryWithResponse(_ context.Context, body client.AnswerCallbackQueryJSONRequestBody, _ ...client.RequestEditorFn) (*client.AnswerCallbackQueryResponse, error) {
	f.answers = append(f.answers, body)
	return &client.AnswerCallbackQueryResponse{JSON200: &struct {
		Ok     client.AnswerCallbackQuery200Ok `json:"ok"`
		Result bool                            `json:"result"`
	}{Ok: true, Result: true}}, nil
}

func (f *inlineKeyboardClient) SendRichMessageWithBodyWithResponse(_ context.Context, _ string, body io.Reader, _ ...client.RequestEditorFn) (*client.SendRichMessageResponse, error) {
	f.richBody, _ = io.ReadAll(body)
	if f.richBodyError != nil {
		return nil, f.richBodyError
	}
	if f.richBodyResponse != nil {
		return f.richBodyResponse, nil
	}
	return successfulSendRichMessageResponse(42), nil
}

func (f *inlineKeyboardClient) SendRichMessageWithResponse(_ context.Context, body client.SendRichMessageJSONRequestBody, _ ...client.RequestEditorFn) (*client.SendRichMessageResponse, error) {
	f.richFallback = append(f.richFallback, body)
	return successfulSendRichMessageResponse(43), nil
}

func (f *inlineKeyboardClient) SendMessageWithResponse(_ context.Context, body client.SendMessageJSONRequestBody, _ ...client.RequestEditorFn) (*client.SendMessageResponse, error) {
	f.messages = append(f.messages, body)
	return successfulSendMessageResponse(44), nil
}

func (f *inlineKeyboardClient) SendMessageWithBodyWithResponse(_ context.Context, _ string, body io.Reader, _ ...client.RequestEditorFn) (*client.SendMessageResponse, error) {
	f.messageBody, _ = io.ReadAll(body)
	ephemeralMessageID := 73
	return &client.SendMessageResponse{JSON200: &struct {
		Ok     client.SendMessage200Ok `json:"ok"`
		Result client.Message          `json:"result"`
	}{
		Ok:     true,
		Result: client.Message{EphemeralMessageId: &ephemeralMessageID},
	}}, nil
}

func TestSendAgentReplyWithInlineKeyboardIncludesMarkup(t *testing.T) {
	tgClient := &inlineKeyboardClient{}
	messenger := NewMessenger(tgClient, zerolog.Nop())
	callback := "balda:q:question-1:1"
	keyboard := client.InlineKeyboardMarkup{InlineKeyboard: [][]client.InlineKeyboardButton{{{
		Text: "Allow", CallbackData: &callback,
	}}}}

	messageID, err := messenger.SendAgentReplyWithInlineKeyboardLastMessageIDAndMode(
		context.Background(), 9001, "Choose", 77, telegramfmt.ModeRichMarkdown, keyboard, "fallback",
	)
	if err != nil {
		t.Fatalf("SendAgentReplyWithInlineKeyboardLastMessageIDAndMode() error = %v", err)
	}
	if messageID != 42 {
		t.Fatalf("message id = %d, want 42", messageID)
	}
	var request struct {
		ChatID          int64                       `json:"chat_id"`
		MessageThreadID int                         `json:"message_thread_id"`
		ReplyMarkup     client.InlineKeyboardMarkup `json:"reply_markup"`
	}
	if err := json.Unmarshal(tgClient.richBody, &request); err != nil {
		t.Fatalf("decode request: %v", err)
	}
	if request.ChatID != 9001 || request.MessageThreadID != 77 || len(request.ReplyMarkup.InlineKeyboard) != 1 {
		t.Fatalf("request = %+v", request)
	}
	if got := *request.ReplyMarkup.InlineKeyboard[0][0].CallbackData; got != callback {
		t.Fatalf("callback data = %q", got)
	}
}

func TestSendEphemeralQuestionUsesNestedParameters(t *testing.T) {
	tgClient := &inlineKeyboardClient{}
	messenger := NewMessenger(tgClient, zerolog.Nop())
	callback := "balda:q:question-1:1"
	keyboard := client.InlineKeyboardMarkup{InlineKeyboard: [][]client.InlineKeyboardButton{{{
		Text: "Allow", CallbackData: &callback,
	}}}}

	messageID, err := messenger.SendEphemeralAgentReplyMessageWithInlineKeyboardLastMessageID(
		context.Background(), -1001, 101,
		deliveryfmt.Message{Name: deliveryfmt.NamePlainText, Text: "Choose", PlainFallback: "Choose"},
		77, keyboard,
	)
	if err != nil {
		t.Fatalf("SendEphemeralAgentReplyMessageWithInlineKeyboardLastMessageID() error = %v", err)
	}
	if messageID != 73 {
		t.Fatalf("message id = %d, want 73", messageID)
	}
	var request map[string]json.RawMessage
	if err := json.Unmarshal(tgClient.messageBody, &request); err != nil {
		t.Fatalf("decode request: %v", err)
	}
	if _, ok := request["receiver_user_id"]; ok {
		t.Fatal("legacy top-level receiver_user_id is present")
	}
	var parameters client.EphemeralMessageParameters
	if err := json.Unmarshal(request["ephemeral_message_parameters"], &parameters); err != nil {
		t.Fatalf("decode ephemeral parameters: %v", err)
	}
	if parameters.ReceiverUserId != 101 {
		t.Fatalf("receiver user id = %d, want 101", parameters.ReceiverUserId)
	}
}

func TestSendAgentReplyWithInlineKeyboardFallsBackToTextChoices(t *testing.T) {
	tgClient := &inlineKeyboardClient{
		richBodyResponse: &client.SendRichMessageResponse{
			HTTPResponse: &http.Response{StatusCode: http.StatusBadRequest, Status: "400 Bad Request"},
			JSON400:      &client.ErrorResponse{Description: "Bad Request: can't parse rich message entities"},
		},
	}
	messenger := NewMessenger(tgClient, zerolog.Nop())
	keyboard := client.InlineKeyboardMarkup{InlineKeyboard: [][]client.InlineKeyboardButton{{{Text: "Allow"}}}}

	messageID, err := messenger.SendAgentReplyWithInlineKeyboardLastMessageIDAndMode(
		context.Background(), 9001, "Choose", 0, telegramfmt.ModeRichMarkdown, keyboard, "Choose\n\n1. Allow",
	)
	if err != nil {
		t.Fatalf("SendAgentReplyWithInlineKeyboardLastMessageIDAndMode() error = %v", err)
	}
	if messageID != 44 || len(tgClient.messages) != 1 {
		t.Fatalf("message id = %d, plain fallback requests = %d", messageID, len(tgClient.messages))
	}
	if got := tgClient.messages[0]; got.Text != "Choose\n\n1. Allow" || got.ParseMode != nil {
		t.Fatalf("plain fallback = %+v", got)
	}
}

func TestSendAgentReplyWithInlineKeyboardDoesNotFallbackOnTransportError(t *testing.T) {
	tgClient := &inlineKeyboardClient{richBodyError: context.DeadlineExceeded}
	messenger := NewMessenger(tgClient, zerolog.Nop())
	keyboard := client.InlineKeyboardMarkup{InlineKeyboard: [][]client.InlineKeyboardButton{{{Text: "Allow"}}}}

	_, err := messenger.SendAgentReplyWithInlineKeyboardLastMessageIDAndMode(
		context.Background(), 9001, "Choose", 0, telegramfmt.ModeRichMarkdown, keyboard, "Choose\n\n1. Allow",
	)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("SendAgentReplyWithInlineKeyboardLastMessageIDAndMode() error = %v, want deadline exceeded", err)
	}
	kind, classified := deliverycmd.ClassifyError(err)
	if !classified || kind != deliverycmd.ErrorKindAmbiguous {
		t.Fatalf("delivery error = %v, want ambiguous", err)
	}
	if len(tgClient.richFallback) != 0 {
		t.Fatalf("fallback requests = %d, want 0 after ambiguous transport failure", len(tgClient.richFallback))
	}
}

func TestQuestionControlLifecycleCallsTelegramAPIs(t *testing.T) {
	tgClient := &inlineKeyboardClient{}
	messenger := NewMessenger(tgClient, zerolog.Nop())
	if err := messenger.ClearInlineKeyboard(context.Background(), 9001, 42); err != nil {
		t.Fatalf("ClearInlineKeyboard() error = %v", err)
	}
	if len(tgClient.editRequests) != 1 || tgClient.editRequests[0].ReplyMarkup == nil || len(tgClient.editRequests[0].ReplyMarkup.InlineKeyboard) != 0 {
		t.Fatalf("edit requests = %+v", tgClient.editRequests)
	}
	if err := messenger.DeleteMessage(context.Background(), 9001, 41); err != nil {
		t.Fatalf("DeleteMessage() error = %v", err)
	}
	if len(tgClient.deleteMessageRequests) != 1 || tgClient.deleteMessageRequests[0].ChatId != 9001 || tgClient.deleteMessageRequests[0].MessageId != 41 {
		t.Fatalf("delete message requests = %+v", tgClient.deleteMessageRequests)
	}
	if err := messenger.DeleteEphemeralMessage(context.Background(), 9001, 101, 73); err != nil {
		t.Fatalf("DeleteEphemeralMessage() error = %v", err)
	}
	if len(tgClient.deleteRequests) != 1 || tgClient.deleteRequests[0].ChatId != 9001 || tgClient.deleteRequests[0].ReceiverUserId != 101 || tgClient.deleteRequests[0].EphemeralMessageId != 73 {
		t.Fatalf("delete requests = %+v", tgClient.deleteRequests)
	}
	if err := messenger.AnswerCallbackQuery(context.Background(), "callback-1", "Selected.", false); err != nil {
		t.Fatalf("AnswerCallbackQuery() error = %v", err)
	}
	if len(tgClient.answers) != 1 || tgClient.answers[0].Text == nil || *tgClient.answers[0].Text != "Selected." {
		t.Fatalf("callback answers = %+v", tgClient.answers)
	}
	if err := messenger.SendPlainReply(context.Background(), 9001, "Your selection: Allow", 77, 42); err != nil {
		t.Fatalf("SendPlainReply() error = %v", err)
	}
	if len(tgClient.messages) != 1 || tgClient.messages[0].ReplyParameters == nil || tgClient.messages[0].ReplyParameters.MessageId == nil || *tgClient.messages[0].ReplyParameters.MessageId != 42 || tgClient.messages[0].MessageThreadId == nil || *tgClient.messages[0].MessageThreadId != 77 {
		t.Fatalf("selection reply request = %+v", tgClient.messages)
	}
}
