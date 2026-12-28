//go:build integration

package slackagent

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/channel/slackagent/presentation"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliverycmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliveryfmt"
)

func TestAdapterDeliverAgentReplyReturnsProviderMessageID(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == testChatPostMessagePath {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"ts": "1712345678.000100",
			})
			return
		}
		if r.URL.Path != "/agents.sessions.setStatus" {
			t.Fatalf("unexpected path = %q", r.URL.Path)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	}))
	t.Cleanup(server.Close)

	client := NewClientWithBaseURL(server.URL, "xoxb-token")
	adapter := newTestAdapter(client, AdapterConfig{})
	locator := NewThreadLocator("T123", "C456", "thread-789")

	result, err := adapter.Deliver(t.Context(), locator, deliverycmd.Operation{
		Kind:    deliverycmd.OperationAgentReply,
		Message: &deliveryfmt.Message{Name: deliveryfmt.NameSlackMrkdwn, Text: testHelloText},
	})
	if err != nil {
		t.Fatalf("Deliver() error = %v", err)
	}
	if got, want := result.ProviderMessageID, "1712345678.000100"; got != want {
		t.Fatalf("provider_message_id = %q, want %q", got, want)
	}
}

func TestAdapterDeliverAgentReplyAppendsSuggestedPromptsWhenEnabled(t *testing.T) {
	t.Parallel()

	var got map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/agents.sessions.setStatus" {
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
			return
		}
		if r.URL.Path != testChatPostMessagePath {
			t.Fatalf("unexpected path = %q", r.URL.Path)
		}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok": true,
			"ts": "1712345678.000100",
		})
	}))
	t.Cleanup(server.Close)

	client := NewClientWithBaseURL(server.URL, "xoxb-token")
	adapter := newTestAdapter(client, AdapterConfig{SuggestedPrompts: true})
	locator := NewThreadLocator("T123", "D456", testThreadTS)

	_, err := adapter.Deliver(t.Context(), locator, deliverycmd.Operation{
		Kind: deliverycmd.OperationAgentReply,
		Text: testHelloText,
	})
	if err != nil {
		t.Fatalf("Deliver() error = %v", err)
	}
	text, _ := got["text"].(string)
	if text == testHelloText || text == "" {
		t.Fatalf("request text = %q, want appended suggested prompts", text)
	}
}

func TestAdapterLiteralFinalPreservesJSONTextAfterStreaming(t *testing.T) {
	const source = "**partial**\n\nProvider error:\nМодель & < > &amp; &lt; &gt; <@synthetic> <https://example.com|label>"
	for _, streaming := range []bool{false, true} {
		t.Run(fmt.Sprintf("streaming-%t", streaming), func(t *testing.T) {
			var mu sync.Mutex
			var paths []string
			var final map[string]any
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Errorf("decode request: %v", err)
				}
				mu.Lock()
				paths = append(paths, r.URL.Path)
				if r.URL.Path == testChatPostMessagePath {
					final = body
				}
				mu.Unlock()
				ts := "stream-ts"
				if r.URL.Path == testChatPostMessagePath {
					ts = "final-ts"
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "ts": ts})
			}))
			t.Cleanup(server.Close)
			adapter := newTestAdapter(NewClientWithBaseURL(server.URL, "synthetic-token"), AdapterConfig{EnableStreaming: streaming})
			locator := NewThreadLocator("T123", "D456", testThreadTS)
			if streaming {
				if _, err := adapter.Deliver(t.Context(), locator, deliverycmd.Operation{Kind: deliverycmd.OperationProgress, Progress: deliverycmd.Progress{Kind: deliverycmd.ProgressThinking, Visible: true, Text: "**partial**"}}); err != nil {
					t.Fatal(err)
				}
			}
			rendered := presentation.RenderTurnFailure(deliveryfmt.TurnFailure{Text: source})
			result, err := adapter.Deliver(t.Context(), locator, deliverycmd.Operation{Kind: deliverycmd.OperationAgentReply, Message: &deliveryfmt.Message{Name: deliveryfmt.NamePlainText, Text: rendered}})
			if err != nil {
				t.Fatalf("literal final error=%v", err)
			}
			if result.ProviderMessageID != "final-ts" {
				t.Fatalf("message ID=%q", result.ProviderMessageID)
			}
			mu.Lock()
			defer mu.Unlock()
			want := "/chat.postMessage,/agents.sessions.setStatus"
			if streaming {
				want = "/chat.startStream,/chat.stopStream," + want
			}
			if got := strings.Join(paths, ","); got != want {
				t.Fatalf("request sequence=%q, want %q", got, want)
			}
			wire, _ := final["text"].(string)
			mrkdwn, ok := final["mrkdwn"].(bool)
			if !ok || mrkdwn {
				t.Fatalf("plain final mrkdwn=%v", final["mrkdwn"])
			}
			display := strings.NewReplacer("&amp;", "&", "&lt;", "<", "&gt;", ">").Replace(wire)
			if display != source {
				t.Fatalf("display=%q, want %q (wire %q)", display, source, wire)
			}
		})
	}
}
