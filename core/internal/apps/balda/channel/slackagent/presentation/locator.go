package presentation

import (
	"fmt"
	"strings"

	"github.com/baldaworks/balda/core/internal/apps/balda/locatorfmt"
)

// RenderLocator renders a validated locator response as Slack mrkdwn.
func RenderLocator(body locatorfmt.Response) string {
	return fmt.Sprintf(
		"📍 *Balda Locator* • *Transport:* `%s` • *Locator:* `%s`\n\n*Scheduler / webhook configuration*\n```\ntarget: locator\nkey: %s\n```",
		strings.TrimSpace(body.Transport),
		strings.TrimSpace(body.Locator),
		strings.TrimSpace(body.Locator),
	)
}
