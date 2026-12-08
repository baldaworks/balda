package sessionturnapp

import (
	"context"
	"errors"
	"iter"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/baldaworks/balda/internal/apps/balda/appports"
	"github.com/baldaworks/balda/internal/apps/balda/automode"
	"github.com/baldaworks/balda/internal/apps/balda/turnstatuscmd"
	"github.com/rs/zerolog"
	adkagent "google.golang.org/adk/v2/agent"
	adksession "google.golang.org/adk/v2/session"
	"google.golang.org/genai"
)

func TestTurnEventWorkerDrainsBurstWithDeliveryPaused(t *testing.T) {
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	entered, resume := make(chan struct{}), make(chan struct{})
	var text strings.Builder
	var terminal bool
	w := newTurnEventWorker(ctx, cancel, true, func(ctx context.Context, u turnEventUpdate) error {
		if text.Len() == 0 {
			close(entered)
			select {
			case <-resume:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		if terminal {
			t.Error("received progress after completion")
		}
		terminal = u.terminal
		text.WriteString(u.progress.VisibleResponseText)
		return nil
	})
	update := turnEventUpdate{kind: turnstatuscmd.ActivityProvider, progress: SessionProgressUpdate{HasVisibleResponseText: true, VisibleResponseText: "ab"}}
	if err := w.submit(update); err != nil {
		t.Fatal(err)
	}
	<-entered
	for range 2000 {
		if err := w.submit(update); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.submit(turnEventUpdate{terminal: true}); err != nil {
		t.Fatal(err)
	}
	close(resume)
	if err := w.finish(); err != nil {
		t.Fatal(err)
	}
	if !terminal || text.String() != strings.Repeat("ab", 2001) {
		t.Fatalf("terminal=%t, delivered %d bytes", terminal, text.Len())
	}
}

type drainProgressFunc func(context.Context, SessionProgressUpdate) (SessionProgressResult, error)

func (f drainProgressFunc) HandleNonTerminal(ctx context.Context, update SessionProgressUpdate) (SessionProgressResult, error) {
	return f(ctx, update)
}

type drainStatusRecorder struct {
	appports.TurnStatusRecorder
	observe func(context.Context, turnstatuscmd.ActivityKind) error
}

func (r drainStatusRecorder) Observe(ctx context.Context, kind turnstatuscmd.ActivityKind, _ time.Time) error {
	return r.observe(ctx, kind)
}

func TestExecuteReadsWhileProgressOrStatusIsPaused(t *testing.T) {
	for _, blocked := range []string{"progress", "status"} {
		t.Run(blocked, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			entered, drained := make(chan struct{}), make(chan struct{})
			var once sync.Once
			wait := func(ctx context.Context) error {
				once.Do(func() { close(entered) })
				select {
				case <-drained:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			chunks := []string{" first ", " ", "second\n"}
			ag, err := adkagent.New(adkagent.Config{Name: "drain", Run: func(ic adkagent.InvocationContext) iter.Seq2[*adksession.Event, error] {
				return func(yield func(*adksession.Event, error) bool) {
					for i, chunk := range chunks {
						ev := adksession.NewEvent(ic, ic.InvocationID())
						ev.Partial = true
						ev.Content = genai.NewContentFromText(chunk, genai.RoleModel)
						if !yield(ev, nil) {
							return
						}
						if i == 0 {
							select {
							case <-entered:
							case <-ctx.Done():
								return
							}
						}
					}
					plan := adksession.NewEvent(ic, ic.InvocationID())
					plan.CustomMetadata = map[string]any{"acp_plan": map[string]any{"entries": []any{map[string]any{"content": "verify"}}}}
					if !yield(plan, nil) {
						return
					}
					tool := adksession.NewEvent(ic, ic.InvocationID())
					tool.Content = &genai.Content{Role: genai.RoleModel, Parts: []*genai.Part{{FunctionCall: &genai.FunctionCall{Name: "check", ID: "1"}}}}
					if !yield(tool, nil) {
						return
					}
					close(drained)
					done := adksession.NewEvent(ic, ic.InvocationID())
					done.TurnComplete = true
					done.Content = genai.NewContentFromText(strings.Join(chunks, ""), genai.RoleModel)
					yield(done, nil)
				}
			}})
			if err != nil {
				t.Fatal(err)
			}
			runner, id := newCaptureTestRunnerForAgent(t, ag)
			s := NewTurnExecutionServiceWithJobEventsAndCapture(nil, nil, nil, zerolog.Nop(), automode.DefaultMaxTurns, nil)
			var kinds []turnstatuscmd.ActivityKind
			s.turnActivity = drainStatusRecorder{observe: func(ctx context.Context, kind turnstatuscmd.ActivityKind) error {
				kinds = append(kinds, kind)
				if blocked == "status" {
					return wait(ctx)
				}
				return nil
			}}
			var got strings.Builder
			emitter := drainProgressFunc(func(ctx context.Context, u SessionProgressUpdate) (SessionProgressResult, error) {
				got.WriteString(u.VisibleResponseText)
				if blocked == "progress" {
					return SessionProgressResult{}, wait(ctx)
				}
				return SessionProgressResult{}, nil
			})
			err = s.Execute(ctx, ExecutionRequest{Text: "test", Runner: runner, AgentSessionID: id, SessionID: "drain", UserID: "tg-101", ProgressEmitter: emitter})
			if err != nil {
				t.Fatal(err)
			}
			wantKinds := []turnstatuscmd.ActivityKind{turnstatuscmd.ActivityProvider, turnstatuscmd.ActivityProvider, turnstatuscmd.ActivityProvider, turnstatuscmd.ActivityProgress, turnstatuscmd.ActivityToolCall, turnstatuscmd.ActivityProvider}
			if !slices.Equal(kinds, wantKinds) {
				t.Fatalf("activity order %v, want %v", kinds, wantKinds)
			}
			if got.String() != strings.Join(chunks, "") {
				t.Fatalf("received %q", got.String())
			}
		})
	}
}

func TestTurnEventWorkerStopsOnOverloadAndHandlerFailure(t *testing.T) {
	for _, overload := range []bool{false, true} {
		ctx, cancel := context.WithCancelCause(t.Context())
		entered := make(chan struct{})
		failure := errors.New("progress dispatch failed")
		w := newTurnEventWorker(ctx, cancel, false, func(ctx context.Context, _ turnEventUpdate) error {
			close(entered)
			if overload {
				<-ctx.Done()
				return ctx.Err()
			}
			return failure
		})
		if err := w.submit(turnEventUpdate{}); err != nil {
			t.Fatal(err)
		}
		<-entered
		if overload {
			for range maxPendingUpdates {
				if err := w.submit(turnEventUpdate{}); err != nil {
					t.Fatal(err)
				}
			}
			failure = errProgressQueueFull
			if err := w.submit(turnEventUpdate{}); !errors.Is(err, failure) {
				t.Fatalf("overload: %v", err)
			}
		}
		if err := w.finish(); !errors.Is(err, failure) {
			t.Fatalf("finish: %v", err)
		}
		cancel(nil)
	}
}

func TestTurnEventWorkerRejectsOversizedUpdate(t *testing.T) {
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	w := newTurnEventWorker(ctx, cancel, true, func(context.Context, turnEventUpdate) error {
		t.Error("dispatched oversized update")
		return nil
	})
	update := turnEventUpdate{progress: SessionProgressUpdate{ReasoningText: strings.Repeat("x", maxPendingBytes+1)}}
	if err := w.submit(update); !errors.Is(err, errProgressQueueFull) {
		t.Fatalf("submit: %v", err)
	}
	if err := w.finish(); !errors.Is(err, errProgressQueueFull) {
		t.Fatalf("finish: %v", err)
	}
}

func TestExecuteCancellationReleasesStalledProgress(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	entered := make(chan struct{})
	emitter := drainProgressFunc(func(ctx context.Context, _ SessionProgressUpdate) (SessionProgressResult, error) {
		close(entered)
		<-ctx.Done()
		return SessionProgressResult{}, ctx.Err()
	})
	r, id := newCaptureTestRunner(t, func(invocation string) []*adksession.Event {
		progress := adksession.NewEvent(ctx, invocation)
		progress.Partial = true
		progress.Content = genai.NewContentFromText("hello", genai.RoleModel)
		final := adksession.NewEvent(ctx, invocation)
		final.TurnComplete = true
		return []*adksession.Event{progress, final}
	})
	go func() {
		select {
		case <-entered:
			cancel()
		case <-ctx.Done():
		}
	}()
	capture := &captureHook{}
	s := NewTurnExecutionServiceWithJobEventsAndCapture(nil, nil, nil, zerolog.Nop(), automode.DefaultMaxTurns, capture)
	err := s.Execute(ctx, ExecutionRequest{Text: "test", Runner: r, UserID: "tg-101", AgentSessionID: id, SessionID: "drain", ProgressEmitter: emitter})
	if !errors.Is(err, context.Canceled) || len(capture.turns) != 0 {
		t.Fatalf("err=%v, completed turns=%d", err, len(capture.turns))
	}
}
