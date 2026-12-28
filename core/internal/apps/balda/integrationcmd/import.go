package integrationcmd

// Origin is the only offline source of an unverified connection.
// Scope identifies a service for previous user grants. Workspace principals
// already include their scope, which may be unavailable until activation.
type Origin struct {
	Record       Record
	Credentials  []ProtectedCredential
	SubjectScope string
}

// OriginalRoute maps queued work to its sole original owner. A nonempty
// endpoint records that the old HTTP path has already been retired.
type OriginalRoute struct {
	ChannelType       string
	ID                ID
	ConfirmedEndpoint string
}
