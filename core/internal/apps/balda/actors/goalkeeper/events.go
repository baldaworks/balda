package goalkeeper

import (
	"context"
	"fmt"
	"strings"

	"github.com/baldaworks/go-actorlayer"
	actortransport "github.com/baldaworks/go-actorlayer/transport"
	deliverycmd "github.com/baldaworks/balda/core/internal/apps/balda/deliverycmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/goaldelivery"
	"github.com/baldaworks/balda/core/internal/apps/balda/progress"
)

// events.go owns goal progress envelope shaping and event payload helpers.
func newGoalProgressUpdate(
	payload goalJobPayload,
	step string,
	iteration int,
	kind deliverycmd.GoalProgressKind,
	text string,
	plan *progress.PlanSnapshot,
	sequence int,
) deliverycmd.GoalProgressUpdate {
	return deliverycmd.GoalProgressUpdate{
		JobID:          strings.TrimSpace(payload.JobID),
		Locator:        normalizeGoalDeliveryLocator(payload.Locator),
		DeliveryFormat: goalDeliveryFormat(payload),
		Policy:         goalProgressPolicy(payload),
		Step:           strings.TrimSpace(step),
		Iteration:      normalizeGoalIteration(iteration),
		MaxIterations:  normalizeGoalMaxIterations(payload.MaxIterations),
		Kind:           kind,
		Text:           strings.TrimSpace(text),
		Plan:           goalProgressPlanSnapshot(plan),
		Sequence:       sequence,
	}
}

func dispatchGoalProgress(ctx context.Context, dispatcher actortransport.Dispatcher, update deliverycmd.GoalProgressUpdate) error {
	if dispatcher == nil {
		return actorlayer.TransientError(fmt.Errorf("actor dispatcher is required"))
	}
	env, err := deliverycmd.GoalProgressEnvelope(update)
	if err != nil {
		return actorlayer.PermanentError(fmt.Errorf("build goal progress envelope: %w", err))
	}
	if env.ID == "" {
		return nil
	}
	if _, err := dispatcher.Dispatch(ctx, env); err != nil {
		return actorlayer.TransientError(err)
	}
	return nil
}

func goalProgressEventPayload(update deliverycmd.GoalProgressUpdate) map[string]any {
	payload := map[string]any{
		"step":      strings.TrimSpace(update.Step),
		"iteration": normalizeGoalIteration(update.Iteration),
		"kind":      string(update.Kind),
	}
	if text := redactSecrets(strings.TrimSpace(update.Text)); text != "" {
		payload["text"] = text
	}
	return payload
}

func renderGoalProgressText(update deliverycmd.GoalProgressUpdate) string {
	body := redactSecrets(strings.TrimSpace(update.Text))
	return goaldelivery.RenderStepMessage(update.DeliveryFormat, update.Iteration, update.MaxIterations, update.Step, renderGoalProgressAction(update.Kind), body)
}

func renderGoalProgressAction(kind deliverycmd.GoalProgressKind) string {
	switch kind {
	case deliverycmd.GoalProgressKindOutput:
		return "update"
	case deliverycmd.GoalProgressKindCompleted:
		return "completed"
	default:
		return ""
	}
}

func normalizeGoalIteration(iteration int) int {
	if iteration <= 0 {
		return 1
	}
	return iteration
}

func goalProgressPlanSnapshot(plan *progress.PlanSnapshot) *deliverycmd.PlanSnapshot {
	if plan == nil {
		return nil
	}
	out := &deliverycmd.PlanSnapshot{Entries: make([]deliverycmd.PlanEntry, 0, len(plan.Entries))}
	for _, entry := range plan.Entries {
		out.Entries = append(out.Entries, deliverycmd.PlanEntry{
			Content: entry.Content,
			Status:  entry.Status,
		})
	}
	return out
}
