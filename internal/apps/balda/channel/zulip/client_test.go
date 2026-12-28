//go:build unit || (!integration && !e2e)

package zulip

import (
	"strings"
	"testing"
)

func TestValidateConfigRequiresReplyCredentials(t *testing.T) {
	tests := []struct {
		name      string
		baseURL   string
		botEmail  string
		apiKey    string
		wantError string
	}{
		{name: "base url", botEmail: "bot@example.com", apiKey: "key", wantError: "server_url"},
		{name: "relative url", baseURL: "zulip.example.com", botEmail: "bot@example.com", apiKey: "key", wantError: "absolute"},
		{name: "unsupported scheme", baseURL: "ftp://zulip.example.com", botEmail: "bot@example.com", apiKey: "key", wantError: "http or https"},
		{name: "bot email", baseURL: "https://zulip.example.com", apiKey: "key", wantError: "bot_email"},
		{name: "api key", baseURL: "https://zulip.example.com", botEmail: "bot@example.com", wantError: "api_key"},
		{name: "valid", baseURL: "https://zulip.example.com", botEmail: "bot@example.com", apiKey: "key"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateConfig(tt.baseURL, tt.botEmail, tt.apiKey)
			if tt.wantError == "" {
				if err != nil {
					t.Fatalf("ValidateConfig() error = %v, want nil", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("ValidateConfig() error = nil, want %q", tt.wantError)
			}
			if got := err.Error(); !strings.Contains(got, tt.wantError) {
				t.Fatalf("ValidateConfig() error = %q, want marker %q", got, tt.wantError)
			}
		})
	}
}
