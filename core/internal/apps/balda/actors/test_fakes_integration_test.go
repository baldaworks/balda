//go:build integration

package actors

import (
	"context"
	"net/http"
	"reflect"
	"unsafe"

	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/session"
	"github.com/tgbotkit/client"
)

type fakeTelegramClient struct {
	client.ClientWithResponsesInterface
	sendErr          error
	sendRichResponse *client.SendRichMessageResponse
	messages         []client.SendMessageJSONRequestBody
	richMessages     []client.SendRichMessageJSONRequestBody
	drafts           []client.SendMessageDraftJSONRequestBody
	richDrafts       []client.SendRichMessageDraftJSONRequestBody
	chatActions      []client.SendChatActionJSONRequestBody
}

func (c *fakeTelegramClient) SendMessageWithResponse(_ context.Context, body client.SendMessageJSONRequestBody, _ ...client.RequestEditorFn) (*client.SendMessageResponse, error) {
	c.messages = append(c.messages, body)
	if c.sendErr != nil {
		return nil, c.sendErr
	}
	return &client.SendMessageResponse{
		HTTPResponse: &http.Response{StatusCode: http.StatusOK, Status: "200 OK"},
		JSON200: &struct {
			Ok     client.SendMessage200Ok `json:"ok"`
			Result client.Message          `json:"result"`
		}{
			Ok:     true,
			Result: client.Message{MessageId: len(c.messages)},
		},
	}, nil
}

func (c *fakeTelegramClient) SendRichMessageWithResponse(_ context.Context, body client.SendRichMessageJSONRequestBody, _ ...client.RequestEditorFn) (*client.SendRichMessageResponse, error) {
	c.richMessages = append(c.richMessages, body)
	if c.sendErr != nil {
		return nil, c.sendErr
	}
	if c.sendRichResponse != nil {
		return c.sendRichResponse, nil
	}
	return &client.SendRichMessageResponse{
		HTTPResponse: &http.Response{StatusCode: http.StatusOK, Status: "200 OK"},
		JSON200: &struct {
			Ok     client.SendRichMessage200Ok `json:"ok"`
			Result client.Message              `json:"result"`
		}{
			Ok:     true,
			Result: client.Message{MessageId: len(c.richMessages)},
		},
	}, nil
}

func (c *fakeTelegramClient) SendMessageDraftWithResponse(_ context.Context, body client.SendMessageDraftJSONRequestBody, _ ...client.RequestEditorFn) (*client.SendMessageDraftResponse, error) {
	c.drafts = append(c.drafts, body)
	if c.sendErr != nil {
		return nil, c.sendErr
	}
	return &client.SendMessageDraftResponse{
		HTTPResponse: &http.Response{StatusCode: http.StatusOK, Status: "200 OK"},
		JSON200: &struct {
			Ok     client.SendMessageDraft200Ok `json:"ok"`
			Result bool                         `json:"result"`
		}{
			Ok:     true,
			Result: true,
		},
	}, nil
}

func (c *fakeTelegramClient) SendRichMessageDraftWithResponse(_ context.Context, body client.SendRichMessageDraftJSONRequestBody, _ ...client.RequestEditorFn) (*client.SendRichMessageDraftResponse, error) {
	c.richDrafts = append(c.richDrafts, body)
	if c.sendErr != nil {
		return nil, c.sendErr
	}
	return &client.SendRichMessageDraftResponse{
		HTTPResponse: &http.Response{StatusCode: http.StatusOK, Status: "200 OK"},
		JSON200: &struct {
			Ok     client.SendRichMessageDraft200Ok `json:"ok"`
			Result bool                             `json:"result"`
		}{
			Ok:     true,
			Result: true,
		},
	}, nil
}

func (c *fakeTelegramClient) SendChatActionWithResponse(_ context.Context, body client.SendChatActionJSONRequestBody, _ ...client.RequestEditorFn) (*client.SendChatActionResponse, error) {
	c.chatActions = append(c.chatActions, body)
	if c.sendErr != nil {
		return nil, c.sendErr
	}
	return &client.SendChatActionResponse{
		HTTPResponse: &http.Response{StatusCode: http.StatusOK, Status: "200 OK"},
		JSON200: &struct {
			Ok     client.SendChatAction200Ok `json:"ok"`
			Result bool                       `json:"result"`
		}{
			Ok:     true,
			Result: true,
		},
	}, nil
}

func newBaldaSessionManagerWithSession(t *testing.T, locator session.SessionLocator, ts *session.TopicSession) *session.Manager {
	t.Helper()

	m := &session.Manager{}
	setUnexportedField(t, m, "sessions", map[string]*session.TopicSession{locator.SessionID: ts})
	setUnexportedField(t, m, "sessionStore", &fakeBaldaRestoreSessionStore{})
	return m
}

func newBaldaTopicSession(t *testing.T, sessionID string) *session.TopicSession {
	t.Helper()

	ts := &session.TopicSession{}
	setUnexportedField(t, ts, "sessionID", sessionID)
	return ts
}

func setUnexportedField[T any](t *testing.T, target any, fieldName string, value T) {
	t.Helper()

	rv := reflect.ValueOf(target).Elem().FieldByName(fieldName)
	reflect.NewAt(rv.Type(), unsafe.Pointer(rv.UnsafeAddr())).Elem().Set(reflect.ValueOf(value))
}
