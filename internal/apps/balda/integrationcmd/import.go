package integrationcmd

// Origin is the only offline source of an unverified connection.
// Scope identifies a service for previous user grants. Workspace principals
// already include their scope, which may be unavailable until activation.
type Origin struct {
	Record       Record
	Credentials  []ProtectedCredential
	SubjectScope string
}
