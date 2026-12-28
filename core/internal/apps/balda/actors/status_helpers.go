package actors

import (
	"strings"

	baldastate "github.com/baldaworks/balda/core/internal/apps/balda/state"
)

func isTerminalJobStatus(status string) bool {
	switch strings.TrimSpace(status) {
	case baldastate.JobStatusCompleted,
		baldastate.JobStatusFailed,
		baldastate.JobStatusCanceled,
		baldastate.JobStatusDeadLettered:
		return true
	default:
		return false
	}
}
