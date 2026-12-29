//go:build unit || (!integration && !e2e)

package actors

import (
	"context"
	"errors"
	"iter"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/turncmd"
	adkagent "google.golang.org/adk/v2/agent"
	adksession "google.golang.org/adk/v2/session"
)

func TestTerminalFailureNoticeExcludesCanceledSilentAutomaticExecution(t *testing.T) {
	for _, test := range []struct {
		name    string
		cause   error
		deliver bool
		source  string
		settles bool
	}{
		{"canceled", context.Canceled, true, turncmd.SourceTelegram, true},
		{"silent", errTerminalIterator, false, turncmd.SourceTelegram, false},
		{"automatic", errTerminalIterator, true, turncmd.SourceAuto, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			calls := 0
			actor, bus, payload := executionFailureActor(t, func(adkagent.InvocationContext) iter.Seq2[*adksession.Event, error] {
				return func(yield func(*adksession.Event, error) bool) { calls++; yield(nil, test.cause) }
			})
			payload.Deliver, payload.Source = test.deliver, test.source
			env, err := turncmd.SessionTurnEnvelope(payload)
			if err != nil {
				t.Fatal(err)
			}
			env.Attempt, env.MaxAttempts = 4, 5
			err = actor.Handle(t.Context(), env)
			if test.settles && err != nil {
				t.Fatalf("canceled turn outcome=%v,want settled", err)
			}
			if !test.settles && !errors.Is(err, test.cause) {
				t.Fatalf("outcome=%v,want iterator cause", err)
			}
			if calls != 1 || len(terminalNotices(t, bus)) != 0 {
				t.Fatalf("provider calls=%d terminalnotices=%d,want1/0", calls, len(terminalNotices(t, bus)))
			}
		})
	}
}
