package deliverycmd

import (
	"fmt"
	"strings"

	"github.com/baldaworks/go-actorlayer"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliveryfmt"
)

type GoalProgressKind string

const (
	GoalProgressKindPlan      GoalProgressKind = "plan"
	GoalProgressKindOutput    GoalProgressKind = "output"
	GoalProgressKindCompleted GoalProgressKind = "completed"
)

type GoalProgressUpdate struct {
	JobID          string
	Locator        Locator
	DeliveryFormat deliveryfmt.DeliveryFormat
	Policy         ProgressPolicy
	Step           string
	Iteration      int
	MaxIterations  int
	Kind           GoalProgressKind
	Text           string
	Plan           *PlanSnapshot
	Sequence       int
}

func GoalProgressEnvelope(update GoalProgressUpdate) (actorlayer.Envelope, error) {
	from := actorlayer.ActorAddress{Target: actorTypeGoalkeeper, Key: strings.TrimSpace(update.JobID)}
	switch update.Kind {
	case GoalProgressKindPlan:
		message := strings.TrimSpace(update.Text)
		if message == "" {
			return actorlayer.Envelope{}, nil
		}
		return ProgressPlanUpdateEnvelope(
			strings.TrimSpace(update.JobID),
			from,
			update.Locator,
			update.Policy,
			update.Policy.PlanUpdates,
			update.Plan,
			message,
			goalProgressDedupeSuffix(update),
		)
	case GoalProgressKindOutput, GoalProgressKindCompleted:
		message := strings.TrimSpace(update.Text)
		if message == "" {
			return actorlayer.Envelope{}, nil
		}
		return AgentReplyEnvelopeWithFormat(
			strings.TrimSpace(update.JobID),
			from,
			update.Locator,
			update.DeliveryFormat,
			message,
			goalProgressDedupeSuffix(update),
		)
	default:
		return actorlayer.Envelope{}, fmt.Errorf("unsupported goal progress kind %q", update.Kind)
	}
}

const actorTypeGoalkeeper = "goalkeeper"

func goalProgressDedupeSuffix(update GoalProgressUpdate) string {
	iteration := update.Iteration
	if iteration <= 0 {
		iteration = 1
	}
	return fmt.Sprintf("progress:%s:%s:%d:%03d", update.Kind, strings.TrimSpace(update.Step), iteration, update.Sequence)
}
