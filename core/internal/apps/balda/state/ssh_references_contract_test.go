//go:build integration && (sqlite || postgres)

package state

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/chatarchivecmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/providers"
	"github.com/baldaworks/balda/core/internal/apps/balda/sshconnections"
	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
	"github.com/baldaworks/runtime/v2/agentconfig"
)

// Separate handles exercise the shared database serialization boundary.
func sshStatePair(t *testing.T, open contractOpener) (Provider, Provider) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "state.db")
	connect := func() Provider {
		p, err := open(t.Context(), path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { closeContractProvider(t, p) })
		return p
	}
	return connect(), connect()
}

func sshProviderChange(id, connection, auditID string, version providers.StateVersion) providers.Change {
	return providers.Change{
		ID: id, SSHConnectionID: connection, ExpectedVersion: version,
		Config: agentconfig.Config{Type: agentconfig.AgentTypeCodexACP},
		Audit:  sshContractAudit(auditID),
	}
}

func sshBinding(t *testing.T, svc *providers.Service, id string) (providers.Binding, string) {
	t.Helper()
	current, err := svc.CompileCurrent(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	binding, err := json.Marshal(current.Binding)
	if err != nil {
		t.Fatal(err)
	}
	return current.Binding, string(binding)
}

func requireSSHRefs(t *testing.T, svc *sshconnections.Service, c sshconnections.Connection, want ...string) {
	t.Helper()
	usages, err := svc.Usage(t.Context(), []string{c.ID})
	got := usages[c.ID].ProviderIDs
	if err != nil || usages[c.ID].InUse != (len(want) > 0) || !slices.Equal(got, want) {
		t.Fatalf("provider references = %v, %v, want %v", got, err, want)
	}
	if len(want) == 0 {
		return
	}
	err = svc.Delete(t.Context(), c.ID, c.Version, sshContractAudit("blocked-"+c.Name))
	var busy *sshconnections.InUseError
	if !errors.Is(err, sshconnections.ErrConflict) || !errors.As(err, &busy) || !slices.Equal(busy.ProviderIDs, want) {
		t.Fatalf("delete in use = %v, want providers %v", err, want)
	}
}

func sshLiveSession(binding string) SessionRecord {
	return SessionRecord{SessionID: "ssh-session", UserID: "user", ChannelType: ChannelTypeTelegram,
		AddressKey: "42:0", AddressJSON: "{}", RuntimeSnapshotID: "snapshot", ProviderBindingJSON: binding,
		Status: SessionStatusActive}
}

func checkSSHProviderReferences(t *testing.T, open contractOpener) {
	ctx := t.Context()
	p, peer := sshStatePair(t, open)
	connections := sshContractService(t, peer, 1)
	first := createSSHConnection(t, connections, "worker")
	second := createSSHConnection(t, connections, "replacement")
	svc := providers.New(map[string]agentconfig.Config{"local": {Type: agentconfig.AgentTypeCodexACP}}, p.ProviderManagement(), nil)

	if _, err := svc.Create(ctx, sshProviderChange("a", first.ID, "a1", 0)); err != nil {
		t.Fatal(err)
	}
	both, err := svc.Create(ctx, sshProviderChange("b", first.ID, "b1", 1))
	if err != nil || len(both.Revisions) != 2 {
		t.Fatalf("shared providers: %v", err)
	}
	for _, r := range both.Revisions {
		if r.Definition.SSHConnectionID != first.ID || r.FormatVersion != providers.StorageFormatVersionSSHNPX || len(r.ProtectedValues) != 0 {
			t.Fatal("provider did not persist an SSH-only reference")
		}
	}
	if _, err := svc.SetEnabled(ctx, 1, "b", false, sshContractAudit("stale")); !errors.Is(err, providers.ErrConflict) {
		t.Fatalf("stale lifecycle: %v", err)
	}
	if _, err := svc.SetEnabled(ctx, 2, "b", false, sshContractAudit("disable-b")); err != nil {
		t.Fatal(err)
	}
	requireSSHRefs(t, connections, first, "a", "b")
	old, oldJSON := sshBinding(t, svc, "a")
	next := sshProviderChange("a", second.ID, "a2", 3)
	next.BinaryPath = "/opt/bin/codex-acp"
	next.Options = []providers.ACPOption{{ID: "effort", Kind: "select", Value: "default"}, {ID: "fast", Kind: "boolean", Value: false}}
	if _, err := svc.Update(ctx, next); err != nil {
		t.Fatal(err)
	}
	latest, latestJSON := sshBinding(t, svc, "a")
	fresh := providers.New(nil, peer.ProviderManagement(), nil)
	item, _, err := fresh.Get(ctx, "a")
	if err != nil || item.Revision.FormatVersion != providers.StorageFormatVersionSSHBinary || item.Revision.Definition.BinaryPath != next.BinaryPath || !slices.Equal(next.Options, item.Revision.Definition.Options) {
		t.Fatalf("SSH ACP settings round trip: %v", err)
	}
	if _, err := svc.Delete(ctx, 4, "b", sshContractAudit("delete-b")); err != nil {
		t.Fatal(err)
	}
	requireSSHRefs(t, connections, first)
	requireSSHRefs(t, connections, second, "a")

	// A retained binding pins the exact old revision, independent of the
	// newer provider record. Deleting the record leaves exact restore valid.
	live := sshLiveSession(oldJSON)
	if err := p.Sessions().Upsert(ctx, live); err != nil {
		t.Fatal(err)
	}
	requireSSHRefs(t, connections, first, "a")
	if _, err := svc.Delete(ctx, 5, "a", sshContractAudit("delete-a")); err != nil {
		t.Fatal(err)
	}
	requireSSHRefs(t, connections, first, "a")
	restore, err := svc.Restore(ctx, old)
	tr, remote := restore.SSH("a")
	if err != nil || !remote || tr.ConnectionID != first.ID || tr.RevisionID != old.Entries[0].RevisionID {
		t.Fatalf("exact SSH restore failed: %v", err)
	}

	intent := testRuntimeIntent("switch", live.SessionID, "c", time.Now().UTC())
	intent.Kind = string(RuntimeOperationKindLifetimePreference)
	intent.ExpectedProviderBindingJSON = oldJSON
	intent.TargetProviderBindingJSON = latestJSON
	ops := p.RuntimeOperations()
	if _, err := ops.Begin(ctx, intent); err != nil {
		t.Fatal(err)
	}
	if err := p.Sessions().DeleteBySessionID(ctx, live.SessionID); err != nil {
		t.Fatal(err)
	}
	requireSSHRefs(t, connections, first, "a")
	requireSSHRefs(t, connections, second, "a")
	applying := markRuntimeOperationApplying(t, ops, intent)
	requireSSHRefs(t, connections, first, "a")
	requireSSHRefs(t, connections, second, "a")
	if _, err := ops.Finalize(ctx, RuntimeOperationFinalization{
		OperationID: intent.OperationID, InputHash: intent.InputHash, Outcome: RuntimeOperationOutcomeAborted,
		ReasonCode: RuntimeOperationReasonRecoveryAborted, At: applying.UpdatedAt.Add(time.Second),
	}); err != nil {
		t.Fatal(err)
	}
	requireSSHRefs(t, connections, first)
	if err := connections.Delete(ctx, first.ID, first.Version, sshContractAudit("delete-worker")); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Restore(ctx, old); !errors.Is(err, providers.ErrUnavailable) {
		t.Fatalf("restore after connection deletion: %v", err)
	}
	if _, err := svc.Restore(ctx, latest); err != nil {
		t.Fatalf("unrelated revision became unavailable: %v", err)
	}
	if err := p.Sessions().Upsert(ctx, live); !errors.Is(err, providers.ErrUnavailable) {
		t.Fatalf("published retired SSH session: %v", err)
	}
	intent.OperationID = "stale-expected"
	if _, err := ops.Begin(ctx, intent); !errors.Is(err, ErrRuntimeOperationUnavailable) {
		t.Fatalf("published stale expected binding: %v", err)
	}
	intent.OperationID = "stale-target"
	intent.ExpectedProviderBindingJSON = ""
	intent.TargetProviderBindingJSON = oldJSON
	if _, err := ops.Begin(ctx, intent); !errors.Is(err, ErrRuntimeOperationUnavailable) {
		t.Fatalf("published stale target binding: %v", err)
	}

	now := time.Now().UTC()
	archive := chatarchivecmd.Intent{Token: "stale", Kind: chatarchivecmd.KindFresh, At: now,
		Session: chatarchivecmd.Session{ID: "2d21e280-4368-4835-b51f-53fa57930657", StableID: live.SessionID, RuntimeID: live.SessionID,
			Persistence: chatarchivecmd.PersistenceDurable, BootID: "boot", StartedAt: now, ObservedAt: now,
			Location: chatarchivecmd.Location{Channel: live.ChannelType, AddressKey: live.AddressKey, Locator: "telegram:42:0"}}}
	if _, err := p.ChatArchive().Begin(ctx, archive); err != nil {
		t.Fatal(err)
	}
	if _, err := p.ChatArchive().Activate(ctx, archive.Token, &live); !errors.Is(err, chatarchivecmd.ErrUnavailable) {
		t.Fatalf("published retired archive binding: %v", err)
	}
	if _, found, err := p.Sessions().GetBySessionID(ctx, live.SessionID); err != nil || found {
		t.Fatalf("retired session was committed: found=%t, err=%v", found, err)
	}
}

// Run against a second DB handle for durable links. The transient key
// reference is shared by services using the same running state provider.
func checkSSHProviderRaces(t *testing.T, open contractOpener) {
	ctx := t.Context()
	p, peer := sshStatePair(t, open)
	admin := sshContractService(t, peer, 1)
	race := func(use func() error, remove func() error) (error, error) {
		start := make(chan struct{})
		used, removed := make(chan error, 1), make(chan error, 1)
		go func() { <-start; used <- use() }()
		go func() { <-start; removed <- remove() }()
		close(start)
		return <-used, <-removed
	}
	assertRace := func(use, remove error) {
		t.Helper()
		if use == nil && errors.Is(remove, sshconnections.ErrConflict) ||
			errors.Is(use, providers.ErrUnavailable) && remove == nil {
			return
		}
		t.Fatalf("inconsistent use/delete results: %v, %v", use, remove)
	}

	c := createSSHConnection(t, admin, "link")
	audit := sshContractAudit("link-provider")
	audit.Action, audit.TargetType, audit.TargetID, audit.Outcome = usercmd.AuditActionProviderChanged, usercmd.AuditTargetProvider, "race", usercmd.AuditOutcomeSucceeded
	revision := providers.Revision{ID: "first", ProviderID: "race", ContractVersion: 1, FormatVersion: providers.StorageFormatVersionSSH,
		DriverType: agentconfig.AgentTypeCodexACP, CreatedAt: time.Now().UTC(),
		Definition: providers.Definition{Config: agentconfig.Config{Type: agentconfig.AgentTypeCodexACP}, SSHConnectionID: c.ID}}
	m := providers.Mutation{Record: providers.Record{ID: "race", CurrentRevisionID: revision.ID, Enabled: true}, Revision: &revision, Audit: audit}
	apply := func() error { _, err := p.ProviderManagement().Apply(ctx, m); return err }
	revision.ProtectedValues = []byte("forbidden")
	if err := apply(); !errors.Is(err, providers.ErrInvalid) {
		t.Fatalf("protected SSH provider accepted: %v", err)
	}
	revision.ProtectedValues = nil
	use, remove := race(apply, func() error { return admin.Delete(ctx, c.ID, c.Version, sshContractAudit("delete-link")) })
	assertRace(use, remove)
	state, err := p.ProviderManagement().Read(ctx)
	if err != nil || (use == nil && state.Version != 1) || (use != nil && state.Version != 0) {
		t.Fatalf("link version after race: %d, %v", state.Version, err)
	}
	if use == nil {
		requireSSHRefs(t, admin, c, "race")
	} else if err := apply(); !errors.Is(err, providers.ErrUnavailable) {
		t.Fatalf("committed reference after deletion: %v", err)
	}

	pin := createSSHConnection(t, admin, "pin")
	svc := providers.New(map[string]agentconfig.Config{"local": {Type: agentconfig.AgentTypeCodexACP}}, p.ProviderManagement(), nil)
	saved, err := svc.Create(ctx, sshProviderChange("pin", pin.ID, "pin-create", state.Version))
	if err != nil {
		t.Fatal(err)
	}
	_, raw := sshBinding(t, svc, "pin")
	if _, err := svc.Delete(ctx, saved.Version, "pin", sshContractAudit("drop-provider")); err != nil {
		t.Fatal(err)
	}
	use, remove = race(func() error { return p.Sessions().Upsert(ctx, sshLiveSession(raw)) },
		func() error { return admin.Delete(ctx, pin.ID, pin.Version, sshContractAudit("delete-pin")) })
	assertRace(use, remove)
	if use == nil {
		requireSSHRefs(t, admin, pin, "pin")
	}

	local := sshContractService(t, p, 1)
	held := createSSHConnection(t, local, "held")
	drop := func() error { return local.Delete(ctx, held.ID, held.Version, sshContractAudit("delete-held")) }
	_, release1, err := p.SSHConnections().Acquire(ctx, held.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, release2, err := p.SSHConnections().Acquire(ctx, held.ID)
	if err != nil {
		t.Fatal(err)
	}
	release1()
	release1()
	if err := drop(); !errors.Is(err, sshconnections.ErrConflict) {
		t.Fatalf("second key release lost: %v", err)
	}
	release2()
	var release func()
	use, remove = race(func() error {
		var err error
		_, release, err = p.SSHConnections().Acquire(ctx, held.ID)
		return err
	}, drop)
	if use == nil && errors.Is(remove, sshconnections.ErrConflict) {
		release()
		if err := drop(); err != nil {
			t.Fatal(err)
		}
	} else if !errors.Is(use, sshconnections.ErrUnavailable) || remove != nil || release != nil {
		t.Fatalf("inconsistent acquire/delete results: %v, %v", use, remove)
	}
	if r, release, err := p.SSHConnections().Acquire(ctx, held.ID); !errors.Is(err, sshconnections.ErrUnavailable) || release != nil || len(r.Ciphertext) != 0 {
		t.Fatalf("retired key returned: %v", err)
	}
}
