package secrets

import (
	"strings"
)

func skipProductionDirectory(rel string) bool {
	return rel == ".git" || rel == ".tmp" || strings.HasPrefix(rel, ".tmp/") ||
		rel == "pack/callee" || strings.HasPrefix(rel, "pack/callee/") || rel == "vendor"
}
