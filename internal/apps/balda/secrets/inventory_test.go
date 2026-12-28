//go:build unit || (!integration && !e2e)

package secrets

import (
	"testing"
)

func TestEncryptionInventoryIgnoresRepositoryBuildArtifacts(t *testing.T) {
	t.Parallel()

	for _, path := range []string{".git", ".tmp", ".tmp/go-build123", "pack/callee", "pack/callee/cache", "vendor"} {
		if !skipProductionDirectory(path) {
			t.Errorf("skipProductionDirectory(%q) = false, want true", path)
		}
	}
	for _, path := range []string{".", "cmd", "internal/apps/balda", "pkg"} {
		if skipProductionDirectory(path) {
			t.Errorf("skipProductionDirectory(%q) = true, want false", path)
		}
	}
}
