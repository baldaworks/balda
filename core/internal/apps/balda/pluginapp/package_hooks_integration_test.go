//go:build integration

package pluginapp

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/hookcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/plugincmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/state"
)

type managedFixture struct{}

func (managedFixture) LoadExecutionSnapshot(context.Context) (hookcmd.ExecutionSnapshot, error) {
	return hookcmd.ExecutionSnapshot{Definitions: []hookcmd.EffectiveDefinition{{ID: "managed/check"}}}, nil
}

func TestPackageHookReviewAndNarrowing(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX executable fixture")
	}
	s, p, auth, root := newMarketplaceManagementTestService(t)
	t.Cleanup(func() { _ = makeTreeWritable(s.stateDir) })
	dir := filepath.Join(root, "plugins", "demo")
	mustWriteFile(t, filepath.Join(dir, "plugin.json"), `{"$schema":"https://agent-plugins.org/schemas/1.0.0/plugin.schema.json","name":"demo","version":"1.0.0","description":"Demo","extensions":{"dev.baldaworks.balda":{"schema_version":2,"hooks":[{"name":"guard","description":"Guard tools","event":"PreToolUse","executable":"guard","args":["--literal"],"matcher":"^read","providers":["codex","claude"],"timeout_seconds":20}]}}}`)
	if err := os.WriteFile(filepath.Join(dir, "guard"), []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	req := reviewedManagementInstall(t, s, auth, root)
	if _, err := s.ManagementMutatePlugin(ctx, req); err != nil {
		t.Fatal(err)
	}
	observed, err := p.PluginManagement().ObservePlugin(ctx, "demo")
	if err != nil || observed.Install == nil {
		t.Fatalf("install: %v", err)
	}
	key := state.HookKey{PluginID: "demo", RevisionID: observed.Install.ActiveRevisionID, Name: "guard"}
	review, err := s.ReviewHook(ctx, auth, key)
	if err != nil {
		t.Fatal(err)
	}
	reader := s.NewHookReader(managedFixture{})
	snap, err := reader.LoadExecutionSnapshot(ctx)
	if err != nil || len(snap.Definitions) != 1 {
		t.Fatalf("discovery granted authority: %v", err)
	}
	a := review.Activation
	approve := func(v state.HookActivation) error { return s.ChangeHook(ctx, auth, "approve", review.ExpectedState, v) }
	a.Digest = "wrong"
	if !errors.Is(approve(a), plugincmd.ErrConflict) {
		t.Fatal("digest drift accepted")
	}
	a = review.Activation
	a.Providers = []string{"other"}
	if !errors.Is(approve(a), plugincmd.ErrInvalid) {
		t.Fatal("provider widening accepted")
	}
	a.Providers = []string{"codex"}
	a.TimeoutSeconds = 21
	if !errors.Is(approve(a), plugincmd.ErrInvalid) {
		t.Fatal("long timeout accepted")
	}
	a.TimeoutSeconds = 3
	a.Matcher = "file$"
	if err := approve(a); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(approve(a), plugincmd.ErrConflict) {
		t.Fatal("stale approval accepted")
	}
	snap, err = reader.LoadExecutionSnapshot(ctx)
	if err != nil || len(snap.Definitions) != 2 {
		t.Fatalf("effective snapshot: %v, %d", err, len(snap.Definitions))
	}
	got := snap.Definitions[1]
	if got.ID != "plugin/demo/guard" || got.Definition.TimeoutSeconds != 3 || got.Definition.Matcher != "^read" || got.AdditionalMatcher != "file$" || len(got.Providers) != 1 || got.Providers[0] != "codex" || !filepath.IsAbs(got.Definition.Command) {
		t.Fatal("effective scope mismatch")
	}
	detail, err := s.ManagementDetail(ctx, "demo", auth)
	if err != nil || len(detail.Hooks) != 1 || detail.Revision != key.RevisionID {
		t.Fatalf("management detail: %v", err)
	}
	hook := detail.Hooks[0]
	if hook.Name != key.Name || hook.Digest != a.Digest || !hook.Enabled || hook.Version <= a.Version ||
		hook.ManifestMatcher != "^read" || hook.Matcher != "file$" || hook.ManifestTimeout != 20 || hook.TimeoutSeconds != 3 {
		t.Fatalf("management detail lost manifest or approval scope: %+v", hook)
	}
	review, err = s.ReviewHook(ctx, auth, key)
	if err != nil {
		t.Fatal(err)
	}
	if hook.Version != review.Activation.Version {
		t.Fatal("detail version differs from approval")
	}
	change := plugincmd.PluginMutation{
		Operation: plugincmd.ChangeHook, PluginName: key.PluginID, Revision: key.RevisionID,
		ExpectedState: detail.ExpectedState, Authority: auth,
		Hook: &plugincmd.PackageHookChange{Action: "disable", Name: key.Name, Digest: hook.Digest, Version: hook.Version},
	}
	if _, err := s.ManagementMutatePlugin(ctx, change); !errors.Is(err, plugincmd.ErrInvalid) {
		t.Fatal("accepted unconfirmed hook change")
	}
	if err := makeTreeWritable(s.stateDir); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(got.Definition.Command); err != nil {
		t.Fatal(err)
	}
	damaged, err := s.ManagementDetail(ctx, "demo", auth)
	if err != nil || len(damaged.Hooks) != 1 || damaged.Hooks[0].Event != "" || damaged.Hooks[0].Digest != hook.Digest {
		t.Fatalf("missing recovery controls: %v", err)
	}
	change.ExpectedState = damaged.ExpectedState
	change.Confirm = true
	if _, err := s.ManagementMutatePlugin(ctx, change); err != nil {
		t.Fatal(err)
	}
	snap, err = reader.LoadExecutionSnapshot(ctx)
	if err != nil || len(snap.Definitions) != 1 {
		t.Fatal("disabled hook still eligible")
	}
	disabled, err := s.ManagementDetail(ctx, "demo", auth)
	if err != nil || len(disabled.Hooks) != 1 || disabled.Hooks[0].Enabled {
		t.Fatal("disabled approval unavailable")
	}
	change.ExpectedState = disabled.ExpectedState
	change.Hook.Version = disabled.Hooks[0].Version
	change.Hook.Action = "revoke"
	if _, err := s.ManagementMutatePlugin(ctx, change); err != nil {
		t.Fatal(err)
	}
}
