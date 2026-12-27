//go:build unit || (!integration && !e2e)

package mattermost

import (
	"context"
	"strings"
	"testing"

	"github.com/rs/zerolog"
)

func TestAdapterWithoutClientFailsLoudly(t *testing.T) {
	adapter := NewAdapter(nil, zerolog.Nop())

	err := adapter.SendPlain(context.Background(), NewChannelLocator(testTeamID, testChannelID, ""), "hello")
	if err == nil {
		t.Fatal("SendPlain() error = nil, want a client-required error")
	}
	if !strings.Contains(err.Error(), "client is required") {
		t.Fatalf("SendPlain() error = %v, want a message naming the missing client", err)
	}
}

func TestMarkdownPlainTextDegradesMarkdown(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "image becomes a link plus alt text",
			in:   "![alt](https://example.com/img.png)",
			want: "alt: https://example.com/img.png",
		},
		{
			name: "link becomes text plus url",
			in:   "[docs](https://example.com/docs)",
			want: "docs (https://example.com/docs)",
		},
		{
			name: "emphasis markers are stripped",
			in:   "**bold** and __underline__ and `code`",
			want: "bold and underline and code",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := MarkdownPlainText(tc.in); got != tc.want {
				t.Fatalf("MarkdownPlainText(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}
