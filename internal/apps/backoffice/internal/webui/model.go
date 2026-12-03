// Package webui owns Backoffice-safe view models, embedded presentation, and
// the SSR/HTMX response protocol.
package webui

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/baldaworks/balda/internal/apps/balda/usercmd"
)

// Location is an allowlisted Backoffice browser location.
type Location string

const (
	LocationLogin       Location = "/login"
	LocationOverview    Location = "/overview"
	LocationAgent       Location = "/agent"
	LocationAccess      Location = "/access"
	LocationAccount     Location = "/account"
	LocationAudit       Location = "/audit"
	LocationMCP         Location = "/mcp"
	LocationProviders   Location = "/providers"
	LocationSkills      Location = "/skills"
	LocationPlugins     Location = "/plugins"
	LocationSchedules   Location = "/schedules"
	LocationWebhooks    Location = "/webhooks"
	LocationAliases     Location = "/aliases"
	LocationHooks       Location = "/hooks"
	LocationChatArchive Location = "/chat-sessions"
	LocationFactMemory  Location = "/memory"
)

// Valid reports whether a location can be emitted by server navigation.
func (l Location) Valid() bool {
	switch l {
	case LocationChatArchive, LocationSkills, LocationHooks, LocationLogin, LocationOverview, LocationAgent, LocationAccess, LocationAccount, LocationAudit, LocationMCP, LocationProviders, LocationSchedules, LocationWebhooks, LocationAliases, LocationFactMemory, LocationPlugins:
		return true
	default:
		return false
	}
}

// NavItem is one server-authorized navigation item.
type NavItem struct {
	Label   string
	Href    Location
	Icon    string
	Current bool
}

// NavGroup contains authorized links under one sidebar heading.
type NavGroup struct {
	Label string
	ID    string
	Items []NavItem
}

// CapabilityCard is a configured-only, secret-free integration projection.
type CapabilityCard struct {
	ID         string
	Name       string
	Mode       string
	RouteCount int
	Settings   []CapabilitySetting
	Endpoints  []CapabilityEndpoint
}

// CapabilitySetting is one explicit non-secret integration setting.
type CapabilitySetting struct {
	Label string
	Value string
}

// CapabilityEndpoint is one canonical callback location.
type CapabilityEndpoint struct {
	Label string
	URL   string
}

// AgentView is the safe effective agent configuration rendered read-only.
type AgentView struct {
	ProviderID        string
	ProviderType      string
	Profile           string
	Model             string
	ReasoningEffort   string
	GlobalInstruction string
}

// BindingView is the optional single transport binding shown read-only.
type BindingView struct {
	ID                string
	ChannelType       string
	Principal         string
	DisplayName       string
	ProviderUsername  string
	ProviderFirstName string
	Provenance        string
}

// UserView is the canonical user's safe browser projection.
type UserView struct {
	ID                string
	DisplayName       string
	Username          string
	Status            string
	Role              string
	CredentialState   string
	MustChange        bool
	Primary           bool
	Binding           *BindingView
	Bindings          []BindingView
	Version           uint64
	CredentialVersion uint64
}

// SessionView represents one server-side family, never an individual token generation.
type SessionView struct {
	ID             string
	Assurance      string
	CreatedAt      time.Time
	LastSeenAt     time.Time
	ExpiresAt      time.Time
	RevokedAt      time.Time
	Revoked        bool
	Expired        bool
	Current        bool
	DeviceLabel    string
	ConnectionPeer string
	Version        uint64
}

// AuditView is a safe immutable security-event projection.
type AuditView struct {
	ID                  string
	Action              string
	ActionLabel         string
	Outcome             string
	ActorUserID         string
	ActorName           string
	ActorSessionID      string
	ActorServiceAccount string
	TargetType          string
	TargetID            string
	TargetName          string
	OccurredAt          time.Time
}

// ErrorView is a user-facing error without provider internals.
type ErrorView struct {
	Heading string
	Message string
}

// QALink identifies one synthetic preview in the QA gallery.
type QALink struct {
	Label string
	Path  string
}

// MFAView contains only safe factor status and dates.
type MFAView struct {
	Enabled    bool
	Available  bool
	CreatedAt  time.Time
	LastUsedAt time.Time
}

// MFACeremonyView holds public browser options and a transient server transaction.
type MFACeremonyView struct {
	Registration bool
	OptionsJSON  string
	Transaction  string
	FinishPath   string
	CancelPath   string
	Confirm      bool
}

// Page is the closed safe model accepted by production templates.
type Page struct {
	Agent        *AgentView
	Skills       *SkillsView
	Plugins      *PluginsView
	MCP          *MCPView
	Providers    *ProvidersView
	Schedules    *SchedulesView
	Webhooks     *WebhooksView
	Aliases      *AliasesView
	ChatArchive  *ChatArchiveView
	FactMemory   *FactMemoryView
	Hooks        *HooksView
	RestartURL   string
	RestartLabel string
	MFA          *MFAView
	Ceremony     *MFACeremonyView

	// ViewerUsername identifies the signed-in operator, independently of User.
	ViewerUsername       string
	Title                string
	Current              Location
	Navigation           []NavGroup
	Capabilities         []CapabilityCard
	BindingForms         []BindingForm
	OwnUser              bool
	CreateUser           bool
	AccessSearch         string
	AccessRole           string
	AccessStatus         string
	AccessDisplayName    string
	AccessUsername       string
	AccessDraftRole      string
	AccessDraftStatus    string
	AccessOriginalRole   string
	AccessOriginalStatus string
	ErrorFormID          string
	Users                []UserView
	User                 *UserView
	Sessions             []SessionView
	SessionActionPrefix  string
	SessionNextURL       string
	MixedSessions        bool
	Audit                []AuditView
	Error                *ErrorView
	LoginUsername        string
	CSRFToken            string
	AutoRefresh          bool
	RefreshRetryable     bool
	ReturnTo             string
	AuditAction          string
	AuditActions         []AuditFilterOption
	AuditOutcome         string
	AuditTargetType      string
	AuditTargets         []AuditFilterOption
	AuditActor           string
	AuditFrom            string
	AuditTo              string
	NextURL              string
	Gallery              []QALink
	Preview              bool
}

// AuditFilterOption is one complete, typed audit-filter choice.
type AuditFilterOption struct {
	Value string
	Label string
}

// AuditActionOptions returns every action accepted by the audit query contract.
func AuditActionOptions() []AuditFilterOption {
	actions := []usercmd.AuditAction{
		usercmd.AuditActionUserCreated, usercmd.AuditActionUserUpdated, usercmd.AuditActionUserAccessChanged, usercmd.AuditActionUserRoleChanged, usercmd.AuditActionUserStatusChanged, usercmd.AuditActionCredentialChanged,
		usercmd.AuditActionBindingClaimCreated, usercmd.AuditActionInvitationIssued, usercmd.AuditActionInvitationRevoked, usercmd.AuditActionBindingAttached, usercmd.AuditActionBindingDetached, usercmd.AuditActionUserMigrated,
		usercmd.AuditActionLoginSucceeded, usercmd.AuditActionRefreshSucceeded, usercmd.AuditActionRefreshReplay, usercmd.AuditActionSessionRevoked, usercmd.AuditActionMFAVerified, usercmd.AuditActionMFAEnabled, usercmd.AuditActionMFAReplaced, usercmd.AuditActionMFADisabled, usercmd.AuditActionMFARecovered, usercmd.AuditActionLogout,
		usercmd.AuditActionMCPDefinitionChanged, usercmd.AuditActionMCPAuthorizationChanged, usercmd.AuditActionMCPCredentialsRenewed, usercmd.AuditActionScheduleDefinitionChanged, usercmd.AuditActionScheduleRunRequested,
		usercmd.AuditActionProviderChanged, usercmd.AuditActionWebhookRouteChanged, usercmd.AuditActionWebhookTestRequested,
		usercmd.AuditActionPluginInstalled, usercmd.AuditActionPluginUpgraded, usercmd.AuditActionPluginEnabled, usercmd.AuditActionPluginDisabled, usercmd.AuditActionPluginRolledBack, usercmd.AuditActionPluginRemoved, usercmd.AuditActionPluginRevisionPurged, usercmd.AuditActionPluginMarketplaceAdded, usercmd.AuditActionPluginMarketplaceRefreshed, usercmd.AuditActionPluginMarketplaceRefreshFailed, usercmd.AuditActionPluginOriginAdopted, usercmd.AuditActionPluginMarketplaceRemoved,
		usercmd.AuditActionSkillChanged, usercmd.AuditActionHookChanged, usercmd.AuditActionMemoryFactCreated, usercmd.AuditActionMemoryFactEdited, usercmd.AuditActionMemoryFactDeleted, usercmd.AuditActionAliasCreated, usercmd.AuditActionAliasRetargeted, usercmd.AuditActionAliasDeleted,
	}
	options := make([]AuditFilterOption, 0, len(actions))
	for _, action := range actions {
		options = append(options, AuditFilterOption{Value: string(action), Label: auditActionLabel(action)})
	}
	return options
}

// AuditTargetOptions returns every target accepted by the audit query contract.
func AuditTargetOptions() []AuditFilterOption {
	targets := []usercmd.AuditTargetType{usercmd.AuditTargetUser, usercmd.AuditTargetSession, usercmd.AuditTargetBinding, usercmd.AuditTargetSystem, usercmd.AuditTargetMigration, usercmd.AuditTargetMCP, usercmd.AuditTargetSchedule, usercmd.AuditTargetProvider, usercmd.AuditTargetWebhookRoute, usercmd.AuditTargetPlugin, usercmd.AuditTargetPluginMarketplace, usercmd.AuditTargetSkill, usercmd.AuditTargetHook, usercmd.AuditTargetMemoryFact, usercmd.AuditTargetAlias}
	options := make([]AuditFilterOption, 0, len(targets))
	for _, target := range targets {
		options = append(options, AuditFilterOption{Value: string(target), Label: auditTargetLabel(target)})
	}
	return options
}

// Navigation derives non-empty sidebar groups from current server capabilities.
func Navigation(capabilities usercmd.BackofficeCapabilities, current Location) []NavGroup {
	item := func(label string, href Location, icon string) NavItem {
		return NavItem{Label: label, Href: href, Icon: icon, Current: current == href}
	}
	var groups []NavGroup
	if capabilities.Overview {
		groups = append(groups, NavGroup{
			Label: "Workspace", ID: "nav-workspace",
			Items: []NavItem{
				item("Overview", LocationOverview, "bi-speedometer2"),
				item("Agent", LocationAgent, "bi-robot"),
			},
		})
	}
	if capabilities.ViewChatArchive && len(groups) > 0 {
		groups[0].Items = append(groups[0].Items, item("Chat sessions", LocationChatArchive, "bi-chat-left-text"))
	}
	var operations []NavItem
	if capabilities.ManagePlugins {
		operations = append(operations, item("Plugins", LocationPlugins, "bi-box-seam"), item("Skills", LocationSkills, "bi-journal-code"))
	}
	if capabilities.ManageMCP {
		operations = append(operations, item("MCP", LocationMCP, "bi-tools"))
	}
	if capabilities.ManageSchedules {
		operations = append(operations, item("Schedules", LocationSchedules, "bi-calendar-event"))
	}
	if capabilities.ManageWebhooks {
		operations = append(operations, item("Webhooks", LocationWebhooks, "bi-link-45deg"))
	}
	if capabilities.ManageAliases {
		operations = append(operations, item("Aliases", LocationAliases, "bi-signpost-split"))
	}
	if capabilities.ManageHooks {
		operations = append(operations, item("Agent hooks", LocationHooks, "bi-lightning"))
	}
	if capabilities.ManageFactMemory {
		operations = append(operations, item("Fact memory", LocationFactMemory, "bi-journal-text"))
	}
	if len(operations) > 0 {
		groups = append(groups, NavGroup{Label: "Operations", ID: "nav-operations", Items: operations})
	}
	var administration []NavItem
	if capabilities.ManageProviders {
		administration = append(administration, item("Providers", LocationProviders, "bi-cpu"))
	}
	if capabilities.ManageUsers {
		administration = append(administration, item("Access", LocationAccess, "bi-people"))
	}
	if capabilities.ViewAudit {
		administration = append(administration, item("Audit", LocationAudit, "bi-shield-check"))
	}
	if len(administration) > 0 {
		groups = append(groups, NavGroup{Label: "Administration", ID: "nav-administration", Items: administration})
	}
	return groups
}

// ProjectUser constructs the explicit safe projection of a canonical user.
func ProjectUser(user usercmd.User) UserView {
	view := UserView{
		ID: user.ID, DisplayName: user.DisplayName, Username: user.Username,
		Status: string(user.Status), Role: string(user.Role), CredentialState: string(user.Credential.State),
		MustChange: user.Credential.MustChange, Primary: user.Primary,
		Version: user.Version, CredentialVersion: user.Credential.Version,
	}
	if user.Binding != nil {
		view.Binding = &BindingView{
			ID:          user.Binding.ID,
			ChannelType: user.Binding.ChannelType, Principal: user.Binding.Principal,
			DisplayName: user.Binding.DisplayName, ProviderUsername: user.Binding.ProviderUsername,
			ProviderFirstName: user.Binding.ProviderFirstName, Provenance: user.Binding.Provenance,
		}
	}
	bindings := user.Bindings
	if len(bindings) == 0 && user.Binding != nil {
		bindings = []usercmd.Binding{*user.Binding}
	}
	for _, binding := range bindings {
		view.Bindings = append(view.Bindings, BindingView{
			ID: binding.ID, ChannelType: binding.ChannelType, Principal: binding.Principal,
			DisplayName: binding.DisplayName, ProviderUsername: binding.ProviderUsername,
			ProviderFirstName: binding.ProviderFirstName, Provenance: binding.Provenance,
		})
	}
	return view
}

// ProjectSession constructs one family-level session row.
func ProjectSession(summary usercmd.SessionSummary, currentFamilyID string, now time.Time) SessionView {
	return SessionView{
		ID: summary.ID, Assurance: string(summary.Assurance), CreatedAt: summary.CreatedAt,
		LastSeenAt: summary.LastSeenAt, ExpiresAt: summary.ExpiresAt, RevokedAt: summary.RevokedAt,
		Revoked: !summary.RevokedAt.IsZero(), Expired: !now.Before(summary.ExpiresAt),
		Current: summary.ID == currentFamilyID, DeviceLabel: summary.DeviceLabel,
		ConnectionPeer: summary.ConnectionPeer, Version: summary.Version,
	}
}

// ProjectAudit constructs a safe audit row.
func ProjectAudit(event usercmd.AuditEvent) AuditView {
	actorName := "System"
	if event.ActorUserID != "" {
		actorName = "Former or unavailable user"
	}
	return AuditView{
		ID: safeAuditID(event.ID), Action: string(event.Action), Outcome: string(event.Outcome),
		ActionLabel: auditActionLabel(event.Action),
		ActorUserID: safeAuditID(event.ActorUserID), ActorName: actorName,
		ActorSessionID: safeAuditID(event.ActorSessionID),
		TargetType:     string(event.TargetType), TargetID: safeAuditTargetID(event.TargetType, event.TargetID),
		TargetName: auditTargetLabel(event.TargetType), OccurredAt: event.OccurredAt,
	}
}

func auditActionLabel(action usercmd.AuditAction) string {
	switch action {
	case usercmd.AuditActionUserCreated:
		return "Created user"
	case usercmd.AuditActionUserUpdated:
		return "Updated user"
	case usercmd.AuditActionUserAccessChanged, usercmd.AuditActionUserRoleChanged, usercmd.AuditActionUserStatusChanged:
		return "Changed user access"
	case usercmd.AuditActionCredentialChanged:
		return "Changed credential"
	case usercmd.AuditActionBindingAttached:
		return "Added chat binding"
	case usercmd.AuditActionBindingDetached:
		return "Removed chat binding"
	case usercmd.AuditActionBindingClaimCreated, usercmd.AuditActionInvitationIssued:
		return "Created binding invitation"
	case usercmd.AuditActionInvitationRevoked:
		return "Cancelled binding invitation"
	case usercmd.AuditActionUserMigrated:
		return "Migrated user"
	case usercmd.AuditActionLoginSucceeded:
		return "Signed in"
	case usercmd.AuditActionRefreshSucceeded:
		return "Restored browser session"
	case usercmd.AuditActionRefreshReplay:
		return "Detected session token replay"
	case usercmd.AuditActionSessionRevoked:
		return "Ended browser session"
	case usercmd.AuditActionMFAVerified:
		return "Verified passkey"
	case usercmd.AuditActionMFAEnabled:
		return "Enabled two-factor authentication"
	case usercmd.AuditActionMFAReplaced:
		return "Replaced passkey"
	case usercmd.AuditActionMFADisabled:
		return "Disabled two-factor authentication"
	case usercmd.AuditActionMFARecovered:
		return "Recovered two-factor access offline"
	case usercmd.AuditActionLogout:
		return "Signed out"
	case usercmd.AuditActionMCPDefinitionChanged:
		return "Changed MCP definition"
	case usercmd.AuditActionMCPAuthorizationChanged:
		return "Changed MCP authorization"
	case usercmd.AuditActionMCPCredentialsRenewed:
		return "Renewed MCP credentials"
	case usercmd.AuditActionScheduleDefinitionChanged:
		return "Changed schedule"
	case usercmd.AuditActionScheduleRunRequested:
		return "Requested schedule run"
	case usercmd.AuditActionProviderChanged:
		return "Changed provider"
	case usercmd.AuditActionWebhookRouteChanged:
		return "Changed webhook route"
	case usercmd.AuditActionWebhookTestRequested:
		return "Requested webhook test"
	case usercmd.AuditActionPluginInstalled:
		return "Installed plugin"
	case usercmd.AuditActionPluginUpgraded:
		return "Upgraded plugin"
	case usercmd.AuditActionPluginEnabled:
		return "Enabled plugin"
	case usercmd.AuditActionPluginDisabled:
		return "Disabled plugin"
	case usercmd.AuditActionPluginRolledBack:
		return "Rolled back plugin"
	case usercmd.AuditActionPluginRemoved:
		return "Removed plugin"
	case usercmd.AuditActionPluginRevisionPurged:
		return "Purged plugin revision"
	case usercmd.AuditActionPluginMarketplaceAdded:
		return "Added plugin marketplace"
	case usercmd.AuditActionPluginMarketplaceRefreshed:
		return "Refreshed plugin marketplace"
	case usercmd.AuditActionPluginMarketplaceRefreshFailed:
		return "Plugin marketplace refresh failed"
	case usercmd.AuditActionPluginOriginAdopted:
		return "Adopted plugin origin"
	case usercmd.AuditActionPluginMarketplaceRemoved:
		return "Removed plugin marketplace"
	case usercmd.AuditActionSkillChanged:
		return "Changed skill"
	case usercmd.AuditActionHookChanged:
		return "Agent hook changed"
	case usercmd.AuditActionMemoryFactCreated:
		return "Created fact"
	case usercmd.AuditActionMemoryFactEdited:
		return "Edited fact"
	case usercmd.AuditActionMemoryFactDeleted:
		return "Deleted fact"
	case usercmd.AuditActionAliasCreated:
		return "Created alias"
	case usercmd.AuditActionAliasRetargeted:
		return "Retargeted alias"
	case usercmd.AuditActionAliasDeleted:
		return "Deleted alias"
	default:
		return "Security event"
	}
}

func auditTargetLabel(target usercmd.AuditTargetType) string {
	switch target {
	case usercmd.AuditTargetUser:
		return "User"
	case usercmd.AuditTargetSession:
		return "Browser session"
	case usercmd.AuditTargetBinding:
		return "Chat binding"
	case usercmd.AuditTargetSystem:
		return "System"
	case usercmd.AuditTargetMigration:
		return "Migration"
	case usercmd.AuditTargetHook:
		return "Agent hook"
	case usercmd.AuditTargetMemoryFact:
		return "Fact"
	case usercmd.AuditTargetAlias:
		return "Alias"
	case usercmd.AuditTargetMCP:
		return "MCP connection"
	case usercmd.AuditTargetSchedule:
		return "Schedule"
	case usercmd.AuditTargetProvider:
		return "Provider"
	case usercmd.AuditTargetWebhookRoute:
		return "Webhook route"
	case usercmd.AuditTargetPlugin:
		return "Plugin"
	case usercmd.AuditTargetPluginMarketplace:
		return "Plugin marketplace"
	case usercmd.AuditTargetSkill:
		return "Skill"
	default:
		return "Target"
	}
}

const redactedAuditID = "[redacted]"

func safeAuditID(value string) string {
	if value == "" {
		return ""
	}
	if len(value) != 36 || value[8] != '-' || value[13] != '-' || value[18] != '-' || value[23] != '-' {
		return redactedAuditID
	}
	for index, character := range value {
		if index == 8 || index == 13 || index == 18 || index == 23 {
			continue
		}
		if !isHexCharacter(character) {
			return redactedAuditID
		}
	}
	return value
}

func safeAuditTargetID(target usercmd.AuditTargetType, value string) string {
	if target == usercmd.AuditTargetMemoryFact {
		id, err := strconv.ParseInt(value, 10, 64)
		if err != nil || id <= 0 || strconv.FormatInt(id, 10) != value {
			return redactedAuditID
		}
		return value
	}
	if target != usercmd.AuditTargetAlias {
		return safeAuditID(value)
	}
	if len(value) == 0 || len(value) > 64 || value[0] < 'a' || value[0] > 'z' {
		return redactedAuditID
	}
	for _, character := range value[1:] {
		if character < 'a' || character > 'z' {
			if character < '0' || character > '9' {
				if character != '_' && character != '-' {
					return redactedAuditID
				}
			}
		}
	}
	return value
}

func isHexCharacter(character rune) bool {
	return character >= '0' && character <= '9' ||
		character >= 'a' && character <= 'f' ||
		character >= 'A' && character <= 'F'
}

func (p Page) validate() error {
	if strings.TrimSpace(p.Title) == "" {
		return fmt.Errorf("page title is required")
	}
	if p.Current != "" && !p.Current.Valid() {
		return fmt.Errorf("page location is invalid")
	}
	return nil
}
