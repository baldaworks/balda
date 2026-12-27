// Package webhookcmd defines transport-neutral webhook intake and receipts.
package webhookcmd

import (
	"errors"
	"fmt"
	"text/template"
	"time"

	"github.com/baldaworks/balda/internal/apps/balda/deliverycmd"
	"github.com/baldaworks/balda/internal/apps/balda/destinationcmd"
)

const (
	MaxBodyBytes           = 1 << 20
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

var (
	// ErrRouteNotFound indicates no active route at the requested path.
	ErrRouteNotFound = errors.New("webhook route not found")
	// ErrUnauthorized indicates the route credential was absent or invalid.
	ErrUnauthorized = errors.New("webhook route unauthorized")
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

// Result is the stable acceptance receipt returned to the HTTP receiver.
type Result struct {
	RequestID string
	MessageID string
	Duplicate bool
	JobID     string
	Stream    string
	Sequence  uint64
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

// TargetNotFoundError means a configured destination is unavailable.
type TargetNotFoundError struct{ Cause error }

func (e *TargetNotFoundError) Error() string {
	if e == nil || e.Cause == nil {
		return "target not found"
	}
	return e.Cause.Error()
}

func (e *TargetNotFoundError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}

func IsTargetNotFound(err error) bool {
	var targetErr *TargetNotFoundError
	return errors.As(err, &targetErr)
}

// QueueFullError means durable publication is under backpressure.
type QueueFullError struct{ Cause error }

func (e *QueueFullError) Error() string {
	if e == nil || e.Cause == nil {
		return "command queue is full"
	}
	return e.Cause.Error()
}

func (e *QueueFullError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}

func IsQueueFull(err error) bool {
	var queueErr *QueueFullError
	return errors.As(err, &queueErr)
}

// DispatchFailedError means admission or durable publication failed.
type DispatchFailedError struct{ Cause error }

func (e *DispatchFailedError) Error() string {
	if e == nil || e.Cause == nil {
		return "dispatch failed"
	}
	return e.Cause.Error()
}

func (e *DispatchFailedError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}

func IsDispatchFailed(err error) bool {
	var dispatchErr *DispatchFailedError
	return errors.As(err, &dispatchErr)
}

// InvalidRequestError identifies invalid normalized input.
type InvalidRequestError struct {
	Field   string
	Message string
}

func (e *InvalidRequestError) Error() string {
	if e == nil {
		return "invalid request"
	}
	if e.Field != "" {
		return fmt.Sprintf("invalid request: %s: %s", e.Field, e.Message)
	}
	return fmt.Sprintf("invalid request: %s", e.Message)
}

func IsInvalidRequest(err error) bool {
	var invalidErr *InvalidRequestError
	return errors.As(err, &invalidErr)
}
