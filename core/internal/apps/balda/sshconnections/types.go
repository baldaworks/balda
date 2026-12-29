// Package sshconnections manages reusable access to trusted SSH hosts.
package sshconnections

import (
	"context"
	"errors"

	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
)

var (
	ErrInvalid         = errors.New("invalid SSH connection")
	ErrNotFound        = errors.New("SSH connection not found")
	ErrConflict        = errors.New("SSH connection changed or in use")
	ErrUnavailable     = errors.New("SSH connection unavailable")
	ErrHostKeyMismatch = errors.New("SSH host key mismatch")
	ErrAuthFailed      = errors.New("SSH authentication failed")
)

// FieldError identifies the invalid input without retaining its value.
type FieldError struct{ Field string }

func (e FieldError) Error() string { return ErrInvalid.Error() + ": " + e.Field }
func (FieldError) Unwrap() error   { return ErrInvalid }

// InUseError reports providers that still require this connection. A live
// lease can also block deletion after the last durable reference is gone.
type InUseError struct {
	ProviderIDs []string
}

func (InUseError) Error() string { return "SSH connection in use" }
func (InUseError) Unwrap() error { return ErrConflict }

// Connection is the public projection of an SSH endpoint.
type Connection struct {
	ID          string
	Name        string
	Host        string
	Port        int
	User        string
	Fingerprint string
	Version     int64
	Deleted     bool
}

// CreateInput names the endpoint, its pinned host key and a private key.
// Create takes ownership of PrivateKey and clears it before returning.
type CreateInput struct {
	Name        string
	Host        string
	Port        int
	User        string
	Fingerprint string
	PrivateKey  []byte `json:"-"`
}

// UpdateInput deliberately excludes endpoint changes. Use a new connection
// for a new host, port, user or host key. An empty PrivateKey retains the key.
// Update takes ownership of PrivateKey and clears it before returning.
type UpdateInput struct {
	Name       string
	PrivateKey []byte `json:"-"`
}

// Record stores ciphertext independently of the public record version.
type Record struct {
	Connection
	KeyVersion int64
	Ciphertext []byte `json:"-"`
}

// Mutation atomically replaces a versioned record and records the actor.
type Mutation struct {
	ExpectedVersion int64
	Record          Record
	Audit           usercmd.AuditEvent
}

// Usage reports retained providers and transient key leases at read time.
// Deletion rechecks both under the same transaction as the mutation.
type Usage struct {
	ProviderIDs []string
	InUse       bool
}

// Store reads active connections and commits changes with optimistic locking.
type Store interface {
	Usage(ctx context.Context, ids []string) (map[string]Usage, error)
	// Acquire prevents deletion until the returned release function is called.
	Acquire(ctx context.Context, id string) (Record, func(), error)
	List(ctx context.Context) ([]Record, error)
	Get(ctx context.Context, id string) (Record, error)
	Apply(ctx context.Context, mutation Mutation) error
}
