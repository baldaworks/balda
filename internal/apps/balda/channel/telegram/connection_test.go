//go:build unit || (!integration && !e2e)

package telegram

import (
	"encoding/json"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
	"github.com/tgbotkit/client"
	"github.com/tgbotkit/runtime/events"
)

func TestManagedFiltersPreserveTopicsAndPublicRules(t *testing.T) {
	defaults, err := ParseSettings("{}", "https://example.test/gateway/telegram/1")
	require.NoError(t, err)
	require.Equal(t, ModeWebhook, defaults.Mode)
	require.True(t, defaults.Direct && defaults.Groups)
	local, err := ParseSettings("{}", "http://localhost")
	require.NoError(t, err)
	require.Equal(t, ModePolling, local.Mode)
	_, err = ParseSettings(`{"mode":"webhook"}`, "http://localhost")
	require.ErrorIs(t, err, ErrConfiguration)
	for _, direct := range []bool{false, true} {
		for _, groups := range []bool{false, true} {
			settings := Settings{ChatFilters: ChatFilters{Direct: direct, Groups: groups}, Mode: ModePolling, PlanUpdates: false}
			raw, err := json.Marshal(settings)
			require.NoError(t, err)
			restored, err := ParseSettings(string(raw), "https://example.test/hook")
			require.NoError(t, err)
			require.Equal(t, settings, restored)
			a, err := NewManagedAdapter("first", restored, AdapterParams{Logger: zerolog.Nop()})
			require.NoError(t, err)
			for _, tc := range []struct {
				chat    string
				id      int64
				allowed bool
			}{
				{"private", 7, direct}, {"group", -7, groups}, {"supergroup", -1007, groups}, {"channel", -20, false},
			} {
				thread, isTopic, text := 9, true, "hello"
				msg := &client.Message{MessageId: 66, Chat: client.Chat{Id: tc.id, Type: tc.chat}, From: &client.User{Id: 7}, Text: &text, MessageThreadId: &thread, IsTopicMessage: &isTopic}
				if tc.chat == "private" {
					msg.IsTopicMessage = nil
				}
				ev := &events.MessageEvent{Message: msg}
				got, ok := a.MessageContextFromEvent(ev)
				require.Equal(t, tc.allowed, ok)
				cmd, ok := a.CommandContextFromEvent(&events.CommandEvent{Message: msg, Command: "start"})
				require.Equal(t, tc.allowed, ok)
				data := testQuestionCallbackAllowData
				callbackMessage := client.MaybeInaccessibleMessage{"message_id": 66, "chat": map[string]any{"type": tc.chat, "id": tc.id}, "message_thread_id": thread, "is_topic_message": true}
				cb, ok := a.CallbackContextFromEvent(&events.CallbackQueryEvent{CallbackQuery: &client.CallbackQuery{
					Id: "x", Message: &callbackMessage, Data: &data, From: client.User{Id: 7},
				}})
				require.Equal(t, tc.allowed, ok)
				if !tc.allowed {
					require.True(t, cb.filtered)
					continue
				}
				require.Equal(t, "first", got.Locator.IntegrationID)
				require.Equal(t, 9, got.TopicID)
				require.Equal(t, got.Locator, cmd.Locator)
				require.Equal(t, got.Locator, cb.Locator)
				require.False(t, cmd.DeliveryOptions.ProgressPolicy.PlanUpdates)
				if tc.id < 0 {
					_, ok = NormalizePublicText(got, 101, "testbot")
					require.False(t, ok)
					got.Text = "@testbot hello"
					got.Entities = []client.MessageEntity{{Type: "mention", Offset: 0, Length: 8}}
					text, ok := NormalizePublicText(got, 101, "testbot")
					require.True(t, ok)
					require.Equal(t, "hello", text)
				}
			}
		}
	}
}
