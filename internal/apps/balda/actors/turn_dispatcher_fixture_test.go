package actors

import (
	"context"
)

func enqueueTurn(dispatcher *TurnDispatcher, ctx context.Context, task TurnTask) (int, error) {
	_, position, err := dispatcher.Enqueue(ctx, task)
	return position, err
}
