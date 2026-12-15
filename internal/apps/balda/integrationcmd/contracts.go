// Package integrationcmd defines transport-independent values for managing
// individual transport connections. These values never carry credentials.
package integrationcmd

// ID identifies one connection for its lifetime, including after deletion.
type ID string

// Revision identifies the exact desired configuration to apply to a live client.
type Revision struct {
	ID      ID
	Version uint64
}

// SetEnabled changes admission for one connection without editing its filters.
type SetEnabled struct {
	Expected Revision
	Enabled  bool
}

// Retry requests another activation of the same saved configuration.
type Retry struct {
	Expected Revision
}
