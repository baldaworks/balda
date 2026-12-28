//go:build unit || (!integration && !e2e)

package sshconnections

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/secrets"
	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
	"golang.org/x/crypto/ssh"
)

type memoryStore struct {
	Record
	audit usercmd.AuditEvent
}

func (s *memoryStore) List(context.Context) ([]Record, error) {
	if s.ID == "" || s.Deleted {
		return nil, nil
	}
	return []Record{s.Record}, nil
}

func (s *memoryStore) Get(_ context.Context, id string) (Record, error) {
	if id != s.ID || s.Deleted {
		return Record{}, ErrNotFound
	}
	return s.Record, nil
}

func (*memoryStore) Usage(context.Context, []string) (map[string]Usage, error) {
	return nil, nil
}

func (s *memoryStore) Acquire(ctx context.Context, id string) (Record, func(), error) {
	record, err := s.Get(ctx, id)
	return record, func() {}, err
}

func (s *memoryStore) Apply(_ context.Context, m Mutation) error {
	if m.ExpectedVersion != s.Version {
		return ErrConflict
	}
	s.Record, s.audit = m.Record, m.Audit
	return nil
}

func testService(t *testing.T, store Store, value byte) *Service {
	t.Helper()
	root, err := secrets.NewRoot(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{value}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	protector, err := root.Protector(secrets.ScopeSSHConnectionKey)
	if err != nil {
		t.Fatal(err)
	}
	return NewService(store, protector, nil)
}

func testInput(t *testing.T, value byte) CreateInput {
	t.Helper()
	key, err := ssh.MarshalPrivateKey(ed25519.NewKeyFromSeed(bytes.Repeat([]byte{value}, 32)), "ssh-test-only")
	if err != nil {
		t.Fatal(err)
	}
	return CreateInput{
		Name: "Тест", Host: "agent.example.org", Port: 22, User: "agent",
		Fingerprint: "SHA256:" + base64.RawStdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)),
		PrivateKey:  pem.EncodeToMemory(key),
	}
}

func TestConnectionMutations(t *testing.T) {
	ctx := t.Context()
	store := new(memoryStore)
	service := testService(t, store, 1)
	audit := usercmd.AuditEvent{ID: "event", Source: "test", OccurredAt: time.Now()}
	input := testInput(t, 2)
	conn, err := service.Create(ctx, input, audit)
	if err != nil || conn.ID == "" || conn.Version != 1 || conn.Host != input.Host {
		t.Fatalf("Create = %+v, %v", conn, err)
	}
	if !bytes.Equal(input.PrivateKey, make([]byte, len(input.PrivateKey))) {
		t.Fatal("input key not cleared")
	}
	projection, err := service.Get(ctx, conn.ID)
	if err != nil || projection != conn {
		t.Fatalf("Get = %+v, %v", projection, err)
	}
	list, err := service.List(ctx)
	if err != nil || len(list) != 1 || list[0] != conn {
		t.Fatalf("List = %+v, %v", list, err)
	}
	public, err := json.Marshal([]any{projection, list, store.audit, store.Record})
	if err != nil || bytes.Contains(public, []byte("PRIVATE KEY")) || bytes.Contains(public, []byte(base64.StdEncoding.EncodeToString(store.Ciphertext))) {
		t.Fatal("failed to produce a public projection")
	}
	if store.audit.TargetID != conn.ID || store.audit.TargetType != usercmd.AuditTargetSSHConnection {
		t.Fatal("audit did not identify the SSH connection")
	}
	before := bytes.Clone(store.Ciphertext)
	renamed, err := service.Update(ctx, conn.ID, conn.Version, UpdateInput{Name: "renamed"}, audit)
	if err != nil || renamed.Version != 2 || !bytes.Equal(store.Ciphertext, before) || store.KeyVersion != 1 {
		t.Fatalf("rename changed the key or failed: %v", err)
	}
	if err := service.Delete(ctx, conn.ID, conn.Version, audit); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale delete = %v", err)
	}
	replacement := UpdateInput{Name: renamed.Name, PrivateKey: testInput(t, 3).PrivateKey}
	rotated, err := service.Update(ctx, conn.ID, renamed.Version, replacement, audit)
	if err != nil || rotated.Version != 3 || store.KeyVersion != 2 || bytes.Equal(store.Ciphertext, before) {
		t.Fatalf("rotation did not advance the key: %v", err)
	}
	if err := service.ValidateCredentials(ctx); err != nil {
		t.Fatal(err)
	}
	if err := service.Delete(ctx, conn.ID, rotated.Version, audit); err != nil || len(store.Ciphertext) != 0 || !store.Deleted {
		t.Fatalf("delete did not clear the key: %v", err)
	}
	if _, err := service.Get(ctx, conn.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("read deleted connection = %v", err)
	}
}

func TestCredentialBinding(t *testing.T) {
	ctx := t.Context()
	store := new(memoryStore)
	service := testService(t, store, 1)
	_, err := service.Create(ctx, testInput(t, 3), usercmd.AuditEvent{ID: "create", Source: "test", OccurredAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	if err := testService(t, store, 2).ValidateCredentials(ctx); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("wrong root = %v", err)
	}
	for name, mutate := range map[string]func(*Record){
		"id":          func(r *Record) { r.ID = "another-id" },
		"user":        func(r *Record) { r.User = "other" },
		"host":        func(r *Record) { r.Host = "other.example.org" },
		"port":        func(r *Record) { r.Port++ },
		"version":     func(r *Record) { r.Version++; r.KeyVersion++ },
		"fingerprint": func(r *Record) { r.Fingerprint = "SHA256:" + strings.Repeat("A", 43) },
	} {
		t.Run(name, func(t *testing.T) {
			tampered := *store
			mutate(&tampered.Record)
			if err := testService(t, &tampered, 1).ValidateCredentials(ctx); !errors.Is(err, ErrUnavailable) {
				t.Fatalf("substitution = %v", err)
			}
		})
	}
}

func TestInvalidConnection(t *testing.T) {
	for name, mutate := range map[string]func(*CreateInput){
		"name":                  func(in *CreateInput) { in.Name = " " },
		"user":                  func(in *CreateInput) { in.User = "shared user" },
		"url":                   func(in *CreateInput) { in.Host = "ssh://user@host" },
		"port":                  func(in *CreateInput) { in.Port = 65536 },
		"fingerprint":           func(in *CreateInput) { in.Fingerprint = "" },
		"malformed fingerprint": func(in *CreateInput) { in.Fingerprint = "SHA256:not-a-digest" },
		"private key":           func(in *CreateInput) { in.PrivateKey = []byte("invalid-private-key-marker") },
	} {
		t.Run(name, func(t *testing.T) {
			store := new(memoryStore)
			in := testInput(t, 1)
			mutate(&in)
			audit := usercmd.AuditEvent{ID: "event", Source: "test", OccurredAt: time.Now()}
			_, err := testService(t, store, 2).Create(t.Context(), in, audit)
			if !errors.Is(err, ErrInvalid) || strings.Contains(err.Error(), "marker") || store.ID != "" {
				t.Fatal("invalid connection must be rejected without disclosing the credential")
			}
		})
	}
}
