package usercmd

import (
	"fmt"
	"strings"
	"time"
)

// PrimaryUsername is the login name assigned to the primary administrator.
const PrimaryUsername = "superuser"

// Role is the system-wide authorization role of a canonical user.
type Role string

const (
	// RoleAdministrator grants Backoffice administration and owner-level bot access when bound.
	RoleAdministrator Role = "administrator"
	// RoleOperator grants ordinary Backoffice access and collaborator-level bot access when bound.
	RoleOperator Role = "operator"
)

// Valid reports whether the role is supported by the canonical user model.
func (r Role) Valid() bool {
	return r == RoleAdministrator || r == RoleOperator
}

// UserStatus determines whether a canonical user may exercise any capability.
type UserStatus string

const (
	// StatusActive allows capabilities appropriate to the user's role and binding.
	StatusActive UserStatus = "active"
	// StatusDisabled denies Backoffice and bot capabilities.
	StatusDisabled UserStatus = "disabled"
)

// Valid reports whether the user status is supported.
func (s UserStatus) Valid() bool {
	return s == StatusActive || s == StatusDisabled
}

// CredentialState is the lifecycle state of a user's local password credential.
type CredentialState string

const (
	// CredentialStateTemporary permits only restricted password-replacement sessions.
	CredentialStateTemporary CredentialState = "temporary"
	// CredentialStateActive permits normal Backoffice authentication.
	CredentialStateActive CredentialState = "active"
	// CredentialStateDisabled denies local authentication.
	CredentialStateDisabled CredentialState = "disabled"
)

// Valid reports whether the credential state is supported.
func (s CredentialState) Valid() bool {
	return s == CredentialStateTemporary || s == CredentialStateActive || s == CredentialStateDisabled
}

// Credential contains safe credential lifecycle metadata. Password hashes are
// stored separately and must never be included in user projections.
type Credential struct {
	State      CredentialState
	MustChange bool
	Version    uint64
}

// CredentialSecret is the storage-only password hash associated with a user.
type CredentialSecret struct {
	UserID       string
	PasswordHash string
}

// Binding identifies a transport principal owned by a user.
type Binding struct {
	IntegrationID     string
	SubjectScope      string
	ID                string
	UserID            string
	ChannelType       string
	Principal         string
	DisplayName       string
	ProviderUsername  string
	ProviderFirstName string
	Provenance        string
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

// User is the secret-free canonical identity shared by Backoffice and bot authorization.
type User struct {
	ID                 string
	DisplayName        string
	Username           string
	NormalizedUsername string
	Status             UserStatus
	Role               Role
	Credential         Credential
	Primary            bool
	Version            uint64
	Binding            *Binding
	Bindings           []Binding
	CreatedAt          time.Time
	UpdatedAt          time.Time
}

// BotCapability is the legacy bot capability derived from canonical user state.
type BotCapability string

const (
	// BotCapabilityNone denies bot access.
	BotCapabilityNone BotCapability = ""
	// BotCapabilityOwner grants owner-level bot access.
	BotCapabilityOwner BotCapability = "owner"
	// BotCapabilityCollaborator grants collaborator-level bot access.
	BotCapabilityCollaborator BotCapability = "collaborator"
)

// BackofficeCapabilities is the server-authoritative navigation and action set.
type BackofficeCapabilities struct {
	Overview         bool
	Account          bool
	ManageMCP        bool
	ManageProviders  bool
	ManageSchedules  bool
	ManageWebhooks   bool
	ManageAliases    bool
	ManagePlugins    bool
	ManageFactMemory bool
	ViewChatArchive  bool
	ManageHooks      bool
	ManageUsers      bool
	ViewAudit        bool
}

// BindingClaim scopes one transport verification to one user and channel.
type BindingClaim struct {
	ID          string
	UserID      string
	ChannelType string
	ExpiresAt   time.Time
	ConsumedAt  time.Time
}

// SessionAssurance distinguishes restricted password-replacement sessions from normal sessions.
type SessionAssurance string

const (
	// SessionAssuranceRestricted permits password replacement, refresh, and logout only.
	SessionAssuranceRestricted SessionAssurance = "restricted"
	// SessionAssuranceNormal permits capabilities derived from the current user.
	SessionAssuranceNormal SessionAssurance = "normal"
)

// Valid reports whether the session assurance is supported.
func (a SessionAssurance) Valid() bool {
	return a == SessionAssuranceRestricted || a == SessionAssuranceNormal
}

// AccessCredential contains only persisted lookup material for the current access token.
type AccessCredential struct {
	Selector       string
	VerifierDigest []byte
	ExpiresAt      time.Time
}

// RefreshTokenState records whether a refresh generation can still be consumed.
type RefreshTokenState string

const (
	// RefreshTokenStateActive identifies the single consumable generation.
	RefreshTokenStateActive RefreshTokenState = "active"
	// RefreshTokenStateUsed retains a consumed generation for replay detection.
	RefreshTokenStateUsed RefreshTokenState = "used"
	// RefreshTokenStateRevoked identifies a generation revoked with its family.
	RefreshTokenStateRevoked RefreshTokenState = "revoked"
)

// Valid reports whether the refresh-token state is supported.
func (s RefreshTokenState) Valid() bool {
	return s == RefreshTokenStateActive || s == RefreshTokenStateUsed || s == RefreshTokenStateRevoked
}

// RefreshToken contains only persisted lookup material for one token generation.
type RefreshToken struct {
	Selector       string
	VerifierDigest []byte
	Generation     uint64
	State          RefreshTokenState
	IssuedAt       time.Time
	UsedAt         time.Time
	ExpiresAt      time.Time
}

// SessionFamily is the durable server-side browser session aggregate.
type SessionFamily struct {
	WebAuthnVerifiedAt time.Time
	MFAFactorID        string
	ID                 string
	UserID             string
	Assurance          SessionAssurance
	CredentialVersion  uint64
	Access             AccessCredential
	CSRFVerifierDigest []byte
	CreatedAt          time.Time
	LastSeenAt         time.Time
	RefreshExpiresAt   time.Time
	RevokedAt          time.Time
	RevocationReason   string
	DeviceLabel        string
	ConnectionPeer     string
	Version            uint64
	RefreshTokens      []RefreshToken
}

// SessionSummary is the secret-free session-family projection shown to users.
type SessionSummary struct {
	ID             string
	Assurance      SessionAssurance
	CreatedAt      time.Time
	LastSeenAt     time.Time
	ExpiresAt      time.Time
	RevokedAt      time.Time
	DeviceLabel    string
	ConnectionPeer string
	Version        uint64
}

// AuditAction is a stable security event action.
type AuditAction string

const (
	// AuditActionUserCreated records canonical user creation.
	AuditActionUserCreated AuditAction = "user.created"
	// AuditActionUserUpdated records a profile mutation that does not change role or status.
	AuditActionUserUpdated AuditAction = "user.updated"
	// AuditActionUserAccessChanged records one mutation that changes both role and status.
	AuditActionUserAccessChanged AuditAction = "user.access.changed"
	// AuditActionUserRoleChanged records a system-role mutation.
	AuditActionUserRoleChanged AuditAction = "user.role.changed"
	// AuditActionUserStatusChanged records a user-status mutation.
	AuditActionUserStatusChanged AuditAction = "user.status.changed"
	// AuditActionCredentialChanged records credential setup, reset, or rotation.
	AuditActionCredentialChanged AuditAction = "user.credential.changed"
	// AuditActionSessionRevoked records browser session-family revocation.
	AuditActionSessionRevoked AuditAction = "session.revoked"
	// AuditActionBindingAttached records verified transport-binding attachment.
	AuditActionBindingAttached AuditAction = "user.binding.attached"
	// AuditActionBindingDetached records transport-binding removal.
	AuditActionBindingDetached AuditAction = "user.binding.detached"
	// AuditActionBindingClaimCreated records creation of a scoped onboarding claim.
	AuditActionBindingClaimCreated AuditAction = "user.binding.claim.created"
	// AuditActionInvitationIssued records creation or replacement of a binding invitation.
	AuditActionInvitationIssued AuditAction = "user.binding.invitation.issued"
	// AuditActionInvitationRevoked records cancellation of a binding invitation.
	AuditActionInvitationRevoked AuditAction = "user.binding.invitation.revoked"
	// AuditActionUserMigrated records canonical creation from legacy authorization state.
	AuditActionUserMigrated AuditAction = "user.migrated"
	// AuditActionLoginSucceeded records creation of a browser session family.
	AuditActionLoginSucceeded AuditAction = "session.login.succeeded"
	// AuditActionPasskeyLoginSucceeded records a sign-in without a password step.
	AuditActionPasskeyLoginSucceeded AuditAction = "session.passkey.login.succeeded"
	// AuditActionRefreshSucceeded records access/refresh pair rotation.
	AuditActionRefreshSucceeded AuditAction = "session.refresh.succeeded"
	// AuditActionRefreshReplay records verified refresh-token reuse and family revocation.
	AuditActionRefreshReplay AuditAction = "session.refresh.replay"
	// AuditActionMFAEnabled records opt-in after verified registration.
	AuditActionMFAEnabled AuditAction = "user.mfa.enabled"
	// AuditActionMFAReplaced records verified factor replacement.
	AuditActionMFAReplaced AuditAction = "user.mfa.replaced"
	// AuditActionMFADisabled records verified opt-out.
	AuditActionMFADisabled AuditAction = "user.mfa.disabled"
	// AuditActionMFARecovered records confirmed offline factor removal.
	AuditActionMFARecovered AuditAction = "user.mfa.recovered"
	// AuditActionMFAVerified records a fresh verified browser factor.
	AuditActionMFAVerified AuditAction = "session.mfa.verified"
	// AuditActionLogout records explicit browser-session logout.
	AuditActionLogout AuditAction = "session.logout"
	// AuditActionMCPDefinitionChanged records a managed connection revision or selection change.
	AuditActionMCPDefinitionChanged AuditAction = "mcp.definition.changed"
	// AuditActionMCPAuthorizationChanged records explicit worker authorization transitions.
	AuditActionMCPAuthorizationChanged AuditAction = "mcp.authorization.changed"
	// AuditActionMCPCredentialsRenewed records a durable background renewal.
	AuditActionMCPCredentialsRenewed AuditAction = "mcp.credentials.renewed"
	// AuditActionScheduleDefinitionChanged records a managed schedule change.
	AuditActionScheduleDefinitionChanged AuditAction = "schedule.definition.changed"
	// AuditActionScheduleRunRequested records an administrator manual run.
	AuditActionScheduleRunRequested AuditAction = "schedule.run.requested"
	// AuditActionPluginInstalled records accepted plugin management.
	AuditActionPluginInstalled AuditAction = "plugin.installed"
	// AuditActionPluginUpgraded records accepted plugin management.
	AuditActionPluginUpgraded AuditAction = "plugin.upgraded"
	// AuditActionPluginEnabled records accepted plugin management.
	AuditActionPluginEnabled AuditAction = "plugin.enabled"
	// AuditActionPluginDisabled records accepted plugin management.
	AuditActionPluginDisabled AuditAction = "plugin.disabled"
	// AuditActionPluginRolledBack records accepted plugin management.
	AuditActionPluginRolledBack AuditAction = "plugin.rolled_back"
	// AuditActionPluginRemoved records accepted plugin management.
	AuditActionPluginRemoved AuditAction = "plugin.removed"
	// AuditActionPackageHookChanged records a change to exact-revision hook authority.
	AuditActionPackageHookChanged AuditAction = "plugin.hook.changed"
	// AuditActionPluginRevisionPurged records a trusted retained-revision purge.
	AuditActionPluginRevisionPurged AuditAction = "plugin.revision.purged"
	// AuditActionPluginMarketplaceAdded records accepted plugin management.
	AuditActionPluginMarketplaceAdded AuditAction = "plugin.marketplace.added"
	// AuditActionPluginMarketplaceRefreshed records accepted plugin management.
	AuditActionPluginMarketplaceRefreshed AuditAction = "plugin.marketplace.refreshed"
	// AuditActionPluginMarketplaceRefreshFailed records accepted failed discovery evidence.
	AuditActionPluginMarketplaceRefreshFailed AuditAction = "plugin.marketplace.refresh_failed"
	// AuditActionPluginOriginAdopted records trusted origin adoption.
	AuditActionPluginOriginAdopted AuditAction = "plugin.origin.adopted"
	// AuditActionPluginMarketplaceRemoved records accepted plugin management.
	AuditActionPluginMarketplaceRemoved AuditAction = "plugin.marketplace.removed"
	// AuditActionSkillChanged records standalone skill metadata acceptance.
	AuditActionSkillChanged AuditAction = "skill.management.changed"
	// AuditActionHookChanged records a managed executable hook change.
	AuditActionHookChanged AuditAction = "hook.definition.changed"
	// AuditActionMemoryFactCreated records an explicit global fact creation.
	AuditActionMemoryFactCreated AuditAction = "memory.fact.created"
	// AuditActionMemoryFactEdited records an explicit global fact edit.
	AuditActionMemoryFactEdited AuditAction = "memory.fact.edited"
	// AuditActionMemoryFactDeleted records an explicit global fact deletion.
	AuditActionMemoryFactDeleted AuditAction = "memory.fact.deleted"
	// AuditActionAliasCreated records a new managed destination mapping.
	AuditActionAliasCreated       AuditAction = "alias.created"
	AuditActionIntegrationChanged AuditAction = "integration.changed"
	// AuditActionAliasRetargeted records a managed destination change.
	AuditActionAliasRetargeted AuditAction = "alias.retargeted"
	// AuditActionAliasDeleted records removal of a managed destination mapping.
	AuditActionAliasDeleted AuditAction = "alias.deleted"
	// AuditActionWebhookRouteChanged records a managed webhook route change.
	AuditActionWebhookRouteChanged AuditAction = "webhook.route.changed"
	// AuditActionWebhookTestRequested records an administrator Test POST admission.
	AuditActionWebhookTestRequested AuditAction = "webhook.test.requested"
	// AuditActionProviderChanged records a managed runtime-provider mutation.
	AuditActionProviderChanged AuditAction = "provider.definition.changed"
	// AuditActionSSHConnectionChanged records a change to an SSH endpoint or its key.
	AuditActionSSHConnectionChanged AuditAction = "ssh.connection.changed"
)

// Valid reports whether the action belongs to the bounded security audit vocabulary.
func (a AuditAction) Valid() bool {
	switch a {
	case AuditActionPackageHookChanged, AuditActionSkillChanged, AuditActionHookChanged, AuditActionPluginRevisionPurged, AuditActionPluginMarketplaceRefreshFailed, AuditActionPluginOriginAdopted, AuditActionPluginInstalled, AuditActionPluginUpgraded, AuditActionPluginEnabled, AuditActionPluginDisabled, AuditActionPluginRolledBack, AuditActionPluginRemoved, AuditActionPluginMarketplaceAdded, AuditActionPluginMarketplaceRefreshed, AuditActionPluginMarketplaceRemoved, AuditActionUserCreated, AuditActionUserUpdated, AuditActionUserAccessChanged,
		AuditActionUserRoleChanged, AuditActionUserStatusChanged, AuditActionCredentialChanged,
		AuditActionSessionRevoked, AuditActionBindingAttached, AuditActionBindingDetached, AuditActionBindingClaimCreated,
		AuditActionUserMigrated, AuditActionLoginSucceeded, AuditActionPasskeyLoginSucceeded, AuditActionRefreshSucceeded, AuditActionProviderChanged, AuditActionSSHConnectionChanged,
		AuditActionRefreshReplay, AuditActionMFAEnabled, AuditActionMFAReplaced, AuditActionMFADisabled, AuditActionMFARecovered, AuditActionMFAVerified, AuditActionLogout, AuditActionInvitationIssued, AuditActionInvitationRevoked, AuditActionMCPDefinitionChanged, AuditActionMCPAuthorizationChanged, AuditActionMCPCredentialsRenewed, AuditActionScheduleDefinitionChanged, AuditActionScheduleRunRequested, AuditActionMemoryFactCreated, AuditActionMemoryFactEdited, AuditActionMemoryFactDeleted, AuditActionIntegrationChanged, AuditActionAliasCreated, AuditActionAliasRetargeted, AuditActionAliasDeleted, AuditActionWebhookRouteChanged, AuditActionWebhookTestRequested:
		return true
	default:
		return false
	}
}

// AuditOutcome is the security event result.
type AuditOutcome string

const (
	// AuditOutcomeSucceeded records a committed security operation.
	AuditOutcomeSucceeded AuditOutcome = "succeeded"
	// AuditOutcomeDenied records a rejected security operation.
	AuditOutcomeDenied AuditOutcome = "denied"
)

// Valid reports whether the audit outcome is supported.
func (o AuditOutcome) Valid() bool {
	return o == AuditOutcomeSucceeded || o == AuditOutcomeDenied
}

// AuditTargetType identifies the kind of object affected by a security event.
type AuditTargetType string

const (
	// AuditTargetPlugin identifies a logical plugin without package/source content.
	AuditTargetPlugin AuditTargetType = "plugin"
	// AuditTargetPluginMarketplace identifies a named source without credentials.
	AuditTargetPluginMarketplace AuditTargetType = "plugin_marketplace"
	// AuditTargetUser identifies a canonical user.
	AuditTargetUser AuditTargetType = "user"
	// AuditTargetSession identifies a browser session family.
	AuditTargetSession AuditTargetType = "session"
	// AuditTargetBinding identifies a transport binding.
	AuditTargetBinding AuditTargetType = "binding"
	// AuditTargetSystem identifies a system-scoped security operation.
	AuditTargetSystem AuditTargetType = "system"
	// AuditTargetMigration identifies a canonical-user migration.
	AuditTargetMigration AuditTargetType = "migration"
	// AuditTargetMCP identifies a worker MCP connection without credential material.
	AuditTargetMCP AuditTargetType = "mcp"
	// AuditTargetSchedule identifies a recurring schedule without content.
	AuditTargetSchedule AuditTargetType = "schedule"
	// AuditTargetSkill identifies a managed standalone skill without source content.
	AuditTargetSkill AuditTargetType = "skill"
	// AuditTargetHook identifies a managed hook without executable content.
	AuditTargetHook AuditTargetType = "agent_hook"
	// AuditTargetMemoryFact identifies one global fact without exposing its body.
	AuditTargetMemoryFact AuditTargetType = "memory_fact"
	// AuditTargetAlias identifies a managed destination name without exposing its address.
	AuditTargetAlias       AuditTargetType = "alias"
	AuditTargetIntegration AuditTargetType = "integration"
	// AuditTargetWebhookRoute identifies a webhook route without its secret or input.
	AuditTargetWebhookRoute AuditTargetType = "webhook_route"
	// AuditTargetProvider identifies a managed runtime provider without protected values.
	AuditTargetProvider AuditTargetType = "provider"
	// AuditTargetSSHConnection identifies the connection by its opaque ID.
	AuditTargetSSHConnection AuditTargetType = "ssh_connection"
)

// Valid reports whether the audit target type is supported.
func (t AuditTargetType) Valid() bool {
	switch t {
	case AuditTargetSkill, AuditTargetHook, AuditTargetPlugin, AuditTargetPluginMarketplace, AuditTargetUser, AuditTargetSession, AuditTargetBinding, AuditTargetSystem, AuditTargetMigration, AuditTargetMCP, AuditTargetSchedule, AuditTargetMemoryFact, AuditTargetIntegration, AuditTargetAlias, AuditTargetWebhookRoute, AuditTargetProvider, AuditTargetSSHConnection:
		return true
	default:
		return false
	}
}

// AuditEvent is a secret-free immutable security event contract.
type AuditEvent struct {
	ID             string
	Action         AuditAction
	Outcome        AuditOutcome
	ActorUserID    string
	ActorSessionID string
	TargetType     AuditTargetType
	TargetID       string
	Reason         string
	RequestID      string
	Source         string
	CorrelationID  string
	OccurredAt     time.Time
}

// ValidateSessionFamily checks storage-neutral browser-session invariants.
func ValidateSessionFamily(f SessionFamily) error {
	if f.WebAuthnVerifiedAt.IsZero() != (f.MFAFactorID == "") || (!f.WebAuthnVerifiedAt.IsZero() && f.WebAuthnVerifiedAt.After(f.LastSeenAt)) {
		return fmt.Errorf("%w: WebAuthn proof and factor must be paired and precede last activity", ErrInvalid)
	}
	if strings.TrimSpace(f.ID) == "" || strings.TrimSpace(f.UserID) == "" || !f.Assurance.Valid() {
		return fmt.Errorf("%w: session identity and assurance are required", ErrInvalid)
	}
	if f.CredentialVersion == 0 || f.Version == 0 {
		return fmt.Errorf("%w: session versions must be positive", ErrInvalid)
	}
	if strings.TrimSpace(f.Access.Selector) == "" || len(f.Access.VerifierDigest) == 0 || f.Access.ExpiresAt.IsZero() {
		return fmt.Errorf("%w: current access credential is incomplete", ErrInvalid)
	}
	if len(f.CSRFVerifierDigest) == 0 || f.CreatedAt.IsZero() || f.LastSeenAt.IsZero() || f.RefreshExpiresAt.IsZero() {
		return fmt.Errorf("%w: session lifecycle data is incomplete", ErrInvalid)
	}
	if !f.Access.ExpiresAt.Before(f.RefreshExpiresAt) {
		return fmt.Errorf("%w: access expiry must precede refresh expiry", ErrInvalid)
	}

	active := 0
	var previousGeneration uint64
	selectors := make(map[string]struct{}, len(f.RefreshTokens))
	for _, token := range f.RefreshTokens {
		if strings.TrimSpace(token.Selector) == "" || len(token.VerifierDigest) == 0 || token.Generation == 0 || !token.State.Valid() {
			return fmt.Errorf("%w: refresh generation is incomplete", ErrInvalid)
		}
		if token.IssuedAt.IsZero() || !token.ExpiresAt.After(token.IssuedAt) {
			return fmt.Errorf("%w: refresh generation lifetime is invalid", ErrInvalid)
		}
		if token.Generation <= previousGeneration {
			return fmt.Errorf("%w: refresh generations must increase", ErrInvalid)
		}
		previousGeneration = token.Generation
		if _, ok := selectors[token.Selector]; ok {
			return fmt.Errorf("%w: refresh selectors must be unique", ErrInvalid)
		}
		selectors[token.Selector] = struct{}{}
		switch token.State {
		case RefreshTokenStateActive:
			if !token.UsedAt.IsZero() || !token.ExpiresAt.Equal(f.RefreshExpiresAt) {
				return fmt.Errorf("%w: active refresh generation must be unused and match family expiry", ErrInvalid)
			}
			active++
		case RefreshTokenStateUsed:
			if token.UsedAt.IsZero() {
				return fmt.Errorf("%w: used refresh generation requires used time", ErrInvalid)
			}
		}
	}
	if f.RevokedAt.IsZero() && active != 1 {
		return fmt.Errorf("%w: active session requires one refresh generation", ErrInvalid)
	}
	if !f.RevokedAt.IsZero() && active != 0 {
		return fmt.Errorf("%w: revoked session cannot retain an active refresh generation", ErrInvalid)
	}
	return nil
}

// ValidateAuditEvent checks the required safe audit envelope fields.
func ValidateAuditEvent(event AuditEvent) error {
	if strings.TrimSpace(event.ID) == "" || !event.Action.Valid() || !event.Outcome.Valid() {
		return fmt.Errorf("%w: audit identity, action, and outcome are required", ErrInvalid)
	}
	if !event.TargetType.Valid() || strings.TrimSpace(event.TargetID) == "" || strings.TrimSpace(event.Source) == "" {
		return fmt.Errorf("%w: audit target and source are required", ErrInvalid)
	}
	if len(event.ID) > 256 || len(event.Action) > 128 || len(event.ActorUserID) > 256 || len(event.ActorSessionID) > 256 ||
		len(event.TargetID) > 256 || len(event.Reason) > 1024 || len(event.RequestID) > 256 ||
		len(event.Source) > 128 || len(event.CorrelationID) > 256 {
		return fmt.Errorf("%w: audit field exceeds its safe bound", ErrInvalid)
	}
	if event.OccurredAt.IsZero() {
		return fmt.Errorf("%w: audit occurrence time is required", ErrInvalid)
	}
	return nil
}
