//go:build unit || (!integration && !e2e)

package actors

import (
	"context"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/deliverycmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/session"
	"github.com/baldaworks/balda/core/internal/apps/balda/telegramref"
	"github.com/baldaworks/balda/core/internal/apps/balda/turncmd"
	"github.com/baldaworks/go-actorlayer"
	"github.com/rs/zerolog"
)

func TestIntegrationFIFOAndCancellation(t *testing.T) {
	ctx := t.Context()
	m, err := session.NewManager(session.ManagerParams{SessionStore: &fakeBaldaRestoreSessionStore{}})
	if err != nil {
		t.Fatal(err)
	}
	var targets []deliverycmd.Locator
	var turns, deliveries []actorlayer.Envelope
	for _, id := range []string{"02c6074d-6a2e-4ade-afd1-52ce2d229ed0", "999263c9-9b22-410b-b02c-b66159780d50"} {
		addr := telegramref.NewLocator(100, 9)
		addr.IntegrationID = id
		loc, err := m.ResolveLocator(ctx, addr)
		if err != nil {
			t.Fatal(err)
		}
		targets = append(targets, loc)
		in := turncmd.NormalizedInbound{Locator: loc, ID: "same-message", Text: "hello", Source: "telegram"}
		payload, err := in.SessionTurn()
		if err != nil {
			t.Fatal(err)
		}
		env, err := turncmd.SessionTurnEnvelope(payload)
		if err != nil {
			t.Fatal(err)
		}
		turns = append(turns, env)
		out, err := deliverycmd.PlainEnvelope("job", env.To, loc, "reply", "final")
		if err != nil {
			t.Fatal(err)
		}
		deliveries = append(deliveries, out)
	}
	for _, pair := range [][]actorlayer.Envelope{turns, deliveries} {
		if pair[0].To.Key == pair[1].To.Key || pair[0].DedupeKey == pair[1].DedupeKey {
			t.Fatalf("shared queue or dedupe key: %s, %s", pair[0].To.Key, pair[0].DedupeKey)
		}
	}
	d := &TurnDispatcher{logger: zerolog.Nop(), sessions: make(map[string]*sessionTurnQueue), stopCh: make(chan struct{})}
	defer func() { _ = d.Shutdown(context.Background()) }()
	release := make(chan struct{})
	defer close(release)
	canceled := make(chan struct{})
	for i, env := range turns {
		started := make(chan struct{})
		pos, err := enqueueTurn(d, ctx, TurnTask{SessionID: env.To.Key, Run: func(run context.Context) error {
			close(started)
			select {
			case <-run.Done():
				if i == 0 {
					close(canceled)
				}
				return run.Err()
			case <-release:
				return nil
			}
		}})
		if err != nil || pos != 0 {
			t.Fatalf("start %d: pos=%d err=%v", i, pos, err)
		}
		waitForSignal(t, started, "independent turn start")
		pos, err = enqueueTurn(d, ctx, TurnTask{SessionID: env.To.Key, Run: func(context.Context) error { return nil }})
		if err != nil || pos != 1 {
			t.Fatalf("queue %d: pos=%d err=%v", i, pos, err)
		}
	}
	for i, loc := range targets {
		active, dropped, err := d.CancelSession(loc, true)
		if err != nil || !active || dropped != 1 {
			t.Fatalf("cancel %d: active=%t dropped=%d err=%v", i, active, dropped, err)
		}
		if i == 0 {
			waitForSignal(t, canceled, "first connection cancellation")
		}
	}
}
