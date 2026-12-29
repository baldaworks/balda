package presentation

import (
	"github.com/baldaworks/balda/core/internal/apps/balda/progressfmt"
)

func RenderProgress(body progressfmt.Request) string {
	return progressfmt.RenderPlain(body).Text
}
