package presentation

import (
	"github.com/baldaworks/balda/core/internal/apps/balda/permissioncmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/permissionfmt"
)

func RenderPermission(body permissioncmd.Request) string {
	return permissionfmt.RenderMarkdown(body)
}
