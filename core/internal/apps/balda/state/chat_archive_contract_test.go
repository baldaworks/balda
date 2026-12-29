//go:build integration && (sqlite || postgres)

package state

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/chatarchivecmd"
	adksession "google.golang.org/adk/v2/session"
)

func checkChatArchive(t *testing.T, open contractOpener) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "archive.db")
	p, err := open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if p != nil {
			_ = p.Close()
		}
	}()
	s := p.ChatArchive()
	now := time.Now().UTC()
	candidate := chatarchivecmd.Session{ID: "33c9805d-c079-4f04-a52b-77f0ce015d47", StableID: "tg-10-0", RuntimeID: "tg-10-0", Persistence: "sqlite", BootID: "boot", Location: chatarchivecmd.Location{Channel: "telegram", AddressKey: "10:0", Locator: "telegram:10:0", Audience: "personal", Subdivision: "root"}, StartedAt: now, ObservedAt: now}
	intent := chatarchivecmd.Intent{Token: "create-1", Kind: "fresh", Session: candidate, At: now}
	reserved, err := s.Begin(ctx, intent)
	if err != nil {
		t.Fatal(err)
	}
	again, err := s.Begin(ctx, reserved)
	if err != nil || again.Token != reserved.Token {
		t.Fatalf("retry reservation = %+v, %v", again, err)
	}
	conflicting := intent
	conflicting.Token = "other-operation"
	if _, err := s.Begin(ctx, conflicting); !errors.Is(err, chatarchivecmd.ErrConflict) {
		t.Fatalf("concurrent operation = %v", err)
	}
	live := SessionRecord{SessionID: candidate.StableID, UserID: "actual-user", ChannelType: "telegram", AddressKey: "10:0", AddressJSON: "{}", Status: "active"}
	if _, err := s.Activate(ctx, intent.Token, &live); err != nil {
		t.Fatal(err)
	}
	saved, found, err := p.Sessions().GetBySessionID(ctx, candidate.StableID)
	if err != nil || !found || saved.ArchiveID != candidate.ID {
		t.Fatalf("live archive binding = %+v,%t,%v", saved, found, err)
	}
	input := chatarchivecmd.Message{SessionID: candidate.ID, Source: "telegram:bot:message:1", Role: "user", Text: "hello", Speaker: chatarchivecmd.Speaker{Principal: "42", Name: "Anna"}, ObservedAt: now}
	first, err := s.Record(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	againMsg, err := s.Record(ctx, input)
	if err != nil || againMsg.Sequence != first.Sequence {
		t.Fatalf("dedupe = %+v,%v", againMsg, err)
	}
	changed := input
	changed.Text = "different"
	if _, err := s.Record(ctx, changed); !errors.Is(err, chatarchivecmd.ErrConflict) {
		t.Fatalf("immutable conflict = %v", err)
	}
	var wg sync.WaitGroup
	for n := range 24 {
		i := n % 12
		wg.Go(func() {
			m := input
			m.Source = fmt.Sprintf("message-%d", i)
			m.Text = fmt.Sprintf("text-%d", i)
			if _, err := s.Record(ctx, m); err != nil {
				t.Errorf("concurrent record: %v", err)
			}
		})
	}
	wg.Wait()
	page, err := s.Messages(ctx, candidate.ID, 0, 5)
	if err != nil || len(page) != 5 || page[0].Sequence != 9 || page[4].Sequence != 13 {
		t.Fatalf("recent page = %+v,%v", page, err)
	}
	older, err := s.Messages(ctx, candidate.ID, page[0].Sequence, 5)
	if err != nil || len(older) != 5 || older[4].Sequence != 8 {
		t.Fatalf("older page = %+v,%v", older, err)
	}
	// Deleting the live ADK history never touches the independent archive.
	if _, err := p.RuntimeSessions().Create(ctx, &adksession.CreateRequest{AppName: "archive-contract", UserID: "actual-user", SessionID: candidate.RuntimeID}); err != nil {
		t.Fatal(err)
	}
	if err := p.RuntimeSessions().Delete(ctx, &adksession.DeleteRequest{AppName: "archive-contract", UserID: "actual-user", SessionID: candidate.RuntimeID}); err != nil {
		t.Fatal(err)
	}
	if err := p.Sessions().DeleteBySessionID(ctx, candidate.StableID); err != nil {
		t.Fatal(err)
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	p = nil
	p, err = open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	s = p.ChatArchive()
	restored, err := s.Get(ctx, candidate.ID)
	if err != nil || restored.Location.Locator != candidate.Location.Locator {
		t.Fatalf("archive reopen=%+v,%v", restored, err)
	}
	messages, err := s.Messages(ctx, candidate.ID, 0, 100)
	if err != nil || len(messages) != 13 || messages[0].Speaker.Name != "Anna" {
		t.Fatalf("retained transcript=%+v,%v", messages, err)
	}
	// Intake retries keep their first epoch and observation time transactionally.
	admitted := input
	admitted.Source = "input:contract-original"
	location := candidate.Location
	location.Title = "Historical title"
	recorded, err := s.RecordInput(ctx, admitted, location)
	if err != nil {
		t.Fatal(err)
	}
	admitted.SessionID = "replacement"
	admitted.ObservedAt = admitted.ObservedAt.Add(time.Minute)
	location.Title = "Renamed"
	replay, err := s.RecordInput(ctx, admitted, location)
	if err != nil || replay.SessionID != candidate.ID || replay.Sequence != recorded.Sequence {
		t.Fatalf("input replay=%+v,%v", replay, err)
	}
	got, err := s.Get(ctx, candidate.ID)
	if err != nil || got.Location.Title != "Historical title" {
		t.Fatalf("immutable location=%+v,%v", got, err)
	}
	admitted.Text = "conflicting content"
	if _, err := s.RecordInput(ctx, admitted, location); !errors.Is(err, chatarchivecmd.ErrConflict) {
		t.Fatalf("input conflict=%v", err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := s.Record(cancelled, input); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled record=%v", err)
	}
}

func checkChatArchiveLifecycle(t *testing.T, open contractOpener) {
	p := newContractProvider(t, open)
	defer closeContractProvider(t, p)
	ctx := t.Context()
	s := p.ChatArchive()
	now := time.Now().UTC()
	rec := chatarchivecmd.Session{ID: "279fbf42-8955-44b7-b95b-51cd4e98ac33", StableID: "session-1", RuntimeID: "runtime-1", Persistence: "memory", BootID: "boot-1", StartedAt: now, ObservedAt: now, Location: chatarchivecmd.Location{Channel: "slackagent", AddressKey: "C1:1", Locator: "slackagent:C1:1"}}
	intent := chatarchivecmd.Intent{Token: "activation", Kind: "fresh", Session: rec, At: now}
	if _, err := s.Begin(ctx, intent); err != nil {
		t.Fatal(err)
	}
	// A live binding validation error rolls back archive activation too.
	invalid := SessionRecord{SessionID: "wrong"}
	if _, err := s.Activate(ctx, intent.Token, &invalid); !errors.Is(err, chatarchivecmd.ErrInvalid) {
		t.Fatalf("invalid binding=%v", err)
	}
	pending, err := s.Get(ctx, rec.ID)
	if err != nil || pending.Status != "pending" {
		t.Fatalf("rolled back activation=%+v,%v", pending, err)
	}
	if _, err := s.Activate(ctx, intent.Token, nil); err != nil {
		t.Fatal(err)
	}
	destruction := chatarchivecmd.Intent{Token: "reset", Kind: "destroy", Session: rec, OldID: rec.ID, Reason: "reset", At: now}
	if _, err := s.Begin(ctx, destruction); err != nil {
		t.Fatal(err)
	}
	if err := s.Complete(ctx, destruction.Token, "uncertain"); err != nil {
		t.Fatal(err)
	}
	unresolved, err := s.Pending(ctx, rec.Location.IntegrationID, rec.Location.Channel, rec.Location.AddressKey)
	if err != nil || unresolved.Outcome != "uncertain" {
		t.Fatalf("pending uncertain=%+v,%v", unresolved, err)
	}
	if err := s.Complete(ctx, destruction.Token, "retained"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Pending(ctx, rec.Location.IntegrationID, rec.Location.Channel, rec.Location.AddressKey); !errors.Is(err, chatarchivecmd.ErrNotFound) {
		t.Fatalf("resolved operation=%v", err)
	}
	destruction.Token = "reset-again"
	if _, err := s.Begin(ctx, destruction); err != nil {
		t.Fatal(err)
	}
	if err := s.Complete(ctx, destruction.Token, "destroyed"); err != nil {
		t.Fatal(err)
	}
	ended, err := s.Get(ctx, rec.ID)
	if err != nil || ended.Status != "ended" || ended.EndReason != "reset" || ended.EndedAt.IsZero() {
		t.Fatalf("destroyed archive=%+v,%v", ended, err)
	}
	late := chatarchivecmd.Message{SessionID: rec.ID, Source: "agent:" + rec.ID + ":turn-1", Role: "agent", Text: "late old output", ObservedAt: now}
	if _, err := s.Record(ctx, late); err != nil {
		t.Fatal(err)
	}
	second := rec
	second.ID = "84fa05ee-f13a-4b05-ab54-9c6393654021"
	second.PredecessorID = rec.ID
	second.StartedAt = now.Add(time.Second)
	second.ObservedAt = second.StartedAt
	intent = chatarchivecmd.Intent{Token: "replacement", Kind: "fresh", Session: second, OldID: rec.ID, At: second.StartedAt}
	if _, err := s.Begin(ctx, intent); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Activate(ctx, intent.Token, nil); err != nil {
		t.Fatal(err)
	}
	page, err := s.List(ctx, chatarchivecmd.Filter{Limit: 1})
	if err != nil || len(page) != 1 || page[0].ID != second.ID {
		t.Fatalf("recent sessions=%+v,%v", page, err)
	}
	older, err := s.List(ctx, chatarchivecmd.Filter{Limit: 1, BeforeAt: page[0].ObservedAt, BeforeID: page[0].ID})
	if err != nil || len(older) != 1 || older[0].ID != rec.ID {
		t.Fatalf("older sessions=%+v,%v", older, err)
	}
	messages, err := s.Messages(ctx, second.ID, 0, 10)
	if err != nil || len(messages) != 0 {
		t.Fatalf("replacement transcript=%+v,%v", messages, err)
	}
	replay, err := s.FindMessage(ctx, late.Source)
	if err != nil || replay.SessionID != rec.ID {
		t.Fatalf("late attribution=%+v,%v", replay, err)
	}
	// Dedupe identities must never silently move to a replacement lifetime.
	late.SessionID = second.ID
	if _, err := s.Record(ctx, late); !errors.Is(err, chatarchivecmd.ErrConflict) {
		t.Fatalf("epoch reassignment=%v", err)
	}
}

func checkChatArchiveRuntimeMetadata(t *testing.T, open contractOpener) {
	p := newContractProvider(t, open)
	defer closeContractProvider(t, p)
	now := time.Now().UTC()
	archive := chatarchivecmd.Session{
		ID: "6b81c897-b406-49eb-a98b-25bd22319c34", StableID: "runtime-metadata-session",
		RuntimeID: "runtime-metadata-session", Persistence: chatarchivecmd.PersistenceDurable, BootID: "runtime-metadata-boot", StartedAt: now, ObservedAt: now,
		Location: chatarchivecmd.Location{Channel: "telegram", AddressKey: "88:0", Locator: "telegram:88:0"},
	}
	intent := chatarchivecmd.Intent{Token: "runtime-metadata-activation", Kind: chatarchivecmd.KindFresh, Session: archive, At: now}
	if _, err := p.ChatArchive().Begin(t.Context(), intent); err != nil {
		t.Fatal(err)
	}
	live := SessionRecord{
		SessionID: archive.StableID, UserID: "user", ChannelType: archive.Location.Channel,
		AddressKey: archive.Location.AddressKey, AddressJSON: `{}`, AgentName: "agent",
		RuntimeSnapshotID: "snapshot-current", ProviderBindingJSON: testRuntimeBinding,
		RuntimeGeneration: 7, EffectiveModel: "model-current",
		RuntimeOutcome: string(RuntimeOperationOutcomeContextPreserved), Status: SessionStatusActive,
	}
	if _, err := p.ChatArchive().Activate(t.Context(), intent.Token, &live); err != nil {
		t.Fatal(err)
	}
	got, found, err := p.Sessions().GetBySessionID(t.Context(), live.SessionID)
	if err != nil || !found {
		t.Fatalf("GetBySessionID() = %+v, %t, %v", got, found, err)
	}
	if got.ArchiveID != archive.ID || got.RuntimeSnapshotID != live.RuntimeSnapshotID ||
		got.ProviderBindingJSON != live.ProviderBindingJSON || got.RuntimeGeneration != live.RuntimeGeneration ||
		got.EffectiveModel != live.EffectiveModel || got.RuntimeOutcome != live.RuntimeOutcome {
		t.Fatalf("activated runtime metadata = %+v", got)
	}
}

func checkChatArchiveReplacementCompatibility(t *testing.T, open contractOpener) {
	p := newContractProvider(t, open)
	defer closeContractProvider(t, p)
	store := p.ChatArchive()
	now := time.Now().UTC()
	location := chatarchivecmd.Location{Channel: "telegram", AddressKey: "replacement:0", Locator: "telegram:replacement:0"}
	predecessor := chatarchivecmd.Session{
		ID: "63d273ba-11c5-44ab-a39c-08a533f627a1", StableID: "replacement-stable",
		RuntimeID: "replacement-old", Persistence: chatarchivecmd.PersistenceDurable,
		BootID: "replacement-boot", StartedAt: now, ObservedAt: now, Location: location,
	}
	first := chatarchivecmd.Intent{Token: "replacement-first", Kind: chatarchivecmd.KindFresh, Session: predecessor, At: now}
	if _, err := store.Begin(t.Context(), first); err != nil {
		t.Fatal(err)
	}
	live := SessionRecord{
		SessionID: predecessor.StableID, UserID: "replacement-user", ChannelType: location.Channel,
		AddressKey: location.AddressKey, AddressJSON: "{}", RuntimeSnapshotID: "snapshot",
		Status: SessionStatusActive,
	}
	if _, err := store.Activate(t.Context(), first.Token, &live); err != nil {
		t.Fatal(err)
	}

	activeTarget := predecessor
	activeTarget.ID = "9175fb69-88dc-419c-8901-d779f2d863bb"
	activeTarget.RuntimeID = activeTarget.ID
	activeTarget.PredecessorID = predecessor.ID
	activeTarget.StartedAt = now.Add(time.Second)
	activeTarget.ObservedAt = activeTarget.StartedAt
	active := chatarchivecmd.Intent{
		Token: "replacement-active", Kind: chatarchivecmd.KindFresh, Session: activeTarget,
		OldID: predecessor.ID, Reason: "reset", At: activeTarget.StartedAt,
	}
	if _, err := store.Begin(t.Context(), active); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Activate(t.Context(), active.Token, &live); err != nil {
		t.Fatal(err)
	}
	gotOld, err := store.Get(t.Context(), predecessor.ID)
	if err != nil || gotOld.Status != chatarchivecmd.StatusEnded || gotOld.EndReason != active.Reason {
		t.Fatalf("atomic predecessor = %#v, %v", gotOld, err)
	}
	gotActive, err := store.Get(t.Context(), activeTarget.ID)
	if err != nil || gotActive.Status != chatarchivecmd.StatusActive {
		t.Fatalf("atomic target = %#v, %v", gotActive, err)
	}

	ended := chatarchivecmd.Session{
		ID: "31397d5e-88c5-477f-b06f-e689cbcc9a37", StableID: "ended-stable",
		RuntimeID: "ended-old", Persistence: chatarchivecmd.PersistenceDurable,
		BootID: "replacement-boot", StartedAt: now, ObservedAt: now,
		Location: chatarchivecmd.Location{Channel: "telegram", AddressKey: "ended:0", Locator: "telegram:ended:0"},
	}
	endedIntent := chatarchivecmd.Intent{Token: "replacement-ended-first", Kind: chatarchivecmd.KindFresh, Session: ended, At: now}
	if _, err := store.Begin(t.Context(), endedIntent); err != nil {
		t.Fatal(err)
	}
	if err := store.Complete(t.Context(), endedIntent.Token, chatarchivecmd.OutcomeAborted); err != nil {
		t.Fatal(err)
	}
	endedTarget := ended
	endedTarget.ID = "5cb6aa42-1bd8-4ac9-bb7b-1132d0845a40"
	endedTarget.RuntimeID = endedTarget.ID
	endedTarget.PredecessorID = ended.ID
	endedTarget.StartedAt = now.Add(time.Second)
	endedTarget.ObservedAt = endedTarget.StartedAt
	replacement := chatarchivecmd.Intent{
		Token: "replacement-ended-next", Kind: chatarchivecmd.KindFresh,
		Session: endedTarget, OldID: ended.ID, At: endedTarget.StartedAt,
	}
	if _, err := store.Begin(t.Context(), replacement); err != nil {
		t.Fatalf("ended-predecessor Begin() = %v", err)
	}
	if _, err := store.Activate(t.Context(), replacement.Token, nil); err != nil {
		t.Fatalf("ended-predecessor Activate() = %v", err)
	}
	gotEndedTarget, err := store.Get(t.Context(), endedTarget.ID)
	if err != nil || gotEndedTarget.Status != chatarchivecmd.StatusActive || gotEndedTarget.PredecessorID != ended.ID {
		t.Fatalf("ended-predecessor target = %#v, %v", gotEndedTarget, err)
	}
}

func checkChatArchiveLifecycleFences(t *testing.T, open contractOpener) {
	p := newContractProvider(t, open)
	defer closeContractProvider(t, p)
	s := p.ChatArchive()
	ctx := t.Context()
	now := time.Now().UTC()
	rec := chatarchivecmd.Session{ID: "279fbf42-8955-44b7-b95b-51cd4e98ac33", StableID: "session-1", RuntimeID: "runtime-1", Persistence: "memory", BootID: "boot-1", StartedAt: now, ObservedAt: now, Location: chatarchivecmd.Location{Channel: "telegram", AddressKey: "1:0", Locator: "telegram:1:0"}}
	intent := chatarchivecmd.Intent{Token: "failed-creation", Kind: "fresh", Session: rec, At: now}
	if _, err := s.Begin(ctx, intent); err != nil {
		t.Fatal(err)
	}
	if err := s.Complete(ctx, intent.Token, "aborted"); err != nil {
		t.Fatalf("abandon failed creation: %v", err)
	}
	replacement := rec
	replacement.ID = "84fa05ee-f13a-4b05-ab54-9c6393654021"
	intent.Token = "replacement"
	intent.Session = replacement
	if _, err := s.Begin(ctx, intent); err != nil {
		t.Fatalf("reserve after failed creation: %v", err)
	}
	if _, err := s.Activate(ctx, intent.Token, nil); err != nil {
		t.Fatal(err)
	}
	wrong := SessionRecord{SessionID: "wrong", AddressJSON: "{}"}
	if _, err := s.Activate(ctx, intent.Token, &wrong); !errors.Is(err, chatarchivecmd.ErrConflict) {
		t.Fatalf("changed activation retry=%v", err)
	}
	exact := chatarchivecmd.Intent{Token: "wrong-runtime", Kind: "exact", Session: replacement, At: now}
	exact.Session.RuntimeID = "different-runtime"
	if _, err := s.Begin(ctx, exact); !errors.Is(err, chatarchivecmd.ErrConflict) {
		t.Fatalf("wrong runtime exact restore=%v", err)
	}
	destroy := chatarchivecmd.Intent{Token: "cross-binding", Kind: "destroy", Session: replacement, OldID: replacement.ID, At: now}
	destroy.Session.Location.AddressKey = "2:0"
	if _, err := s.Begin(ctx, destroy); !errors.Is(err, chatarchivecmd.ErrConflict) {
		t.Fatalf("cross-binding destroy=%v", err)
	}
	destroy.Token = "destroy"
	destroy.Session = replacement
	if _, err := s.Begin(ctx, destroy); err != nil {
		t.Fatal(err)
	}
	if err := s.Complete(ctx, destroy.Token, "destroyed"); err != nil {
		t.Fatal(err)
	}
	exact.Token = "ended-restore"
	exact.Session = replacement
	if _, err := s.Begin(ctx, exact); !errors.Is(err, chatarchivecmd.ErrConflict) {
		t.Fatalf("ended exact restore=%v", err)
	}
}

func checkChatArchiveExactRecovery(t *testing.T, open contractOpener) {
	p := newContractProvider(t, open)
	defer closeContractProvider(t, p)
	s := p.ChatArchive()
	ctx := t.Context()
	now := time.Now().UTC()
	rec := chatarchivecmd.Session{ID: "279fbf42-8955-44b7-b95b-51cd4e98ac33", StableID: "session-1", RuntimeID: "runtime-1", Persistence: "sqlite", BootID: "boot-1", StartedAt: now, ObservedAt: now, Location: chatarchivecmd.Location{Channel: "telegram", AddressKey: "1:0", Locator: "telegram:1:0"}}
	intent := chatarchivecmd.Intent{Token: "fresh", Kind: "fresh", Session: rec, At: now}
	if _, err := s.Begin(ctx, intent); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Activate(ctx, intent.Token, nil); err != nil {
		t.Fatal(err)
	}
	intent.Token = "exact"
	intent.Kind = "exact"
	if _, err := s.Begin(ctx, intent); err != nil {
		t.Fatal(err)
	}
	if err := s.Complete(ctx, intent.Token, "uncertain"); err != nil {
		t.Fatal(err)
	}
	if err := s.Complete(ctx, intent.Token, "aborted"); !errors.Is(err, chatarchivecmd.ErrConflict) {
		t.Fatalf("abandon uncertain exact restore=%v", err)
	}
	recovered, err := s.Activate(ctx, intent.Token, nil)
	if err != nil || recovered.ID != rec.ID || recovered.Status != "active" {
		t.Fatalf("same epoch recovery=%+v,%v", recovered, err)
	}
}

func checkChatArchiveExactRuntimeLoss(t *testing.T, open contractOpener) {
	p := newContractProvider(t, open)
	defer closeContractProvider(t, p)
	s := p.ChatArchive()
	ctx := t.Context()
	now := time.Now().UTC()
	rec := chatarchivecmd.Session{ID: "279fbf42-8955-44b7-b95b-51cd4e98ac33", StableID: "session-1", RuntimeID: "runtime-1", Persistence: "sqlite", BootID: "boot-1", StartedAt: now, ObservedAt: now, Location: chatarchivecmd.Location{Channel: "telegram", AddressKey: "1:0", Locator: "telegram:1:0"}}
	intent := chatarchivecmd.Intent{Token: "fresh", Kind: "fresh", Session: rec, At: now}
	if _, err := s.Begin(ctx, intent); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Activate(ctx, intent.Token, nil); err != nil {
		t.Fatal(err)
	}
	intent.Token = "exact"
	intent.Kind = "exact"
	intent.Reason = "runtime_lost"
	if _, err := s.Begin(ctx, intent); err != nil {
		t.Fatal(err)
	}
	if err := s.Complete(ctx, intent.Token, "uncertain"); err != nil {
		t.Fatal(err)
	}
	if err := s.Complete(ctx, intent.Token, "destroyed"); err != nil {
		t.Fatalf("resolve proven runtime loss: %v", err)
	}
	old, err := s.Get(ctx, rec.ID)
	if err != nil || old.Status != "ended" {
		t.Fatalf("lost epoch=%+v,%v", old, err)
	}
	intent.Token = "replacement"
	intent.Kind = "fresh"
	intent.Session.ID = "84fa05ee-f13a-4b05-ab54-9c6393654021"
	if _, err := s.Begin(ctx, intent); err != nil {
		t.Fatalf("replacement after proven loss: %v", err)
	}
}

func checkChatArchiveMemoryBoot(t *testing.T, open contractOpener) {
	p, err := open(t.Context(), filepath.Join(t.TempDir(), "memory-archive.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = p.Close() }()
	s := p.ChatArchive()
	now := time.Now().UTC()
	for n, kind := range []string{"former-active", "former-pending", "current", "durable"} {
		rec := chatarchivecmd.Session{ID: fmt.Sprintf("33c9805d-c079-4f04-a52b-%012d", n+1), StableID: kind, RuntimeID: kind, Persistence: chatarchivecmd.PersistenceMemory, BootID: "former", Location: chatarchivecmd.Location{Channel: "telegram", AddressKey: kind, Locator: "telegram:" + kind}, StartedAt: now, ObservedAt: now}
		if kind == "current" {
			rec.BootID = "current"
		}
		if kind == "durable" {
			rec.Persistence = chatarchivecmd.PersistenceDurable
		}
		i, err := s.Begin(t.Context(), chatarchivecmd.Intent{Token: kind, Kind: chatarchivecmd.KindFresh, Session: rec, At: now})
		if err != nil {
			t.Fatal(err)
		}
		if kind != "former-pending" {
			if _, err := s.Activate(t.Context(), i.Token, nil); err != nil {
				t.Fatal(err)
			}
		}
	}
	for range 2 {
		if err := s.ReconcileMemory(t.Context(), "current"); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := s.List(t.Context(), chatarchivecmd.Filter{Limit: 50})
	if err != nil || len(rows) != 4 {
		t.Fatalf("rows=%#v, %v", rows, err)
	}
	for _, row := range rows {
		ended := row.StableID == "former-active" || row.StableID == "former-pending"
		if ended && (row.Status != chatarchivecmd.StatusEnded || row.EndReason != "interrupted") {
			t.Fatalf("former lifetime=%#v", row)
		}
		if !ended && row.Status != chatarchivecmd.StatusActive {
			t.Fatalf("unrelated lifetime changed=%#v", row)
		}
	}
	if _, err := s.Pending(t.Context(), "", "telegram", "former-pending"); !errors.Is(err, chatarchivecmd.ErrNotFound) {
		t.Fatalf("former pending operation=%v", err)
	}
}
