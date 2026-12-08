package sessionturnapp

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/baldaworks/balda/internal/apps/balda/turnstatuscmd"
)

const (
	maxPendingUpdates = 256
	maxPendingBytes   = 8 << 20
)

var errProgressQueueFull = errors.New("session turn progress queue exhausted")

type turnEventUpdate struct {
	progress SessionProgressUpdate
	kind     turnstatuscmd.ActivityKind
	at       time.Time
	terminal bool
}

// Each turn owns its worker. A stalled transport must not hold up the
// provider reader or allow a partial result to be reported as successful.
type turnEventWorker struct {
	ctx          context.Context
	cancel       context.CancelCauseFunc
	done         chan struct{}
	wake         chan struct{}
	mu           sync.Mutex
	pending      []turnEventUpdate
	pendingBytes int
	finished     bool
	combine      bool
}

func newTurnEventWorker(ctx context.Context, cancel context.CancelCauseFunc, combine bool, handle func(context.Context, turnEventUpdate) error) *turnEventWorker {
	w := &turnEventWorker{ctx: ctx, cancel: cancel, done: make(chan struct{}), wake: make(chan struct{}, 1), combine: combine}
	go func() {
		defer close(w.done)
		for {
			select {
			case <-ctx.Done():
				return
			case <-w.wake:
			}
			w.mu.Lock()
			batch, finished := w.pending, w.finished
			w.pending = nil
			w.pendingBytes = 0
			w.mu.Unlock()
			for _, update := range batch {
				if ctx.Err() != nil {
					return
				}
				if err := handle(ctx, update); err != nil {
					cancel(err)
					return
				}
			}
			if finished {
				return
			}
		}
	}()
	return w
}

func (w *turnEventWorker) notify() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

func (w *turnEventWorker) submit(update turnEventUpdate) error {
	if err := context.Cause(w.ctx); err != nil {
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	size := update.payloadBytes()
	if size <= maxPendingBytes-w.pendingBytes {
		if n := len(w.pending); w.combine && n > 0 && w.pending[n-1].combineActivity(update) {
			w.pendingBytes += size
			return nil
		}
		if len(w.pending) < maxPendingUpdates {
			w.pending = append(w.pending, update)
			w.pendingBytes += size
			w.notify()
			return nil
		}
	}
	w.cancel(errProgressQueueFull)
	return context.Cause(w.ctx)
}

func (u *turnEventUpdate) payloadBytes() int {
	size := len(u.progress.PlanProgressText) + len(u.progress.ReasoningText) + len(u.progress.VisibleResponseText)
	for _, entry := range u.progress.Plan.Entries {
		size += len(entry.Content) + len(entry.Status)
	}
	return size
}

// Consecutive provider activity can share one heartbeat and one contiguous
// visible-text delta. Keep plan, thought and tool boundaries in their order.
func (u *turnEventUpdate) combineActivity(next turnEventUpdate) bool {
	if u.terminal || next.terminal || u.kind != turnstatuscmd.ActivityProvider || next.kind != u.kind ||
		u.progress.HasThoughtUpdate || next.progress.HasThoughtUpdate || u.progress.HasPlanUpdate || next.progress.HasPlanUpdate ||
		u.progress.HasVisibleResponseText != next.progress.HasVisibleResponseText ||
		len(u.progress.VisibleResponseText)+len(next.progress.VisibleResponseText) > 32*1024 {
		return false
	}
	u.progress.VisibleResponseText += next.progress.VisibleResponseText
	u.at = next.at
	return true
}

func (w *turnEventWorker) finish() error {
	w.mu.Lock()
	w.finished = true
	w.mu.Unlock()
	w.notify()
	<-w.done
	return context.Cause(w.ctx)
}
