//go:build unit || (!integration && !e2e)

package mcpruntime

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/runtimecatalogcmd"
)

type fakeLaunchResolver struct {
	fail   map[InstanceKey]bool
	causes map[InstanceKey]error
}

func (r fakeLaunchResolver) ResolveLaunch(_ context.Context, descriptor runtimecatalogcmd.MCPServerDescriptor) (LaunchConfig, error) {
	if err := r.causes[keyFromDescriptor(descriptor)]; err != nil {
		return LaunchConfig{}, err
	}
	if r.fail[keyFromDescriptor(descriptor)] {
		return LaunchConfig{}, errors.New("secret value must not escape")
	}
	return LaunchConfig{Transport: descriptor.Transport, Command: "server"}, nil
}

func TestAcquireDescriptorsReportsEveryExactBlocker(t *testing.T) {
	for _, reversed := range []bool{false, true} {
		t.Run(fmt.Sprint(reversed), func(t *testing.T) {
			auth, fatal := mcpDescriptor("auth"), mcpDescriptor("fatal")
			descriptors := []runtimecatalogcmd.MCPServerDescriptor{auth, fatal}
			if reversed {
				descriptors[0], descriptors[1] = descriptors[1], descriptors[0]
			}
			launcher := &fakeLauncher{instances: make(map[InstanceKey]*fakeInstance)}
			projector := &fakeProjector{outcome: runtimecatalogcmd.MCPProjectionApplied, set: make(map[InstanceKey]int), removed: make(map[InstanceKey]int)}
			r, err := New(fakeLaunchResolver{causes: map[InstanceKey]error{
				keyFromDescriptor(auth):  &LaunchError{Reason: FailureAuthorizationRequired},
				keyFromDescriptor(fatal): errors.New("private transport detail"),
			}}, launcher, projector, Limits{})
			if err != nil {
				t.Fatal(err)
			}
			_, release, err := r.AcquireDescriptors(t.Context(), descriptors)
			if release != nil || err == nil {
				t.Fatalf("AcquireDescriptors lease/error = %t, %v; want no lease and both blockers", release != nil, err)
			}
			joined, ok := err.(interface{ Unwrap() []error })
			if !ok || len(joined.Unwrap()) != 2 {
				t.Fatalf("blockers = %v, want both exact failures", err)
			}
			for i, child := range joined.Unwrap() {
				failure, ok := child.(*AttachmentError)
				if !ok || failure.Key != keyFromDescriptor(descriptors[i]) {
					t.Fatalf("failure = %v, want exact descriptor identity", child)
				}
				want := FailureUnavailable
				if failure.Key == keyFromDescriptor(auth) {
					want = FailureAuthorizationRequired
				}
				if failure.Reason != want {
					t.Errorf("reason = %s, want %s", failure.Reason, want)
				}
			}
			if strings.Contains(err.Error(), "private transport detail") {
				t.Fatalf("raw resolver detail escaped: %v", err)
			}
		})
	}
}

func TestRetryPreservesReadyLeaseAndRetriesExactFailure(t *testing.T) {
	ready, blocked := mcpDescriptor("ready"), mcpDescriptor("blocked")
	blocked.Name, blocked.ID.Name = "blocked", "blocked"
	readyKey, blockedKey := keyFromDescriptor(ready), keyFromDescriptor(blocked)
	causes := map[InstanceKey]error{blockedKey: &LaunchError{Reason: FailureAuthorizationRequired}}
	launcher := &fakeLauncher{instances: make(map[InstanceKey]*fakeInstance)}
	projector := &fakeProjector{outcome: runtimecatalogcmd.MCPProjectionApplied, set: make(map[InstanceKey]int), removed: make(map[InstanceKey]int)}
	r, err := New(fakeLaunchResolver{causes: causes}, launcher, projector, Limits{})
	if err != nil {
		t.Fatal(err)
	}
	snapshot := mcpSnapshot("immutable-snapshot", ready, blocked)
	reconcileObserved(t, r, t.Context(), snapshot)
	_, release, err := r.Acquire([]InstanceKey{readyKey})
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	retained := launcher.instances[readyKey]
	causes[blockedKey] = errors.New("saved grant, remote still unavailable")
	if err := r.Retry(t.Context(), []InstanceKey{blockedKey}); err == nil {
		t.Fatal("failed retry reported ready")
	}
	delete(causes, blockedKey)
	if err := r.Retry(t.Context(), []InstanceKey{readyKey, blockedKey}); err != nil {
		t.Fatalf("exact authorization retry: %v", err)
	}
	awaitObserved(t, r)
	if !r.MCPServerReady(blockedKey.Source, blockedKey.Revision, blockedKey.Name) {
		t.Fatal("saved grant did not enable exact failed attachment")
	}
	if launcher.instances[readyKey] != retained || retained.closed != 0 || projector.set[readyKey] != 1 || snapshot.ID != "immutable-snapshot" {
		t.Fatal("retry replaced ready lease/projection or immutable snapshot")
	}
}

type fakeInstance struct {
	tools            []Tool
	nextTools        []Tool
	toolCalls        int
	closed           int
	closeErr         error
	closeHadDeadline bool
}

func (i *fakeInstance) Tools() []Tool {
	i.toolCalls++
	if i.toolCalls > 1 && i.nextTools != nil {
		return append([]Tool(nil), i.nextTools...)
	}
	return append([]Tool(nil), i.tools...)
}
func (i *fakeInstance) Close(ctx context.Context) error {
	i.closed++
	_, i.closeHadDeadline = ctx.Deadline()
	return i.closeErr
}

type fakeLauncher struct {
	mu        sync.Mutex
	instances map[InstanceKey]*fakeInstance
	fail      map[InstanceKey]bool
}

func (l *fakeLauncher) Start(_ context.Context, key InstanceKey, _ LaunchConfig) (Instance, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.fail[key] {
		return nil, errors.New("private process error")
	}
	instance := &fakeInstance{tools: []Tool{{Name: "inspect"}}}
	l.instances[key] = instance
	return instance, nil
}

type fakeOwnedProcess struct {
	instance *fakeInstance
	done     chan struct{}
	once     sync.Once
}

func (p *fakeOwnedProcess) Discover(context.Context) ([]Tool, error) { return p.instance.Tools(), nil }
func (p *fakeOwnedProcess) Done() <-chan struct{}                    { return p.done }
func (p *fakeOwnedProcess) Stop(ctx context.Context) error {
	err := p.instance.Close(ctx)
	p.once.Do(func() { close(p.done) })
	return err
}
func (l *fakeLauncher) Launch(ctx context.Context, key InstanceKey, config LaunchConfig) (Process, error) {
	instance, err := l.Start(ctx, key, config)
	if err != nil {
		return nil, err
	}
	return &fakeOwnedProcess{instance: instance.(*fakeInstance), done: make(chan struct{})}, nil
}

func reconcileObserved(t *testing.T, r *Reconciler, ctx context.Context, snapshot runtimecatalogcmd.Snapshot) []Health {
	t.Helper()
	t.Cleanup(func() { _ = r.Shutdown(context.Background()) })
	r.Reconcile(ctx, snapshot)
	return awaitObserved(t, r)
}

func awaitObserved(t *testing.T, r *Reconciler) []Health {
	t.Helper()
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for {
		health := r.Health()
		pending := false
		for _, entry := range health {
			pending = pending || entry.State == HealthStarting
		}
		if !pending {
			return health
		}
		select {
		case <-tick.C:
		case <-timer.C:
			t.Fatal("stdio fixture did not report its first observation")
			return nil
		}
	}
}

type fakeProjector struct {
	outcome   runtimecatalogcmd.MCPProjectionOutcome
	set       map[InstanceKey]int
	removed   map[InstanceKey]int
	removeErr error
}

func (p *fakeProjector) Project(_ context.Context, key InstanceKey, _ LaunchConfig) (runtimecatalogcmd.MCPProjectionOutcome, error) {
	p.set[key]++
	return p.outcome, nil
}

func (p *fakeProjector) Remove(_ context.Context, key InstanceKey) error {
	p.removed[key]++
	return p.removeErr
}

func TestReconcilerKeepsPinnedOldRevisionUntilTurnDrain(t *testing.T) {
	t.Parallel()

	launcher := &fakeLauncher{instances: make(map[InstanceKey]*fakeInstance), fail: make(map[InstanceKey]bool)}
	projector := &fakeProjector{outcome: runtimecatalogcmd.MCPProjectionApplied, set: make(map[InstanceKey]int), removed: make(map[InstanceKey]int)}
	reconciler, err := New(fakeLaunchResolver{}, launcher, projector, Limits{})
	if err != nil {
		t.Fatal(err)
	}
	oldDescriptor := mcpDescriptor("revision-old")
	newDescriptor := mcpDescriptor("revision-new")
	oldSnapshot := mcpSnapshot("snapshot-old", oldDescriptor)
	newSnapshot := mcpSnapshot("snapshot-new", newDescriptor)
	if health := reconcileObserved(t, reconciler, context.Background(), oldSnapshot); len(health) != 1 || health[0].State != HealthReady {
		t.Fatalf("old health = %+v, want ready", health)
	}
	oldKey := keyFromDescriptor(oldDescriptor)
	tools, release, err := reconciler.Acquire([]InstanceKey{oldKey})
	if err != nil {
		t.Fatal(err)
	}
	if len(tools) != 1 || tools[0].Key != oldKey {
		t.Fatalf("old tools = %+v, want revision-qualified tool", tools)
	}
	if health := reconcileObserved(t, reconciler, context.Background(), newSnapshot); len(health) != 2 {
		t.Fatalf("upgrade health = %+v, want old and new revisions", health)
	}
	if launcher.instances[oldKey].closed != 0 {
		t.Fatal("old pinned instance closed before turn drain")
	}
	release()
	if launcher.instances[oldKey].closed != 1 || projector.removed[oldKey] != 1 {
		t.Fatalf("old close/remove = %d/%d, want drained once", launcher.instances[oldKey].closed, projector.removed[oldKey])
	}
	if _, _, err := reconciler.Acquire([]InstanceKey{oldKey}); err == nil {
		t.Fatal("Acquire(old) error = nil after drain")
	}
	if newSnapshot.ID != "snapshot-new" {
		t.Fatalf("observed health mutated snapshot identity: %q", newSnapshot.ID)
	}
}

func TestReconcilerReacquiresRetainedRevisionForDurableRetry(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	launcher := &fakeLauncher{instances: make(map[InstanceKey]*fakeInstance), fail: make(map[InstanceKey]bool)}
	projector := &fakeProjector{outcome: runtimecatalogcmd.MCPProjectionNewRuntimesOnly, set: make(map[InstanceKey]int), removed: make(map[InstanceKey]int)}
	reconciler, err := New(fakeLaunchResolver{}, launcher, projector, Limits{})
	if err != nil {
		t.Fatal(err)
	}
	oldDescriptor := mcpDescriptor("revision-old")
	newDescriptor := mcpDescriptor("revision-new")
	reconcileObserved(t, reconciler, ctx, mcpSnapshot("snapshot-old", oldDescriptor))
	reconcileObserved(t, reconciler, ctx, mcpSnapshot("snapshot-new", newDescriptor))
	oldKey := keyFromDescriptor(oldDescriptor)
	if projector.removed[oldKey] != 1 {
		t.Fatalf("old projection removals = %d, want initial drain", projector.removed[oldKey])
	}
	keys, release, err := reconciler.AcquireDescriptors(ctx, []runtimecatalogcmd.MCPServerDescriptor{oldDescriptor})
	if err != nil {
		t.Fatalf("AcquireDescriptors(old) error = %v", err)
	}
	awaitObserved(t, reconciler)
	if len(keys) != 1 || keys[0] != oldKey || projector.set[oldKey] != 2 {
		t.Fatalf("reacquired keys/projections = (%+v, %d), want exact old revision projected twice", keys, projector.set[oldKey])
	}
	if launcher.instances[oldKey].closed != 0 {
		t.Fatal("reacquired old revision closed before durable retry completed")
	}
	release()
	if launcher.instances[oldKey].closed != 1 || projector.removed[oldKey] != 2 {
		t.Fatalf("old close/remove after retry = %d/%d, want 1/2", launcher.instances[oldKey].closed, projector.removed[oldKey])
	}
}

func TestReconcilerRejectsOverLimitRetainedSelectionBeforeLaunch(t *testing.T) {
	t.Parallel()
	launcher := &fakeLauncher{instances: make(map[InstanceKey]*fakeInstance), fail: make(map[InstanceKey]bool)}
	projector := &fakeProjector{outcome: runtimecatalogcmd.MCPProjectionNewRuntimesOnly, set: make(map[InstanceKey]int), removed: make(map[InstanceKey]int)}
	reconciler, err := New(fakeLaunchResolver{}, launcher, projector, Limits{MaxServers: 1})
	if err != nil {
		t.Fatal(err)
	}
	awaitObserved(t, reconciler)
	first := mcpDescriptor("revision-one")
	second := mcpDescriptor("revision-two")
	second.Name = "second"
	second.ID.Name = "second"
	if _, _, err := reconciler.AcquireDescriptors(context.Background(), []runtimecatalogcmd.MCPServerDescriptor{first, second}); err == nil {
		t.Fatal("AcquireDescriptors() error = nil for over-limit retained selection")
	}
	if len(launcher.instances) != 0 || len(projector.set) != 0 {
		t.Fatalf("over-limit selection started/projected instances = %d/%d, want 0/0", len(launcher.instances), len(projector.set))
	}
}

func TestReconcilerIsolatesFailureAndReportsProjectionOutcome(t *testing.T) {
	t.Parallel()

	failed := mcpDescriptor("revision-failed")
	failed.Name = "failed"
	failed.ID.Name = "failed"
	ready := mcpDescriptor("revision-ready")
	launcher := &fakeLauncher{instances: make(map[InstanceKey]*fakeInstance), fail: map[InstanceKey]bool{keyFromDescriptor(failed): true}}
	projector := &fakeProjector{outcome: runtimecatalogcmd.MCPProjectionNewRuntimesOnly, set: make(map[InstanceKey]int), removed: make(map[InstanceKey]int)}
	reconciler, err := New(fakeLaunchResolver{}, launcher, projector, Limits{})
	if err != nil {
		t.Fatal(err)
	}
	health := reconcileObserved(t, reconciler, context.Background(), mcpSnapshot("snapshot", failed, ready))
	if len(health) != 2 {
		t.Fatalf("health = %+v, want isolated statuses", health)
	}
	states := map[string]Health{}
	for _, status := range health {
		states[status.Key.Name] = status
	}
	if states["failed"].State != HealthFailed || states["failed"].ErrorClass != "launch" {
		t.Fatalf("failed status = %+v", states["failed"])
	}
	if states["server"].State != HealthReady || states["server"].Outcome != runtimecatalogcmd.MCPProjectionNewRuntimesOnly {
		t.Fatalf("ready status = %+v", states["server"])
	}
}

func TestReconcilerDoesNotRestartForRebuildRequiredProjection(t *testing.T) {
	t.Parallel()

	descriptor := mcpDescriptor("revision")
	launcher := &fakeLauncher{instances: make(map[InstanceKey]*fakeInstance), fail: make(map[InstanceKey]bool)}
	projector := &fakeProjector{outcome: runtimecatalogcmd.MCPProjectionRebuildRequired, set: make(map[InstanceKey]int), removed: make(map[InstanceKey]int)}
	reconciler, err := New(fakeLaunchResolver{}, launcher, projector, Limits{})
	if err != nil {
		t.Fatal(err)
	}
	health := reconcileObserved(t, reconciler, context.Background(), mcpSnapshot("snapshot", descriptor))
	if len(health) != 1 || health[0].State != HealthFailed || health[0].Outcome != runtimecatalogcmd.MCPProjectionRebuildRequired {
		t.Fatalf("health = %+v, want explicit rebuild-required degradation", health)
	}
	if len(launcher.instances) != 0 {
		t.Fatalf("launcher starts = %d, want no implicit restart", len(launcher.instances))
	}
}

func TestReconcilerKeepsLeasedRevisionAcrossUnavailableReplacement(t *testing.T) {
	t.Parallel()

	oldDescriptor := mcpDescriptor("revision-old")
	newDescriptor := mcpDescriptor("revision-new")
	launcher := &fakeLauncher{
		instances: make(map[InstanceKey]*fakeInstance),
		fail:      map[InstanceKey]bool{keyFromDescriptor(newDescriptor): true},
	}
	projector := &fakeProjector{outcome: runtimecatalogcmd.MCPProjectionApplied, set: make(map[InstanceKey]int), removed: make(map[InstanceKey]int)}
	reconciler, err := New(fakeLaunchResolver{}, launcher, projector, Limits{})
	if err != nil {
		t.Fatal(err)
	}
	reconcileObserved(t, reconciler, context.Background(), mcpSnapshot("old", oldDescriptor))
	_, release, err := reconciler.AcquireDescriptors(t.Context(), []runtimecatalogcmd.MCPServerDescriptor{oldDescriptor})
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	health := reconcileObserved(t, reconciler, context.Background(), mcpSnapshot("new", newDescriptor))
	if len(health) != 2 {
		t.Fatalf("health = %+v, want ready old and failed replacement", health)
	}
	oldKey := keyFromDescriptor(oldDescriptor)
	if launcher.instances[oldKey].closed != 0 || projector.removed[oldKey] != 0 {
		t.Fatal("ready old revision drained before replacement became ready")
	}
	tools, toolRelease, err := reconciler.Acquire([]InstanceKey{oldKey})
	if err != nil || len(tools) != 1 {
		t.Fatalf("Acquire(old) = %+v, %v; want retained ready revision", tools, err)
	}
	toolRelease()
	keys, nextRelease, err := reconciler.AcquireDescriptors(t.Context(), []runtimecatalogcmd.MCPServerDescriptor{newDescriptor})
	if err != nil || len(keys) != 1 {
		t.Fatalf("unavailable replacement lost exact configuration: %v", err)
	}
	nextRelease()
}

func TestStdioMetadataLimitStopsDiscoveryAndPreservesConfiguration(t *testing.T) {
	t.Parallel()

	descriptor := mcpDescriptor("revision")
	key := keyFromDescriptor(descriptor)
	launcher := &fakeLauncher{instances: make(map[InstanceKey]*fakeInstance), fail: make(map[InstanceKey]bool)}
	projector := &fakeProjector{outcome: runtimecatalogcmd.MCPProjectionApplied, set: make(map[InstanceKey]int), removed: make(map[InstanceKey]int)}
	reconciler, err := New(fakeLaunchResolver{}, launcher, projector, Limits{MaxServers: 1, MaxTools: 1, MaxToolMetadataBytes: 4})
	if err != nil {
		t.Fatal(err)
	}
	health := reconcileObserved(t, reconciler, context.Background(), mcpSnapshot("snapshot", descriptor))
	if len(health) != 1 || health[0].State != HealthFailed || health[0].ErrorClass != "tool_limit" {
		t.Fatalf("health = %+v, want bounded tool failure", health)
	}
	if launcher.instances[key].closed != 1 || projector.removed[key] != 0 {
		t.Fatal("oversized discovery was not stopped or dropped configuration")
	}
	keys, release, err := reconciler.AcquireDescriptors(t.Context(), []runtimecatalogcmd.MCPServerDescriptor{descriptor})
	if err != nil || len(keys) != 1 {
		t.Fatalf("metadata failure lost exact configuration: %v", err)
	}
	release()
}

func TestReconcilerShutdownRemovesProjectionAndClosesInstance(t *testing.T) {
	t.Parallel()

	descriptor := mcpDescriptor("revision")
	key := keyFromDescriptor(descriptor)
	launcher := &fakeLauncher{instances: make(map[InstanceKey]*fakeInstance), fail: make(map[InstanceKey]bool)}
	projector := &fakeProjector{outcome: runtimecatalogcmd.MCPProjectionApplied, set: make(map[InstanceKey]int), removed: make(map[InstanceKey]int)}
	reconciler, err := New(fakeLaunchResolver{}, launcher, projector, Limits{})
	if err != nil {
		t.Fatal(err)
	}
	reconcileObserved(t, reconciler, context.Background(), mcpSnapshot("snapshot", descriptor))
	if err := reconciler.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if launcher.instances[key].closed != 1 || projector.removed[key] != 1 || len(reconciler.Health()) != 0 {
		t.Fatalf("shutdown close/remove/health = %d/%d/%+v", launcher.instances[key].closed, projector.removed[key], reconciler.Health())
	}
}

func TestReconcilerCachesBoundedHandshakeTools(t *testing.T) {
	t.Parallel()

	descriptor := mcpDescriptor("revision")
	key := keyFromDescriptor(descriptor)
	launcher := &fakeLauncher{instances: make(map[InstanceKey]*fakeInstance), fail: make(map[InstanceKey]bool)}
	projector := &fakeProjector{outcome: runtimecatalogcmd.MCPProjectionApplied, set: make(map[InstanceKey]int), removed: make(map[InstanceKey]int)}
	reconciler, err := New(fakeLaunchResolver{}, launcher, projector, Limits{})
	if err != nil {
		t.Fatal(err)
	}
	reconcileObserved(t, reconciler, context.Background(), mcpSnapshot("snapshot", descriptor))
	launcher.instances[key].nextTools = []Tool{{Name: "changed-after-handshake"}, {Name: "extra"}}
	tools, release, err := reconciler.Acquire([]InstanceKey{key})
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if len(tools) != 1 || tools[0].Name != "inspect" || launcher.instances[key].toolCalls != 1 {
		t.Fatalf("Acquire() tools = %+v, calls = %d; want cached handshake set", tools, launcher.instances[key].toolCalls)
	}
}

func TestReconcilerFailsClosedForUnknownProjectionOutcome(t *testing.T) {
	t.Parallel()

	descriptor := mcpDescriptor("revision")
	launcher := &fakeLauncher{instances: make(map[InstanceKey]*fakeInstance), fail: make(map[InstanceKey]bool)}
	projector := &fakeProjector{outcome: runtimecatalogcmd.MCPProjectionOutcome("future"), set: make(map[InstanceKey]int), removed: make(map[InstanceKey]int)}
	reconciler, err := New(fakeLaunchResolver{}, launcher, projector, Limits{})
	if err != nil {
		t.Fatal(err)
	}
	health := reconcileObserved(t, reconciler, context.Background(), mcpSnapshot("snapshot", descriptor))
	if len(health) != 1 || health[0].State != HealthFailed || health[0].ErrorClass != "configuration" {
		t.Fatalf("health = %+v, want fail-closed projection degradation", health)
	}
}

func TestReconcilerRetainsFailedCleanupForRetry(t *testing.T) {
	t.Parallel()

	descriptor := mcpDescriptor("revision")
	key := keyFromDescriptor(descriptor)
	launcher := &fakeLauncher{instances: make(map[InstanceKey]*fakeInstance), fail: make(map[InstanceKey]bool)}
	projector := &fakeProjector{outcome: runtimecatalogcmd.MCPProjectionApplied, set: make(map[InstanceKey]int), removed: make(map[InstanceKey]int)}
	reconciler, err := New(fakeLaunchResolver{}, launcher, projector, Limits{})
	if err != nil {
		t.Fatal(err)
	}
	reconcileObserved(t, reconciler, context.Background(), mcpSnapshot("snapshot", descriptor))
	launcher.instances[key].closeErr = errors.New("private close failure")
	projector.removeErr = errors.New("private remove failure")
	health := reconcileObserved(t, reconciler, context.Background(), mcpSnapshot("empty"))
	if len(health) != 1 || health[0].State != HealthStopping || health[0].ErrorClass != errorClassStop {
		t.Fatalf("failed cleanup health = %+v", health)
	}
	if !launcher.instances[key].closeHadDeadline {
		t.Fatal("cleanup Close context has no host deadline")
	}
	launcher.instances[key].closeErr = nil
	projector.removeErr = nil
	if health := reconcileObserved(t, reconciler, context.Background(), mcpSnapshot("empty")); len(health) != 0 {
		t.Fatalf("retry cleanup health = %+v, want removed", health)
	}
}

func mcpDescriptor(revision runtimecatalogcmd.RevisionID) runtimecatalogcmd.MCPServerDescriptor {
	source := runtimecatalogcmd.SourceID{Kind: runtimecatalogcmd.SourceKindPlugin, Name: "demo"}
	return runtimecatalogcmd.MCPServerDescriptor{
		ID:       runtimecatalogcmd.ContributionID{Source: source, Kind: runtimecatalogcmd.ContributionKindMCPServer, Name: "server"},
		Revision: revision, Name: "server", Transport: "stdio", ConfigRef: "mcp.json",
	}
}

func mcpSnapshot(id runtimecatalogcmd.SnapshotID, descriptors ...runtimecatalogcmd.MCPServerDescriptor) runtimecatalogcmd.Snapshot {
	snapshot := runtimecatalogcmd.Snapshot{ID: id, MCPServers: make(map[runtimecatalogcmd.ContributionID]runtimecatalogcmd.MCPServerDescriptor)}
	for _, descriptor := range descriptors {
		snapshot.MCPServers[descriptor.ID] = descriptor
	}
	return snapshot
}
