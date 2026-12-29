//go:build integration && (sqlite || postgres)

package state

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/hookcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/plugincmd"
)

func checkPackageHookAuthority(t *testing.T, open contractOpener) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "package-hook.db")
	p, openErr := open(ctx, path)
	if openErr != nil {
		t.Fatal(openErr)
	}
	defer func() { closeContractProvider(t, p) }()
	auth := pluginContractAuthority(t, p)
	s := p.PluginManagement()
	now := auth.At
	observe := func() PluginObservation {
		o, err := s.ObservePlugin(ctx, "demo")
		if err != nil {
			t.Fatal(err)
		}
		return o
	}
	check := func(want int) {
		t.Helper()
		rows, err := s.EligibleHooks(ctx)
		if err != nil || len(rows) != want {
			t.Fatalf("eligible=%v, want %d, err=%v", rows, want, err)
		}
	}
	transition := func(op, from, to string, enabled bool) {
		t.Helper()
		i := &PluginInstallRecord{PluginID: "demo", OriginMarketplace: "market", OriginSource: "local", OriginPath: "demo", ActiveRevisionID: to, Enabled: enabled, Version: "1", CapabilityJSON: "{}", DataRelativePath: "plugin-data/demo", UpdatedAt: now}
		var rev *PluginRevisionRecord
		if op == "install" || op == "upgrade" {
			rev = &PluginRevisionRecord{PluginID: "demo", RevisionID: to, Version: "1", RelativeRoot: "plugin-revisions/demo/" + to, CapabilityJSON: "{}", CreatedAt: now}
		}
		if op == "remove" {
			i = nil
		}
		intent := PluginActivationIntent{IntentID: "intent-" + op, PluginID: "demo", Operation: op, FromRevisionID: from, ToRevisionID: to, State: PluginActivationIntentPending, CreatedAt: now, UpdatedAt: now}
		if err := s.CommitPlugin(ctx, PluginCommit{Authority: &auth, PluginID: "demo", ExpectedState: observe().Token(), Install: i, Revision: rev, Intent: intent, AuditID: "plugin-" + op}); err != nil {
			t.Fatalf("%s: %v", op, err)
		}
		if err := p.Plugins().CompletePluginActivation(ctx, intent.IntentID, now); err != nil {
			t.Fatal(err)
		}
	}
	transition("install", "", "r1", true)
	check(0)
	key := HookKey{PluginID: "demo", RevisionID: "r1", Name: "guard"}
	a := HookActivation{HookKey: key, Digest: strings.Repeat("a", 64), TimeoutSeconds: 4}
	change := func(action, id string) error {
		return s.CommitHookActivation(ctx, HookActivationMutation{Authority: auth, Action: action, AuditID: id, ExpectedState: observe().Token(), Activation: a})
	}
	if err := change("approve", "plugin-install"); !errors.Is(err, plugincmd.ErrUnavailable) {
		t.Fatalf("audit failure=%v", err)
	}
	check(0)
	if err := change("approve", "approve"); err != nil {
		t.Fatal(err)
	}
	check(1)
	if err := change("approve", "stale"); !errors.Is(err, plugincmd.ErrConflict) {
		t.Fatalf("stale=%v", err)
	}
	read := func() HookActivation {
		v, err := s.HookActivation(ctx, key)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	a = read()
	transition("disable", "r1", "r1", false)
	check(0)
	transition("enable", "r1", "r1", true)
	check(1)
	transition("upgrade", "r1", "r2", true)
	check(0)
	if ok, err := p.Plugins().CanPurgePluginRevision(ctx, "demo", "r1"); err != nil || ok {
		t.Fatalf("approval purge=%v %v", ok, err)
	}
	transition("rollback", "r2", "r1", true)
	check(1)
	attempt := hookcmd.Attempt{ID: strings.Repeat("a", 36), EffectiveID: "plugin/demo/guard", PluginID: "demo", Name: "guard", Revision: "r1", Digest: a.Digest, Version: a.Version, Source: "adk", Event: hookcmd.PreToolUse, Correlation: strings.Repeat("b", 64)}
	if err := s.BeginHookExecution(ctx, attempt); err != nil {
		t.Fatal(err)
	}
	if err := change("disable", "approve"); !errors.Is(err, plugincmd.ErrUnavailable) {
		t.Fatalf("disable without audit: %v", err)
	}
	check(1)
	if err := change("disable", "disable"); err != nil {
		t.Fatal(err)
	}
	check(0)
	stale := attempt
	stale.ID = strings.Repeat("c", 36)
	if err := s.BeginHookExecution(ctx, stale); err == nil {
		t.Fatal("executed stale snapshot")
	}
	a = read()
	if err := change("revoke", "revoke"); err != nil {
		t.Fatal(err)
	}
	if read().Version != 0 {
		t.Fatal("approval survived revoke")
	}
	if err := change("approve", "again"); !errors.Is(err, plugincmd.ErrConflict) {
		t.Fatalf("replay after revoke=%v", err)
	}
	a.Version = 0
	if err := change("approve", "new-approval"); err != nil {
		t.Fatal(err)
	}
	transition("remove", "r1", "r1", false)
	check(0)
	if read().Version != 0 {
		t.Fatal("approval survived removal")
	}
	if ok, err := p.Plugins().CanPurgePluginRevision(ctx, "demo", "r1"); err != nil || ok {
		t.Fatalf("lease purge=%v %v", ok, err)
	}
	closeContractProvider(t, p)
	reopened, reopenErr := open(ctx, path)
	if reopenErr != nil {
		t.Fatal(reopenErr)
	}
	p = reopened
	s = p.PluginManagement()
	if ok, err := p.Plugins().CanPurgePluginRevision(ctx, "demo", "r1"); err != nil || ok {
		t.Fatalf("lease lost on reopen: %v %v", ok, err)
	}
	if err := s.PurgePluginRevisionTrusted(ctx, "demo", "r1", observe().Token(), "purge-blocked", now); !errors.Is(err, plugincmd.ErrConflict) {
		t.Fatalf("in-flight purge: %v", err)
	}
	if err := s.FinishHookExecution(ctx, attempt.ID, "raw provider error", "lt1s"); err == nil {
		t.Fatal("unsafe audit")
	}
	if err := s.RecoverHookExecutions(ctx); err != nil {
		t.Fatal(err)
	}
	recent, err := s.RecentHookOutcomes(ctx, key)
	if err != nil || len(recent) != 1 || recent[0].Outcome != "interrupted" || recent[0].Source != "adk" {
		t.Fatalf("recovery audit: %+v %v", recent, err)
	}
	other := key
	other.RevisionID = "r2"
	if leaked, err := s.RecentHookOutcomes(ctx, other); err != nil || len(leaked) != 0 {
		t.Fatal("audit crossed revisions")
	}
	if err := s.FinishHookExecution(ctx, attempt.ID, "allow", "lt1s"); err == nil {
		t.Fatal("recovered execution settled twice")
	}
	if err := s.PurgePluginRevisionTrusted(ctx, "demo", "r1", observe().Token(), "purge", now); err != nil {
		t.Fatal(err)
	}
}
