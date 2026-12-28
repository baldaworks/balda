//go:build unit || (!integration && !e2e)

package reset

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFreshLifetimeUserDocs(t *testing.T) {
	t.Parallel()
	tests := []struct {
		path string
		want []string
	}{
		{path: "README.md", want: []string{"`/reset` and `/new`", "empty local conversation", "provider revision and model", "manual model selection is cleared", "active model remains unknown", "capabilities"}},
		{path: "docs/commands.md", want: []string{"### `/reset` and `/new`", "Both commands are bare", "local logical isolation", "clears any previous manual model selection", "active model is", "unknown", "does not physically delete remote", "Provider-native state is created lazily", "outcome is unconfirmed", "`/status` before retrying"}},
		{path: "docs/slack.md", want: []string{"`/balda reset` and `/balda new`", "remote-history deletion"}},
		{path: "docs/zulip-webhook.md", want: []string{"`/reset` and `/new` accept no arguments", "local logical", "remote provider history"}},
		{path: "docs/mattermost.md", want: []string{"Bare `/reset` and `/new`", "remote-history deletion"}},
		{path: "core/internal/apps/balda/catalogapp/builtin/balda-system/references/sessions-and-tools.md", want: []string{"`/reset` and `/new` wait behind", "new empty local lifetime", "clear the previous manual model selection", "Active model observation remains unknown", "provider use stays lazy"}},
	}
	for _, test := range tests {
		t.Run(test.path, func(t *testing.T) {
			doc := readFreshLifetimeDoc(t, test.path)
			for _, want := range test.want {
				if !strings.Contains(doc, want) {
					t.Errorf("%s missing %q", test.path, want)
				}
			}
		})
	}
}

func readFreshLifetimeDoc(t *testing.T, path string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join("../../../../../../..", path))
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(content)
}
