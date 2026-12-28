// Package webhookcmd defines transport-neutral webhook intake and receipts.
package webhookcmd

import (
	"text/template"
	"time"

	webhookapi "github.com/baldaworks/balda/api/webhook"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliverycmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/destinationcmd"
)

const (
	MaxBodyBytes           = webhookapi.MaxBodyBytes
	MaxRouteNameBytes      = 128
	MaxRequestIDBytes      = 512
	MaxDedupeKeyBytes      = 1024
	MaxPromptBytes         = 1 << 20
	MaxReceiptMessageBytes = 512
	MaxReceiptStreamBytes  = 256
	// SourceExternal identifies an admitted external webhook request.
	SourceExternal = "external"
	// SourceTest identifies an administrator Test POST.
	SourceTest = "test"
)

// Inbound carries a bounded HTTP request into webhook application policy.
type Inbound struct {
	RequestID     string
	Path          string
	Method        string
	RawBody       string
	Headers       map[string]string
	Test          bool
	TestAuthority *TestAuthority
}

// TestAuthority fences an administrator test at durable admission.
type TestAuthority struct {
	ServiceAccountDigest                                       string `json:"-"`
	UserID, SessionID                                          string
	UserVersion, CredentialVersion, MFAVersion, SessionVersion uint64
	RouteVersion                                               uint64
	ConfirmDisabled                                            bool
	At                                                         time.Time
}

// PreparedRoute freezes an authorized route before the body is read.
// The receiver only inspects identity and acknowledgement; policy uses the rest.
type PreparedRoute struct {
	Name, Path     string
	Version        uint64
	ProviderID     string
	PromptTemplate *template.Template
	ReportTo       *destinationcmd.Target
	AckOnDelivery  bool
	DedupeSource   string
	DedupeHeader   string
	AuthHeader     string
}

// Request is the normalized invocation accepted by webhook application policy.
type Request struct {
	RequestID     string
	RouteName     string
	ProviderID    string
	Prompt        string
	RawBody       string
	Test          bool
	TestAuthority *TestAuthority
	ReportTo      *destinationcmd.Target
	DedupeKey     string
	// LegacyDedupeKey is read only. It may contain an old route credential and
	// must never be persisted on a new admission or included in output/logs.
	LegacyDedupeKey string `json:"-"`
}

// Admission freezes one authenticated webhook request before actor publication.
// The provider and report locator are frozen at admission so later route
// edits cannot redirect accepted work.
type Admission struct {
	ProviderID    string
	RouteName     string
	DedupeKey     string
	RequestID     string
	Prompt        string
	RawBody       *string
	Source        string
	TestAuthority *TestAuthority
	JobID         string
	SessionID     string
	ReportTo      *deliverycmd.Locator
	CreatedAt     time.Time
	MessageID     string
	Stream        string
	Sequence      uint64
}

// Receipt identifies a durable JobActor dispatch.
type Receipt struct {
	MessageID string
	Stream    string
	Sequence  uint64
}
