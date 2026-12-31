package integrationcmd

import "errors"

var (
	// ErrConflict reports an occupied identity or a stale revision.
	ErrConflict = errors.New("integration identity or revision conflict")
	// ErrUnavailable bounds storage failures at the integration boundary.
	ErrUnavailable = errors.New("integration storage unavailable")
	// ErrIdentity and ErrRegistration preserve distinct safe activation outcomes.
	ErrIdentity     = errors.New("integration identity check failed")
	ErrRegistration = errors.New("integration callback registration failed")
)

// Record is the desired configuration, without credential material.
// AccountKey is the adapter-confirmed account including its server or workspace.
type Record struct {
	Revision
	ChannelType  string
	AccountKey   string
	DisplayName  string
	ProviderID   string
	SettingsJSON string
	Enabled      bool
	Deleted      bool
}

// ProtectedCredential binds one sealed value to its connection and purpose.
type ProtectedCredential struct {
	ID         ID
	Purpose    string
	Ciphertext []byte `json:"-"`
}

// DestinationSet is a single read of the import state and connections for one transport.
type DestinationSet struct {
	Imported    bool
	OriginID    string
	Connections []Destination
}

// Destination is the public subset needed to check a saved recipient.
type Destination struct {
	ID      string
	Enabled bool
}

// Phase is the public lifecycle state of a saved connection.
type Phase string

const (
	Disabled   Phase = "Disabled"
	Connecting Phase = "Connecting"
	Connected  Phase = "Connected"
	Failed     Phase = "Error"
)

// Status never exposes the SDK, the account settings or an activation error.
type Status struct {
	FailureCode string
	Revision
	ChannelType string
	Phase       Phase
}
