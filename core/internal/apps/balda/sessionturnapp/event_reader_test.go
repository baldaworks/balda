//go:build unit || (!integration && !e2e)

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

	"github.com/baldaworks/balda/core/internal/apps/balda/appports"
	"github.com/baldaworks/balda/core/internal/apps/balda/automode"
	"github.com/baldaworks/balda/core/internal/apps/balda/turnstatuscmd"
	"github.com/rs/zerolog"
	adkagent "google.golang.org/adk/v2/agent"
	adksession "google.golang.org/adk/v2/session"
	"google.golang.org/genai"
)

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

func TestExecuteCompletesAfterOversizedInlineData(t *testing.T) {
	r, id := newCaptureTestRunner(t, func(invocation string) []*adksession.Event {
		image := adksession.NewEvent(t.Context(), invocation)
		image.Partial = true
		image.Content = genai.NewContentFromParts(
			[]*genai.Part{genai.NewPartFromBytes(make([]byte, maxQueuedBytes+1), "image/png")},
			genai.RoleModel,
		)
		final := adksession.NewEvent(t.Context(), invocation)
		final.TurnComplete = true
		final.Content = genai.NewContentFromText("Image ready.", genai.RoleModel)
		return []*adksession.Event{image, final}
	})
	capture := &captureHook{}
	service := NewTurnExecutionServiceWithJobEventsAndCapture(nil, nil, nil, zerolog.Nop(), automode.DefaultMaxTurns, capture)
	var observed int
	service.turnActivity = drainStatusRecorder{observe: func(context.Context, turnstatuscmd.ActivityKind) error {
		observed++
		return nil
	}}
	err := service.Execute(t.Context(), ExecutionRequest{
		Text: "make an image", Runner: r, UserID: "tg-101", AgentSessionID: id,
		SessionID: "drain", MessageID: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if observed != 2 {
		t.Fatalf("observed %d events, want image and final response", observed)
	}
	if len(capture.turns) != 1 || capture.turns[0].AssistantText != "Image ready." {
		t.Fatalf("captured turns = %+v, want one completed turn with the final response", capture.turns)
	}
}

func TestReaderPreservesEventsBeforeError(t *testing.T) {
	failure := errors.New("provider stopped")
	produced := make(chan struct{})
	values := []int64{1<<54 + 1}
	payload := []byte{1}
	event := &adksession.Event{}
	event.CustomMetadata = map[string]any{"values": values, "payload": payload}
	run := func(context.Context) iter.Seq2[*adksession.Event, error] {
		return func(yield func(*adksession.Event, error) bool) {
			for i := range 2 {
				event.ID = string(rune('A' + i))
				if !yield(event, nil) {
					return
				}
				values[0]++
				payload[0]++
			}
			close(produced)
			yield(nil, failure)
		}
	}
	var ids []string
	var terminal error
	for e, err := range readTurnEvents(t.Context(), run) {
		if err != nil {
			terminal = err
			break
		}
		<-produced
		i := len(ids)
		if got := e.CustomMetadata["values"].([]int64)[0]; got != 1<<54+1+int64(i) {
			t.Fatalf("typed metadata: %d", got)
		}
		if got := e.CustomMetadata["payload"].([]byte)[0]; got != byte(i+1) {
			t.Fatalf("binary data: %d", got)
		}
		ids = append(ids, e.ID)
	}
	if !slices.Equal(ids, []string{"A", "B"}) || !errors.Is(terminal, failure) {
		t.Fatalf("events %v, error %v", ids, terminal)
	}
}

func TestReaderBacklogBoundaries(t *testing.T) {
	base := &adksession.Event{}
	_, overhead, err := snapshotTurnEvent(base)
	if err != nil {
		t.Fatal(err)
	}
	exact := &adksession.Event{ID: strings.Repeat("x", maxQueuedBytes-overhead)}
	for _, tt := range []struct {
		name        string
		event       *adksession.Event
		count, want int
		overflow    bool
	}{
		{"exact", exact, 1, 1, false},
		{"bytes", exact, 2, 1, true},
		{"items", base, maxQueuedEvents + 1, maxQueuedEvents, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			first, drained := make(chan struct{}), make(chan struct{})
			run := func(context.Context) iter.Seq2[*adksession.Event, error] {
				return func(yield func(*adksession.Event, error) bool) {
					defer close(drained)
					if !yield(base, nil) {
						return
					}
					<-first
					for range tt.count {
						if !yield(tt.event, nil) {
							return
						}
					}
				}
			}
			var count int
			var result error
			for _, err := range readTurnEvents(t.Context(), run) {
				if err != nil {
					result = err
					break
				}
				if count == 0 {
					close(first)
					<-drained
				}
				count++
			}
			if count != tt.want+1 || (result != nil) != tt.overflow || tt.overflow && !errors.Is(result, errTurnBacklogFull) {
				t.Fatalf("received %d, error %v", count, result)
			}
		})
	}
}

func TestReaderReleasesBudgetAndJoinsOnStop(t *testing.T) {
	advance := make(chan struct{})
	stopped := make(chan struct{})
	event := &adksession.Event{ID: strings.Repeat("y", maxQueuedBytes/2)}
	run := func(ctx context.Context) iter.Seq2[*adksession.Event, error] {
		return func(yield func(*adksession.Event, error) bool) {
			defer close(stopped)
			for {
				if !yield(event, nil) {
					return
				}
				select {
				case <-advance:
				case <-ctx.Done():
					return
				}
			}
		}
	}
	count := 0
	for _, err := range readTurnEvents(t.Context(), run) {
		if err != nil {
			t.Fatal(err)
		}
		count++
		if count == 5 {
			break
		}
		advance <- struct{}{}
	}
	select {
	case <-stopped:
	default:
		t.Fatal("reader still running")
	}
}

func TestReaderPreservesOpaqueEventAndOriginalUsageDelta(t *testing.T) {
	type opaque struct{ value string }
	value := &opaque{value: "during yield"}
	event := &adksession.Event{}
	event.Output = value
	event.UsageMetadata = &genai.GenerateContentResponseUsageMetadata{TotalTokenCount: 17}
	annotated := false
	run := func(context.Context) iter.Seq2[*adksession.Event, error] {
		return func(yield func(*adksession.Event, error) bool) {
			if !yield(event, nil) {
				return
			}
			_, annotated = event.Actions.StateDelta["balda:last_usage"]
			value.value = "after yield"
		}
	}
	for got, err := range readTurnEvents(t.Context(), run) {
		if err != nil {
			t.Fatal(err)
		}
		if got.Output != value || value.value != "during yield" {
			t.Fatal("lost opaque value or its lifetime")
		}
	}
	if !annotated || value.value != "after yield" {
		t.Fatal("runner did not observe usage or resume")
	}
}
