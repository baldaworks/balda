package integrationcmd

import (
	"errors"
	"time"
)

var (
	ErrNotFound  = errors.New("integration not found")
	ErrForbidden = errors.New("integration administration denied")
	ErrDuplicate = errors.New("integration account already configured")
)

// FieldError contains only schema names and stable reason codes.
type FieldError struct{ Field, Code string }

func (e FieldError) Error() string { return "invalid integration configuration" }

type Authority struct {
	ServiceAccountDigest                                       string `json:"-"`
	UserID, SessionID                                          string
	UserVersion, CredentialVersion, MFAVersion, SessionVersion uint64
	At                                                         time.Time
}

// Options is the public allowlist. Fields used only during migration never
// appear here. Optional switches distinguish an omitted default from false.
type Options struct {
	Mode                   string `json:"mode,omitempty"`
	Formatting             string `json:"formatting,omitempty"`
	Direct                 *bool  `json:"direct,omitempty"`
	Groups                 *bool  `json:"groups,omitempty"`
	PlanUpdates            *bool  `json:"plan_updates,omitempty"`
	IncludePrivateChannels *bool  `json:"include_private_channels,omitempty"`
	EnableStreaming        *bool  `json:"enable_streaming,omitempty"`
	SuggestedPrompts       *bool  `json:"suggested_prompts,omitempty"`
	ServerURL              string `json:"server_url,omitempty"`
	BotUserID              string `json:"bot_user_id,omitempty"`
	BotUsername            string `json:"bot_username,omitempty"`
	CommandsEnabled        *bool  `json:"commands_enabled,omitempty"`
	BotEmail               string `json:"bot_email,omitempty"`
}

type Input struct {
	Expected                 Revision
	ChannelType, DisplayName string
	ProviderID               *string
	Enabled                  bool
	Options                  Options
	Secrets                  map[string]string `json:"-"`
}

type Endpoint struct{ Name, URL string }
type Item struct {
	Status
	DisplayName string
	ProviderID  string
	Enabled     bool
	Options     Options
	Endpoints   []Endpoint
}

type Query struct {
	Search, ChannelType, Status, Sort, Direction string
	Page, PerPage                                int
}

type Page struct {
	Items                []Item
	Total, Page, PerPage int
	WebhookAvailable     bool
}

type Action string

const (
	Create Action = "create"
	Update Action = "update"
	Select Action = "select"
	Delete Action = "delete"
)

type Mutation struct {
	Action      Action
	Authority   Authority
	Expected    Revision
	Record      Record
	Credentials []ProtectedCredential
}
