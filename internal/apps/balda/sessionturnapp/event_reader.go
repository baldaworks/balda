package sessionturnapp

import (
	"context"
	"errors"
	"iter"
	"sync/atomic"

	adksession "google.golang.org/adk/v2/session"
)

const (
	maxQueuedBytes  = 1 << 20
	maxQueuedEvents = 256
)

var errTurnBacklogFull = errors.New("session turn event backlog exceeded its limit")

type queuedEvent struct {
	event  *adksession.Event
	size   int
	direct chan *adksession.Event
}

// readTurnEvents keeps provider reads independent of progress and status I/O.
// The producer owns the error until close(queue); it never needs an extra
// queue slot to report the failure after the accepted prefix.
func readTurnEvents(ctx context.Context, run func(context.Context) iter.Seq2[*adksession.Event, error]) iter.Seq2[*adksession.Event, error] {
	return func(yield func(*adksession.Event, error) bool) {
		readerCtx, cancel := context.WithCancel(ctx)
		queue := make(chan queuedEvent, maxQueuedEvents)
		done := make(chan struct{})
		stopped := make(chan struct{})
		handled := make(chan struct{})
		var pending atomic.Int64
		var result error
		go func() {
			defer close(done)
			defer close(queue)
			for event, err := range run(readerCtx) {
				if err != nil {
					result = err
					cancel()
					break
				}
				if readerCtx.Err() != nil {
					break
				}
				if event == nil {
					continue
				}
				annotateTurnUsage(event)
				owned, size, err := snapshotTurnEvent(event)
				item := queuedEvent{event: owned, size: size}
				if errors.Is(err, errBorrowTurnEvent) || errors.Is(err, errTurnBacklogFull) {
					// An opaque or oversized event stays with the iterator
					// until the consumer returns. Only a rendezvous enters the FIFO.
					item.direct = make(chan *adksession.Event)
				} else if err != nil {
					result = err
					cancel()
					break
				}
				if pending.Add(int64(size)) <= maxQueuedBytes {
					select {
					case queue <- item:
					default:
						result = errTurnBacklogFull
					}
				} else {
					result = errTurnBacklogFull
				}
				if result != nil {
					cancel()
					break
				}
				if item.direct != nil {
					select {
					case item.direct <- event:
					case <-stopped:
						return
					}
					select {
					case <-handled:
					case <-stopped:
						return
					}
				}
				if event.TurnComplete {
					break
				}
			}
		}()
		defer func() { close(stopped); cancel(); <-done }()
		for item := range queue {
			pending.Add(-int64(item.size))
			if err := ctx.Err(); err != nil {
				yield(nil, err)
				return
			}
			if item.direct != nil {
				item.event = <-item.direct
			}
			if !yield(item.event, nil) {
				return
			}
			if item.direct != nil {
				handled <- struct{}{}
			}
		}
		if result != nil {
			yield(nil, result)
		} else if err := ctx.Err(); err != nil {
			yield(nil, err)
		}
	}
}
