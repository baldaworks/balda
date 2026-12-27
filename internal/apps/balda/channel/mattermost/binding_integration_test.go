//go:build integration

package mattermost

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMattermostInvitationExcludedFromFetchedThread(t *testing.T) {
	payload := "bind_" + strings.Repeat("a", 32)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"posts":{"credential":{"id":"credential","user_id":"user-1","message":"`+payload+`"},"damaged":{"id":"damaged","message":"`+payload[:len(payload)-3]+`"},"ordinary":{"id":"ordinary","user_id":"bot-1","message":"Useful discussion"}}}`)
	}))
	defer api.Close()
	thread, err := NewClient(api.URL, "synthetic-token", "bot-1").GetPostThread(t.Context(), "credential")
	if err != nil || len(thread.Posts) != 1 || thread.Posts["ordinary"].Message != "Useful discussion" || !threadContainsBot(thread, "bot-1") {
		t.Fatalf("safe history %+v: %v", thread, err)
	}
}
