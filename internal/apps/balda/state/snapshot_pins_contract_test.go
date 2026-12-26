//go:build integration && (sqlite || postgres)

package state

import (
	"path/filepath"
	"testing"
	"time"
)

func checkSnapshotPins(t *testing.T, open contractOpener) {
	t.Helper()
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "pins.db")
	p, err := open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { closeContractProvider(t, p) }()
	putRuntimeSession(t, p, "pin", "archive-one", 4)
	intent := testRuntimeIntent("pin-next", "pin", "a", time.Now().UTC())
	if _, err := p.RuntimeOperations().Begin(ctx, intent); err != nil {
		t.Fatal(err)
	}
	before, found, err := p.Sessions().GetBySessionID(ctx, "pin")
	if err != nil || !found {
		t.Fatal("missing session", err)
	}
	pins := p.SnapshotPins()
	replacements := map[string]string{"snapshot-old": "new-one", "snapshot-next": "new-two"}
	if err := p.AppKV().SetJSON(ctx, "runtime_catalog_snapshot:new-one", map[string]string{"id": "new-one"}); err != nil {
		t.Fatal(err)
	}
	if err := pins.MigrateSnapshotPins(ctx, replacements); err == nil {
		t.Fatal("accepted missing destination")
	}
	if got, _, err := p.Sessions().GetBySessionID(ctx, "pin"); err != nil || got != before {
		t.Fatal("partial pin update", err)
	}
	if err := p.AppKV().SetJSON(ctx, "runtime_catalog_snapshot:new-two", map[string]string{"id": "new-two"}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := pins.MigrateSnapshotPins(ctx, replacements); err != nil {
			t.Fatal(err)
		}
	}
	before.RuntimeSnapshotID = "new-one"
	if got, _, err := p.Sessions().GetBySessionID(ctx, "pin"); err != nil || got != before {
		t.Fatal("unexpected session metadata", err)
	}
	if got := getRuntimeOperation(t, p.RuntimeOperations(), intent.OperationID); got.TargetSnapshotID != "new-two" || got.InputHash != intent.InputHash {
		t.Fatal("pending target not migrated")
	}
	ids, err := pins.PinnedSnapshotIDs(ctx)
	if err != nil || len(ids) != 2 {
		t.Fatal("expected both retained pins", err)
	}
}
