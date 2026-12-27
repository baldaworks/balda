//go:build unit || (!integration && !e2e)

package redaction

import (
	"strings"
	"testing"
)

func TestRedactSecrets(t *testing.T) {
	t.Parallel()

	slackToken := "xox" + "b-123456789012-ABCdefGhIjkLMNop"
	tests := []struct {
		name       string
		in         string
		want       string
		notContain []string
	}{
		{
			name:       "binding invitation in message",
			in:         "received /start bind_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			want:       "received /start [REDACTED_INVITATION]",
			notContain: []string{"bind_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},
		},
		{
			name:       "bearer header",
			in:         "Authorization: Bearer super-secret-token",
			want:       "Authorization: Bearer [REDACTED]",
			notContain: []string{"super-secret-token"},
		},
		{
			name:       "key value token",
			in:         "token=abcd1234",
			want:       "token=[REDACTED]",
			notContain: []string{"abcd1234"},
		},
		{
			name:       "json token",
			in:         `{"token":"abcd1234"}`,
			want:       `{"token":"[REDACTED]"}`,
			notContain: []string{"abcd1234"},
		},
		{
			name:       "pem block",
			in:         "-----BEGIN PRIVATE KEY-----\nabc\n-----END PRIVATE KEY-----",
			want:       "[REDACTED_PEM]",
			notContain: []string{"PRIVATE KEY", "abc"},
		},
		{
			name:       "telegram token",
			in:         "bot token 123456:ABCdefGhIjkLMNopQRST_uvwx",
			want:       "bot token [REDACTED_TOKEN]",
			notContain: []string{"123456:ABCdefGhIjkLMNopQRST_uvwx"},
		},
		{
			name:       "telegram bot URL",
			in:         "Post https://api.telegram.org/bot123456:ABCdefGhIjkLMNopQRST_uvwx/sendMessage: timeout",
			want:       "Post https://api.telegram.org/bot[REDACTED_TOKEN]/sendMessage: timeout",
			notContain: []string{"123456:ABCdefGhIjkLMNopQRST_uvwx"},
		},
		{
			name:       "telegram file URL with irregular token shape",
			in:         "Get https://api.telegram.org/file/bot123:short/documents/file.pdf: timeout",
			want:       "Get https://api.telegram.org/file/bot[REDACTED_TOKEN]/documents/file.pdf: timeout",
			notContain: []string{"123:short"},
		},
		{
			name:       "slack token",
			in:         "slack " + slackToken,
			want:       "slack [REDACTED_TOKEN]",
			notContain: []string{slackToken},
		},
		{
			name: "clean text unchanged",
			in:   "normal execution progress",
			want: "normal execution progress",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := Secrets(tc.in)
			if got != tc.want {
				t.Fatalf("Secrets() = %q, want %q", got, tc.want)
			}
			for _, forbidden := range tc.notContain {
				if forbidden != "" && strings.Contains(got, forbidden) {
					t.Fatalf("Secrets() = %q, still contains %q", got, forbidden)
				}
			}
		})
	}
}
