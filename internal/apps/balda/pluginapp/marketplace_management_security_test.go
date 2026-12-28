//go:build unit || (!integration && !e2e)

package pluginapp

import (
	"strings"
	"testing"
)

func TestMarketplaceDiscoverySafeSource(t *testing.T) {
	for _, source := range []string{"/private/local-source", "./private/relative-source"} {
		if got := safeMarketplaceSource(source, marketplaceSourceKindLocal); got != string(marketplaceSourceKindLocal) {
			t.Errorf("local source projection=%q", got)
		}
	}
	for _, source := range []string{"https://username:secret-canary@example.test/repo?token=query-canary#fragment-canary", "ssh://username:secret-canary@example.test/repo", "username@example.test:repo?token=query-canary#fragment-canary"} {
		got := safeMarketplaceSource(source, marketplaceSourceKindGit)
		for _, private := range []string{"username", "secret-canary", "query-canary", "fragment-canary"} {
			if strings.Contains(got, private) {
				t.Errorf("source projection disclosed %s in %q", private, got)
			}
		}
	}
}
