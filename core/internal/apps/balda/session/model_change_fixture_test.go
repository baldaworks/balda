package session

import (
	"context"

	"github.com/baldaworks/balda/core/internal/apps/balda/hookcmd"
)

const modelColdSnapshotID = "snapshot"

type modelStartHooks struct {
	events []hookcmd.Event
	err    error
}

func (h *modelStartHooks) Run(_ context.Context, event hookcmd.Event) (hookcmd.Result, error) {
	h.events = append(h.events, event)
	return hookcmd.Result{}, h.err
}

const (
	modelChangeTargetModel   = "model-2"
	modelChangeOtherModel    = "other-model"
	modelControlCallOrder    = "validate,change"
	modelValidationCallOrder = "validate"
)
