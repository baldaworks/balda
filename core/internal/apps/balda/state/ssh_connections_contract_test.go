//go:build integration && (sqlite || postgres)

package state

import (
	"bytes"
	"crypto/ed25519"
	"database/sql"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/secrets"
	"github.com/baldaworks/balda/core/internal/apps/balda/sshconnections"
	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
	"github.com/pressly/goose/v3"
	"golang.org/x/crypto/ssh"
)

func checkSSHConnectionMigration(t *testing.T, db *sql.DB, migrations *goose.Provider, previous int64) {
	t.Helper()
	ctx := t.Context()
	if _, err := migrations.UpTo(ctx, previous); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO balda_provider_records (provider_id, current_revision_id, enabled, deleted)
			VALUES ('local', 'original', 1, 0)`,
		`INSERT INTO balda_provider_revisions
			(provider_id, revision_id, driver_type, contract_version, format_version, definition_json, protected_values, created_at)
			VALUES ('local', 'original', 'opencode_acp', 1, 1, '{"Config":{"type":"opencode_acp"}}', '', '2026-01-01T00:00:00Z')`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := migrations.Up(ctx); err != nil {
		t.Fatal(err)
	}
	var count int
	var definition string
	err := db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM balda_ssh_connections), r.definition_json
		FROM balda_provider_records p JOIN balda_provider_revisions r
		ON p.provider_id = r.provider_id AND p.current_revision_id = r.revision_id
		WHERE p.provider_id = 'local' AND r.revision_id = 'original' AND p.enabled = 1 AND p.deleted = 0`).Scan(&count, &definition)
	if err != nil || count != 0 || definition != `{"Config":{"type":"opencode_acp"}}` {
		t.Fatalf("upgraded connection count = %d, local definition = %q, err = %v", count, definition, err)
	}
}

func sshContractService(t *testing.T, p Provider, marker byte) *sshconnections.Service {
	t.Helper()
	root, err := secrets.NewRoot(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{marker}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	protector, err := root.Protector(secrets.ScopeSSHConnectionKey)
	if err != nil {
		t.Fatal(err)
	}
	return sshconnections.NewService(p.SSHConnections(), protector, nil)
}

func sshContractKey(t *testing.T) []byte {
	t.Helper()
	_, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(key, "test-private-key")
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(block)
}

func sshContractAudit(id string) usercmd.AuditEvent {
	return usercmd.AuditEvent{ID: id, Source: "test", OccurredAt: time.Now().UTC()}
}

func createSSHConnection(t *testing.T, service *sshconnections.Service, name string) sshconnections.Connection {
	t.Helper()
	c, err := service.Create(t.Context(), sshconnections.CreateInput{
		Name: name, Host: "agent.example.test", Port: 22, User: "agent",
		Fingerprint: "SHA256:" + base64.RawStdEncoding.EncodeToString(bytes.Repeat([]byte{4}, 32)),
		PrivateKey:  sshContractKey(t),
	}, sshContractAudit("create-"+name))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func checkSSHConnections(t *testing.T, open contractOpener) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "state.db")
	p, err := open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if p != nil {
			closeContractProvider(t, p)
		}
	}()
	service := sshContractService(t, p, 1)
	c := createSSHConnection(t, service, "worker")
	original, err := p.SSHConnections().Get(ctx, c.ID)
	if err != nil || original.Version != 1 || original.KeyVersion != 1 || len(original.Ciphertext) == 0 ||
		original.Ciphertext[0] != 2 || bytes.Contains(original.Ciphertext, []byte("PRIVATE KEY")) {
		t.Fatalf("encrypted record was not stored: %v", err)
	}
	// Force an audit failure after writing the row. The version must roll back.
	if _, err := service.Update(ctx, c.ID, 1, sshconnections.UpdateInput{Name: "rollback"}, sshContractAudit("create-worker")); err == nil {
		t.Fatal("duplicate audit ID accepted")
	}
	update := func(name string) sshconnections.Mutation {
		r := original
		r.Version++
		r.Name = name
		audit := sshContractAudit(name)
		audit.Action, audit.Outcome = usercmd.AuditActionSSHConnectionChanged, usercmd.AuditOutcomeSucceeded
		audit.TargetType, audit.TargetID = usercmd.AuditTargetSSHConnection, c.ID
		return sshconnections.Mutation{Record: r, ExpectedVersion: 1, Audit: audit}
	}
	changedHost := update("retarget")
	changedHost.Record.Host = "other.example.test"
	if err := p.SSHConnections().Apply(ctx, changedHost); !errors.Is(err, sshconnections.ErrInvalid) {
		t.Fatalf("retarget error = %v", err)
	}
	results := make(chan error, 2)
	for _, name := range []string{"one", "two"} {
		go func() { results <- p.SSHConnections().Apply(ctx, update(name)) }()
	}
	first, second := <-results, <-results
	if !(first == nil && errors.Is(second, sshconnections.ErrConflict) || second == nil && errors.Is(first, sshconnections.ErrConflict)) {
		t.Fatalf("concurrent rename errors = %v, %v", first, second)
	}
	renamed, err := p.SSHConnections().Get(ctx, c.ID)
	if err != nil || renamed.Version != 2 || renamed.KeyVersion != 1 || !bytes.Equal(renamed.Ciphertext, original.Ciphertext) {
		t.Fatalf("rename did not retain original key: %v", err)
	}
	updated, err := service.Update(ctx, c.ID, 2, sshconnections.UpdateInput{Name: "updated"}, sshContractAudit("rename"))
	if err != nil || updated.Version != 3 {
		t.Fatalf("rename: %v", err)
	}
	kept, err := p.SSHConnections().Get(ctx, c.ID)
	if err != nil || !bytes.Equal(kept.Ciphertext, original.Ciphertext) || kept.KeyVersion != 1 {
		t.Fatalf("empty replacement changed key: %v", err)
	}
	rotated, err := service.Update(ctx, c.ID, 3, sshconnections.UpdateInput{Name: updated.Name, PrivateKey: sshContractKey(t)}, sshContractAudit("rotate"))
	if err != nil {
		t.Fatal(err)
	}
	closeContractProvider(t, p)
	p, err = open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	service = sshContractService(t, p, 1)
	if err := service.ValidateCredentials(ctx); err != nil {
		t.Fatal(err)
	}
	if err := sshContractService(t, p, 2).ValidateCredentials(ctx); !errors.Is(err, sshconnections.ErrUnavailable) {
		t.Fatalf("wrong root error = %v", err)
	}
	rows, err := p.SSHConnections().List(ctx)
	if err != nil || len(rows) != 1 || rows[0].Connection != rotated || rows[0].Version != 4 ||
		rows[0].KeyVersion != 2 || bytes.Equal(rows[0].Ciphertext, original.Ciphertext) {
		t.Fatalf("rotated record after restart: %v", err)
	}
	if err := service.Delete(ctx, c.ID, rotated.Version, sshContractAudit("delete")); err != nil {
		t.Fatal(err)
	}
	closeContractProvider(t, p)
	p, err = open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.SSHConnections().Get(ctx, c.ID); !errors.Is(err, sshconnections.ErrNotFound) {
		t.Fatalf("deleted record available: %v", err)
	}
	if items, err := p.SSHConnections().List(ctx); err != nil || len(items) != 0 {
		t.Fatalf("deleted record listed: %v", err)
	}
	reuse := update("reuse")
	reuse.Record, reuse.ExpectedVersion = original, 0
	if err := p.SSHConnections().Apply(ctx, reuse); !errors.Is(err, sshconnections.ErrConflict) {
		t.Fatalf("ID reuse error = %v", err)
	}
	var version, audits int
	err = contractDatabase(p).db.QueryRowContext(ctx, `SELECT c.version, count(a.event_id)
		FROM balda_ssh_connections c LEFT JOIN balda_security_audit_events a
		ON a.target_id = c.id AND a.target_type = 'ssh_connection' AND a.action = 'ssh.connection.changed'
		WHERE c.deleted = 1 AND c.encrypted_key IS NULL GROUP BY c.id, c.version`).Scan(&version, &audits)
	if err != nil || version != 5 || audits != 5 {
		t.Fatalf("tombstone version = %d, audits = %d, err = %v", version, audits, err)
	}
}
