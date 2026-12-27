//go:build unit || (!integration && !e2e)

package zulip

import (
	"context"
	"strings"
	"testing"

	"github.com/rs/zerolog"
)

func TestAdapterSendAgentReplyRequiresClient(t *testing.T) {
	adapter := NewAdapter(nil, zerolog.Nop())

	err := adapter.SendAgentReply(context.Background(), NewStreamLocator(42, "ops"), "hello")
	if err == nil {
		t.Fatal("SendAgentReply() error = nil, want missing client error")
	}
	if !strings.Contains(err.Error(), "client is required") {
		t.Fatalf("SendAgentReply() error = %q, want client context", err)
	}
}

func TestAdapterSendTypingRequiresClient(t *testing.T) {
	adapter := NewAdapter(nil, zerolog.Nop())

	err := adapter.SendTyping(context.Background(), NewStreamLocator(42, "ops"))
	if err == nil {
		t.Fatal("SendTyping() error = nil, want missing client error")
	}
	if !strings.Contains(err.Error(), "client is required") {
		t.Fatalf("SendTyping() error = %q, want client context", err)
	}
}
