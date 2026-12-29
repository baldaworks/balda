//go:build unit || (!integration && !e2e)

package model_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestModelCommandUserDocs(t *testing.T) {
	t.Parallel()

	tests := []struct {
		path string
		want []string
	}{
		{
			path: "README.md",
			want: []string{
				"`/model <model-id>`",
				"exact-session model-control snapshot",
				"lazily opens the exact retained",
				"without resetting or replacing it",
				"label and ID",
				"up to 64",
				"active and/or",
				"structured command responses",
				"idempotent terminal replay",
				"read-only",
				"never resets the session",
				"same-provider",
				"none (no explicit preference)",
				"pending",
				"unknown (not attached)",
				"provider observed",
				"locally executed",
			},
		},
		{
			path: "docs/commands.md",
			want: []string{
				"`/model [model-id]`",
				"`/balda model [model-id]`",
				"read-only exact-session model-control snapshot",
				"lazily opens the exact retained runtime",
				"without resetting or replacing it",
				"never resets the session",
				"provider-neutral",
				"both label and ID",
				"up to 64 entries",
				"active model and/or the requested model",
				"`none (no explicit preference)`",
				"`<model> (pending)`",
				"`<model> (active)`",
				"`unknown (not attached)`",
				"`<model> (provider observed)`",
				"`<model> (locally executed)`",
				"configured/recipe defaults",
				"structured command responses",
				"authorization denial, usage or malformed-selector",
				"missing/failing structured renderer fails closed",
				"does not repeat model validation or mutation",
				"session/context preserved",
				"implicit reset",
				"unresolved `applying`",
				"remains `recovery_required`",
				"do not downgrade",
				"operational downgrade is prohibited",
				"must not infer requested preference",
			},
		},
		{
			path: "docs/reference/command-runtime.md",
			want: []string{
				"read-only",
				"exact-session model-control",
				"up to 64",
				"fails closed",
				"session/context preserved",
				"idempotent terminal replay",
				"without resetting or replacing it",
			},
		},
		{
			path: "docs/slack.md",
			want: []string{
				"`/balda model <model-id>`",
				"exact-session model-control snapshot",
				"lazily opening the exact retained runtime",
				"label and ID",
				"up to 64",
				"fails closed",
				"session/context-preserved replacement",
				"structured responses",
				"bounded plain text",
				"same-provider",
				"reset the session",
			},
		},
		{
			path: "docs/mattermost.md",
			want: []string{
				"`/model <model-id>`",
				"exact-session model-control snapshot",
				"lazily opening the exact retained runtime",
				"label and ID",
				"up to 64",
				"fails closed",
				"active/requested markers",
				"same-provider",
				"session/context-preserved replacement",
				"bounded plain text",
				"never resets the session",
			},
		},
		{
			path: "docs/zulip-webhook.md",
			want: []string{
				"`/model [model-id]`",
				"exact-session model-control snapshot",
				"lazily opening the exact retained runtime",
				"up to 64",
				"label and ID",
				"active/requested markers",
				"fails closed",
				"session/context-preserved replacement",
				"bounded plain text",
				"same-provider",
				"does not reset the session",
			},
		},
		{
			path: "docs/architecture/presentation-routing.md",
			want: []string{
				"`balda.model.response.v1`",
				"exact-session provider-neutral model-control snapshot",
				"lazily opening",
				"64 entries",
				"fail closed",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			doc := normalizeDocWhitespace(readModelCommandDoc(t, tt.path))
			for _, want := range tt.want {
				if !strings.Contains(doc, want) {
					t.Errorf("%s missing %q", tt.path, want)
				}
			}
		})
	}
}

func TestModelCommandUserDocLinksResolve(t *testing.T) {
	t.Parallel()

	linkPattern := regexp.MustCompile(`\[[^]]+\]\(([^)]+)\)`)
	for _, path := range []string{
		"README.md", "docs/commands.md", "docs/reference/command-runtime.md",
		"docs/zulip-webhook.md", "docs/slack.md", "docs/mattermost.md",
		"docs/architecture/presentation-routing.md",
	} {
		doc := readModelCommandDoc(t, path)
		for _, match := range linkPattern.FindAllStringSubmatch(doc, -1) {
			target := match[1]
			if strings.HasPrefix(target, "#") || strings.Contains(target, "://") || strings.HasPrefix(target, "mailto:") {
				continue
			}
			target, _, _ = strings.Cut(target, "#")
			resolved := filepath.Join("../../../../../../..", filepath.Dir(path), target)
			if _, err := os.Stat(resolved); err != nil {
				t.Errorf("%s link %q does not resolve: %v", path, match[1], err)
			}
		}
	}
}

func normalizeDocWhitespace(doc string) string {
	return strings.Join(strings.Fields(doc), " ")
}

func readModelCommandDoc(t *testing.T, path string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join("../../../../../../..", path))
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(content)
}
