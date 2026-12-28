package presentation

import (
	"github.com/baldaworks/balda/core/internal/apps/balda/questionfmt"
)

func RenderQuestion(body questionfmt.Request) string {
	return questionfmt.RenderMarkdownOptions(body)
}
