// Package providers owns managed provider definitions and exact session bindings.
package providers

import (
	"context"
	"errors"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
	"github.com/baldaworks/runtime/v2/agentconfig"
)

const (
	StorageFormatVersion uint32 = 1
	// StorageFormatVersionSSH prevents local-only readers from running a remote revision.
	StorageFormatVersionSSH uint32 = 2
	// New formats prevent old readers from silently ignoring overrides.
	StorageFormatVersionOptions    uint32 = 3
	StorageFormatVersionSSHOptions uint32 = 4
	StorageFormatVersionBinary     uint32 = 5
	StorageFormatVersionSSHBinary  uint32 = 6
	// Legacy SSH revisions without a path always used an installed executable.
	StorageFormatVersionSSHNPX uint32 = 7
)

var (
	ErrInvalid     = errors.New("invalid provider definition")
	ErrConflict    = errors.New("provider state changed")
	ErrNotFound    = errors.New("provider not found")
	ErrUnavailable = errors.New("provider revision unavailable")
)

// InventoryFilter selects the current provider lifecycle projection.
type InventoryFilter string

const (
	InventoryActive  InventoryFilter = "active"
	InventoryDeleted InventoryFilter = "deleted"
	InventoryAll     InventoryFilter = "all"
)

type Source string

const (
	SourceConfigured Source = "configured"
	SourceManaged    Source = "managed"
)

type StateVersion uint64

type Record struct {
	ID                string
	CurrentRevisionID string
	Enabled           bool
	Deleted           bool
}

// Definition is the persisted public envelope. Config never contains an API
// key or environment value; protected fields only expose presence and names.
type Definition struct {
	BinaryPath       string      `json:"binary_path,omitempty"`
	Options          []ACPOption `json:"acp_options,omitempty"`
	SSHConnectionID  string      `json:"ssh_connection_id,omitempty"`
	Config           agentconfig.Config
	HasAPIKey        bool
	EnvironmentNames []string
	Reproducible     bool
}

type Revision struct {
	ID              string
	ProviderID      string
	DriverType      string
	ContractVersion uint32
	FormatVersion   uint32
	Definition      Definition
	ProtectedValues []byte `json:"-"`
	CreatedAt       time.Time
}

type State struct {
	DefaultID       string
	DefaultImported bool
	Version         StateVersion
	Records         []Record
	Revisions       []Revision
}

// Item is one secret-free provider inventory entry.
type Item struct {
	Default  Selection
	Source   Source
	Record   Record
	Revision Revision
}

// Inventory is one consistent public projection of configured and managed providers.
type Inventory struct {
	Default Selection
	Version StateVersion
	Items   []Item
}

type RevisionRef struct {
	ProviderID string
	RevisionID string
}

type Mutation struct {
	MarkImported bool
	// DefaultID is empty to keep the current selection. A selection-only
	// mutation leaves Record and Revision empty.
	DefaultID       string
	ExpectedVersion StateVersion
	Record          Record
	Revision        *Revision
	Audit           usercmd.AuditEvent
}

// Store is the single persistence port for provider state.
type Store interface {
	HasSSHConnection(ctx context.Context, id string) (bool, error)
	Read(ctx context.Context) (State, error)
	Apply(ctx context.Context, mutation Mutation) (State, error)
	Revisions(ctx context.Context, refs []RevisionRef) ([]Revision, error)
	ListRevisions(ctx context.Context) ([]Revision, error)
}

type ProtectedEdit struct {
	APIKey      *string
	Environment map[string]*string
}

type Change struct {
	BinaryPath string
	BinarySet  bool
	// Nil preserves settings on edit. A non-nil empty slice explicitly clears them.
	Options         []ACPOption
	SSHConnectionID string
	ExpectedVersion StateVersion
	ID              string
	Config          agentconfig.Config
	Protected       ProtectedEdit
	Audit           usercmd.AuditEvent
}

type Entry struct {
	ProviderID string
	Source     Source
	RevisionID string
}

type Binding struct {
	RootProviderID string
	Entries        []Entry
	Reproducible   bool
	Warnings       []string
}

type Compiled struct {
	options map[string][]ACPOption
	ssh     *SSHTransport
	Binding Binding
	Configs map[string]agentconfig.Config
}

// Capabilities describes one live runtime for the exact selected revision.
type Capabilities struct {
	Status      string
	Models      []string
	FastForward bool
}
