//go:build unit || (!integration && !e2e)

package mattermost

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestMattermostCredentialCommandHasSafeHTTPOutcome(t *testing.T) {
	payload := "bind_" + strings.Repeat("a", 32)
	server := newTestCommandServer(&commandRecorder{})
	request, response := commandRequest(url.Values{"token": {testCommandToken}, "command": {"/balda"}, "text": {payload}, "channel_id": {testChannelID}, "user_id": {"account-1"}})
	server.handleCommand(response, request)
	if response.Code != http.StatusOK || strings.Contains(response.Body.String(), payload) {
		t.Fatalf("unsafe command outcome %d %s", response.Code, response.Body.String())
	}
}
