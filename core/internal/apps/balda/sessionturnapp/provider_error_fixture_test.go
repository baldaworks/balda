package sessionturnapp

import (
	"context"
	"errors"

	"github.com/baldaworks/balda/core/internal/apps/balda/deliveryfmt"
)

// testTurnFailureRegistry exercises the consuming seam without transport imports.
type testTurnFailureRegistry struct {
	calls  int
	prefix string
	format deliveryfmt.DeliveryFormat
	err    error
}

func (r *testTurnFailureRegistry) RenderStructured(_ context.Context, _ string, typ deliveryfmt.MessageType, env any) (deliveryfmt.StructuredPresentation, error) {
	r.calls++
	typed, ok := env.(deliveryfmt.StructuredEnvelope[deliveryfmt.TurnFailure])
	if !ok || typ != deliveryfmt.TurnFailureDescriptor.Type {
		return deliveryfmt.StructuredPresentation{}, errors.New("unexpected failure descriptor")
	}
	if r.err != nil {
		return deliveryfmt.StructuredPresentation{}, r.err
	}
	format := r.format
	if format == "" {
		format = deliveryfmt.DeliveryFormatNone
	}
	return deliveryfmt.StructuredPresentation{Text: r.prefix + typed.Body.Text, DeliveryFormat: format}, nil
}
