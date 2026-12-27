package balda

import (
	"os"
	"testing"
)

func assertSessionMemoryPathMissing(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("stat %q error = %v, want not exist", path, err)
	}
}
