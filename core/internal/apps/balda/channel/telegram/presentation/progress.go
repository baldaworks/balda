package presentation

import (
	"strings"

	"github.com/baldaworks/balda/core/internal/apps/balda/progressfmt"
)

func RenderProgress(body progressfmt.Request) string {
	return strings.TrimSpace(body.Progress.Text)
}
