package backoffice

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"github.com/baldaworks/balda/core/internal/apps/balda/integrationcmd"
	"net/http"
	"slices"
	"strings"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"github.com/baldaworks/balda/core/internal/apps/backoffice/access"
	"github.com/baldaworks/balda/core/internal/apps/backoffice/audit"
	"github.com/baldaworks/balda/core/internal/apps/backoffice/internal/projection"
	"github.com/baldaworks/balda/core/internal/apps/backoffice/security"
	"github.com/baldaworks/balda/core/internal/apps/balda/aliascmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/chatarchivecmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/hookcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/mcpcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/memorycmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/plugincmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/providers"
	"github.com/baldaworks/balda/core/internal/apps/balda/schedulecmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/skillcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/users"
	"github.com/baldaworks/balda/core/internal/apps/balda/webhookcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/webhookroutecmd"
	"github.com/ogen-go/ogen/ogenerrors"
)

type coreApplication struct {
	quickstart     string
	integrations   IntegrationOperations
	accounts       usercmd.ServiceAccountStore
	security       *security.Service
	schedules      SchedulesOperations
	cards          []projection.CapabilityCard
	agent          AgentConfig
	access         *access.Service
	invites        BindingInvitations
	channels       BindingChannels
	providers      ProvidersOperations
	probes         *providers.Probes
	sshConnections SSHConnectionsOperations
	sshChecks      *sshCheckLimit
	inspector      ProviderInspector
	aliases        AliasesOperations
	hooks          HookOperations
	mcp            MCPOperations
	skills         SkillsOperations
	plugins        PluginsOperations
	factMemory     FactMemoryOperations
	chatArchive    ChatArchiveOperations
	auditLog       *audit.Service

	mcpAuthorizations  MCPAuthorizations
	mcpBrowserHandoffs *mcpBrowserHandoffs

	webhooks             WebhooksOperations
	webhookURLPrefix     string
	missingWebhookOrigin bool
}

type authorityKey struct{}

// CoreHandler serves versioned management operations on the shared listener.
func (r *Runtime) CoreHandler() (http.Handler, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	service, err := newSecurityService(r.provider.Users(), r.config.Server)
	if err != nil {
		return nil, err
	}
	webhookOrigin, webhookPrefix := webhookPublicEndpoint(r.config.Server)
	app := &coreApplication{
		probes:         r.probes,
		quickstart:     r.config.Quickstart,
		integrations:   r.integrations,
		sshConnections: r.sshConnections, sshChecks: &r.sshChecks,
		accounts: r.provider.Users(), security: service, schedules: r.schedules,
		cards: ProjectCapabilityCards(r.config.Balda), agent: r.config.Agent,
		access: access.NewService(r.provider.Users()), invites: r.invitations, channels: r.bindingChannels,
		providers: r.providers, inspector: r.inspector, aliases: r.aliases, hooks: r.hooks, mcp: r.mcp, skills: r.skills, plugins: r.plugins, factMemory: r.factMemory, chatArchive: r.chatArchive, auditLog: audit.NewService(r.provider.Users()),
		mcpAuthorizations: r.mcpAuthorizations, mcpBrowserHandoffs: &r.mcpBrowserHandoffs,
		webhooks: r.webhooks, webhookURLPrefix: webhookPrefix, missingWebhookOrigin: webhookOrigin == "",
	}
	server, err := coreapi.NewServer(app, app, coreapi.WithErrorHandler(coreError))
	if err != nil {
		return nil, err
	}
	passkeys := passkeyLoginGuard{origin: r.config.Server.PublicURL}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if len(r.Header.Values("Authorization")) > 1 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/auth/passkey/") && !passkeys.allow(w, r) {
			return
		}
		var limit int64 = 128 << 10
		if (r.Method == http.MethodPost || r.Method == http.MethodPut) && (strings.HasPrefix(r.URL.Path, "/mcp/connections") || r.URL.Path == "/mcp/oauth/attempts") {
			limit = 1 << 20
		}
		if r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/webhooks/") && strings.HasSuffix(r.URL.Path, "/test") {
			// JSON escapes can occupy six bytes for one byte of the raw body.
			limit = 6*webhookcmd.MaxBodyBytes + (4 << 10)
		} else if r.Method == http.MethodPost && r.URL.Path == "/webhooks" || r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/webhooks/") {
			limit = 1 << 20
		}
		if r.Method == http.MethodPost && r.URL.Path == "/memory/facts" || r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/memory/facts/") {
			limit = 6*maxFactBytes + (4 << 10)
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		server.ServeHTTP(w, r)
	}), nil
}

func coreError(_ context.Context, w http.ResponseWriter, _ *http.Request, err error) {
	var sshProblem *sshAPIProblem
	if errors.As(err, &sshProblem) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(sshProblem.status)
		_ = json.NewEncoder(w).Encode(&sshProblem.problem)
		return
	}
	code := ogenerrors.ErrorCode(err)
	var problem integrationcmd.FieldError
	switch {
	case errors.Is(err, providers.ErrProbeExpired):
		code = http.StatusGone
	case errors.Is(err, providers.ErrProbeLimit):
		code = http.StatusTooManyRequests
	case errors.Is(err, providers.ErrInvalid):
		code = http.StatusUnprocessableEntity
	case errors.Is(err, aliascmd.ErrAmbiguous), errors.Is(err, schedulecmd.ErrAmbiguous):
		code, problem.Code, problem.Field = http.StatusUnprocessableEntity, "ambiguous_destination", "integration_id"
	case errors.Is(err, integrationcmd.ErrDuplicate):
		code, problem.Code, problem.Field = http.StatusConflict, "duplicate_account", "credentials"
	case errors.Is(err, integrationcmd.ErrConflict):
		code, problem.Code, problem.Field = http.StatusConflict, "version_conflict", "expected_version"
	case errors.As(err, &problem):
		code = http.StatusUnprocessableEntity
	}
	if problem.Code != "" {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(coreapi.IntegrationProblem{Code: problem.Code, Field: problem.Field})
		return
	}
	switch {
	case errors.Is(err, security.ErrUnauthenticated):
		code = http.StatusUnauthorized
	case errors.Is(err, security.ErrRefreshConcurrent):
		code = http.StatusConflict
	case errors.Is(err, integrationcmd.ErrForbidden), errors.Is(err, security.ErrForbidden), errors.Is(err, usercmd.ErrForbidden), errors.Is(err, aliascmd.ErrForbidden), errors.Is(err, hookcmd.ErrForbidden), errors.Is(err, skillcmd.ErrForbidden), errors.Is(err, memorycmd.ErrForbidden), errors.Is(err, chatarchivecmd.ErrForbidden), errors.Is(err, plugincmd.ErrForbidden), errors.Is(err, webhookroutecmd.ErrForbidden), errors.Is(err, mcpcmd.ErrForbidden), errors.Is(err, schedulecmd.ErrForbidden):
		code = http.StatusForbidden
	case errors.Is(err, aliascmd.ErrInvalid), errors.Is(err, hookcmd.ErrInvalid), errors.Is(err, skillcmd.ErrInvalid), errors.Is(err, memorycmd.ErrInvalid), errors.Is(err, chatarchivecmd.ErrInvalid), errors.Is(err, plugincmd.ErrInvalid), errors.Is(err, webhookroutecmd.ErrInvalid), errors.Is(err, mcpcmd.ErrInvalid), errors.Is(err, schedulecmd.ErrInvalid), errors.Is(err, usercmd.ErrInvalid):
		code = http.StatusBadRequest
	case errors.Is(err, integrationcmd.ErrNotFound), errors.Is(err, aliascmd.ErrNotFound), errors.Is(err, hookcmd.ErrNotFound), errors.Is(err, skillcmd.ErrNotFound), errors.Is(err, memorycmd.ErrNotFound), errors.Is(err, chatarchivecmd.ErrNotFound), errors.Is(err, plugincmd.ErrNotFound), errors.Is(err, webhookroutecmd.ErrNotFound), errors.Is(err, mcpcmd.ErrNotFound), errors.Is(err, mcpcmd.ErrAuthAttempt), errors.Is(err, schedulecmd.ErrNotFound), errors.Is(err, usercmd.ErrNotFound):
		code = http.StatusNotFound
	case errors.Is(err, aliascmd.ErrConflict), errors.Is(err, hookcmd.ErrConflict), errors.Is(err, skillcmd.ErrConflict), errors.Is(err, memorycmd.ErrConflict), errors.Is(err, chatarchivecmd.ErrConflict), errors.Is(err, plugincmd.ErrConflict), errors.Is(err, webhookroutecmd.ErrConflict), errors.Is(err, mcpcmd.ErrConflict), errors.Is(err, schedulecmd.ErrConflict), errors.Is(err, usercmd.ErrConflict):
		code = http.StatusConflict
	case errors.Is(err, memorycmd.ErrDisabled), errors.Is(err, hookcmd.ErrUnsupported), errors.Is(err, mcpcmd.ErrAuthRequired), errors.Is(err, mcpcmd.ErrDisconnected):
		code = http.StatusUnprocessableEntity
	case errors.Is(err, integrationcmd.ErrUnavailable), errors.Is(err, aliascmd.ErrUnavailable), errors.Is(err, hookcmd.ErrUnavailable), errors.Is(err, skillcmd.ErrUnavailable), errors.Is(err, memorycmd.ErrUnavailable), errors.Is(err, chatarchivecmd.ErrUnavailable), errors.Is(err, plugincmd.ErrUnavailable), errors.Is(err, plugincmd.ErrRecoveryPending), errors.Is(err, webhookroutecmd.ErrUnavailable), errors.Is(err, mcpcmd.ErrUnavailable), errors.Is(err, mcpcmd.ErrCredentials), errors.Is(err, schedulecmd.ErrUnavailable):
		code = http.StatusServiceUnavailable
	}
	if code == http.StatusUnauthorized {
		w.Header().Set("WWW-Authenticate", "Bearer")
	}
	w.WriteHeader(code)
}

func (a *coreApplication) HandleBearer(ctx context.Context, operation coreapi.OperationName, b coreapi.Bearer) (context.Context, error) {
	if a.quickstart == "simple" {
		switch operation {
		case coreapi.CreateWebhookOperation, coreapi.UpdateWebhookOperation, coreapi.SelectWebhookOperation,
			coreapi.TestWebhookOperation, coreapi.RotateWebhookOperation:
			return nil, security.ErrForbidden
		}
	}
	if isServiceToken(b.Token) {
		p, err := authenticateService(ctx, a.accounts, b.Token)
		if err != nil {
			return nil, err
		}
		return authorizeCore(ctx, operation, "", p)
	}
	p, err := a.security.ValidateAccess(ctx, b.Token)
	if err != nil {
		if errors.Is(err, security.ErrUnauthenticated) || errors.Is(err, security.ErrForbidden) {
			return nil, err
		}
		return nil, schedulecmd.ErrUnavailable
	}
	return authorizeCore(ctx, operation, b.Token, p)
}

func authorizeCore(ctx context.Context, operation coreapi.OperationName, token string, p security.Principal) (context.Context, error) {
	switch operation {
	case coreapi.LogoutSessionOperation, coreapi.ReplaceAccountPasswordOperation,
		coreapi.GetAccountOperation, coreapi.RevokeAccountSessionOperation, coreapi.StartAccountPasskeyOperation,
		coreapi.FinishAccountPasskeyOperation, coreapi.DisableAccountPasskeyOperation:
		if p.ServiceAccountDigest != "" {
			return nil, security.ErrForbidden
		}
	}
	switch operation {
	case coreapi.LogoutSessionOperation:
		return context.WithValue(ctx, logoutTokenKey{}, token), nil
	case coreapi.ReplaceAccountPasswordOperation:
		return context.WithValue(ctx, accountAuthorityKey{}, accountAuthority{Token: token, Principal: p}), nil
	}
	if p.Assurance != usercmd.SessionAssuranceNormal {
		return nil, security.ErrForbidden
	}
	switch operation {
	case coreapi.GetViewerOperation, coreapi.GetOverviewOperation, coreapi.GetAgentOperation:
		return context.WithValue(ctx, workspacePrincipalKey{}, p), nil
	case coreapi.GetAccountOperation, coreapi.RevokeAccountSessionOperation, coreapi.StartAccountPasskeyOperation,
		coreapi.FinishAccountPasskeyOperation, coreapi.DisableAccountPasskeyOperation:
		return context.WithValue(ctx, accountAuthorityKey{}, accountAuthority{Token: token, Principal: p}), nil
	}
	if p.User.Role != usercmd.RoleAdministrator {
		return nil, security.ErrForbidden
	}
	switch operation {
	case coreapi.GetTransportCapabilitiesOperation:
		return context.WithValue(ctx, workspacePrincipalKey{}, p), nil
	case coreapi.ListIntegrationsOperation, coreapi.GetIntegrationOperation, coreapi.CheckIntegrationOperation, coreapi.CreateIntegrationOperation,
		coreapi.UpdateIntegrationOperation, coreapi.SetIntegrationEnabledOperation, coreapi.RetryIntegrationOperation, coreapi.DeleteIntegrationOperation:
		return context.WithValue(ctx, integrationPrincipalKey{}, p), nil
	case coreapi.ListAuditEventsOperation:
		return context.WithValue(ctx, auditPrincipalKey{}, p), nil
	case coreapi.ListChatSessionsOperation, coreapi.GetChatTranscriptOperation:
		return context.WithValue(ctx, archivePrincipalKey{}, p), nil
	case coreapi.ListMemoryFactsOperation, coreapi.GetMemoryFactOperation, coreapi.CreateMemoryFactOperation, coreapi.EditMemoryFactOperation, coreapi.DeleteMemoryFactOperation:
		return context.WithValue(ctx, memoryPrincipalKey{}, p), nil
	case coreapi.ListInstalledPluginsOperation, coreapi.GetInstalledPluginOperation, coreapi.ReviewPluginOperation, coreapi.ApplyPluginActionOperation,
		coreapi.ListPluginMarketplacesOperation, coreapi.GetPluginMarketplaceOperation, coreapi.CreatePluginMarketplaceOperation,
		coreapi.RefreshPluginMarketplaceOperation, coreapi.RemovePluginMarketplaceOperation:
		return context.WithValue(ctx, pluginsPrincipalKey{}, p), nil
	case coreapi.ListSkillsOperation, coreapi.GetManagedSkillOperation, coreapi.GetSkillContributionOperation,
		coreapi.ReviewSkillOperation, coreapi.AcceptSkillOperation, coreapi.ChangeSkillOperation,
		coreapi.RefreshSkillsOperation, coreapi.RetrySkillPublicationOperation:
		return context.WithValue(ctx, skillPrincipalKey{}, p), nil
	case coreapi.ListWebhooksOperation, coreapi.GetWebhookOperation, coreapi.CreateWebhookOperation, coreapi.UpdateWebhookOperation,
		coreapi.SelectWebhookOperation, coreapi.DeleteWebhookOperation, coreapi.RotateWebhookOperation, coreapi.TestWebhookOperation,
		coreapi.ListWebhookHistoryOperation, coreapi.GetWebhookHistoryOperation:
		return context.WithValue(ctx, webhookPrincipalKey{}, p), nil
	case coreapi.ListMCPConnectionsOperation, coreapi.GetMCPConnectionOperation, coreapi.CreateMCPConnectionOperation,
		coreapi.UpdateMCPConnectionOperation, coreapi.SelectMCPConnectionOperation, coreapi.DeleteMCPConnectionOperation,
		coreapi.DiagnoseMCPConnectionOperation, coreapi.BeginMCPAuthorizationOperation, coreapi.CancelMCPAuthorizationOperation,
		coreapi.GetMCPDeviceAuthorizationOperation, coreapi.DisconnectMCPAuthorizationOperation, coreapi.RetryMCPAuthorizationOperation:
		return context.WithValue(ctx, mcpPrincipalKey{}, mcpPrincipal{Principal: p, AccessToken: token}), nil
	case coreapi.ListHooksOperation, coreapi.GetHookOperation, coreapi.CreateHookOperation,
		coreapi.UpdateHookOperation, coreapi.DeleteHookOperation:
		return context.WithValue(ctx, hookPrincipalKey{}, p), nil
	case coreapi.ListAliasesOperation, coreapi.GetAliasOperation, coreapi.CreateAliasOperation,
		coreapi.RetargetAliasOperation, coreapi.DeleteAliasOperation:
		return context.WithValue(ctx, aliasPrincipalKey{}, p), nil
	case coreapi.ListJobProvidersOperation:
		return context.WithValue(ctx, providerPrincipalKey{}, p), nil
	case coreapi.ListSSHConnectionsOperation, coreapi.GetSSHConnectionOperation, coreapi.CreateSSHConnectionOperation,
		coreapi.UpdateSSHConnectionOperation, coreapi.DeleteSSHConnectionOperation, coreapi.CheckSSHConnectionOperation,
		coreapi.OpenProviderProbeOperation, coreapi.ChangeProviderProbeOperation, coreapi.ReadProviderProbeOperation, coreapi.CloseProviderProbeOperation,
		coreapi.DiscoverProviderModelsOperation, coreapi.ListProvidersOperation, coreapi.GetProviderOperation, coreapi.CreateProviderOperation,
		coreapi.SetDefaultProviderOperation, coreapi.UpdateProviderOperation, coreapi.SelectProviderOperation, coreapi.DeleteProviderOperation:
		if !users.BackofficeCapabilities(p.User).ManageProviders {
			return nil, security.ErrForbidden
		}
		return context.WithValue(ctx, providerPrincipalKey{}, p), nil
	case coreapi.ListAccessUsersOperation, coreapi.CreateAccessUserOperation, coreapi.GetAccessUserOperation,
		coreapi.UpdateAccessUserOperation, coreapi.ResetAccessCredentialOperation, coreapi.RemoveAccessBindingOperation,
		coreapi.RevokeAccessSessionOperation, coreapi.IssueAccessInvitationOperation, coreapi.CancelAccessInvitationOperation,
		coreapi.RefreshAccessBindingChannelOperation:
		return context.WithValue(ctx, accessActorKey{}, accessActor(p)), nil
	}
	return context.WithValue(ctx, authorityKey{}, scheduleAuthority(p)), nil
}

func projectSchedule(item schedulecmd.Item) coreapi.Schedule {
	state := coreapi.ScheduleStateDisabled
	if item.Enabled {
		state = coreapi.ScheduleStateActive
	}
	result := coreapi.Schedule{IntegrationID: integrationString(item.Definition.IntegrationID), ID: item.Definition.ID, Cron: item.Definition.Cron, State: state}
	if item.Deleted {
		result.Archived.SetTo(true)
	}
	if item.Source != "" {
		result.Source.SetTo(item.Source)
	}
	if !item.NextRunAt.IsZero() {
		result.NextRunAt.SetTo(item.NextRunAt)
	}
	if !item.LastRunAt.IsZero() {
		result.LastRunAt.SetTo(item.LastRunAt)
	}
	return result
}

func (a *coreApplication) GetSchedule(ctx context.Context, params coreapi.GetScheduleParams) (coreapi.GetScheduleRes, error) {
	authority, ok := ctx.Value(authorityKey{}).(schedulecmd.Authority)
	if !ok {
		return &coreapi.GetScheduleUnauthorized{}, nil
	}
	if a.schedules == nil {
		return &coreapi.GetScheduleServiceUnavailable{}, nil
	}
	item, err := a.schedules.Get(ctx, params.ID, authority)
	switch {
	case errors.Is(err, schedulecmd.ErrForbidden):
		return &coreapi.GetScheduleForbidden{}, nil
	case errors.Is(err, schedulecmd.ErrNotFound):
		return &coreapi.GetScheduleNotFound{}, nil
	case err != nil:
		return &coreapi.GetScheduleServiceUnavailable{}, nil
	case item.Deleted && !params.IncludeDeleted.Or(false):
		return &coreapi.GetScheduleNotFound{}, nil
	}
	result := projectScheduleDetail(item)
	return &result, nil
}

func (a *coreApplication) ListSchedules(ctx context.Context, params coreapi.ListSchedulesParams) (coreapi.ListSchedulesRes, error) {
	authority, ok := ctx.Value(authorityKey{}).(schedulecmd.Authority)
	if !ok {
		return &coreapi.ListSchedulesUnauthorized{}, nil
	}
	if a.schedules == nil {
		return &coreapi.ListSchedulesServiceUnavailable{}, nil
	}
	filter := schedulecmd.InventoryFilter(params.Lifecycle.Or(coreapi.ListSchedulesLifecycleActive))
	items, err := a.schedules.InventoryByFilter(ctx, authority, filter)
	if errors.Is(err, schedulecmd.ErrForbidden) {
		return &coreapi.ListSchedulesForbidden{}, nil
	}
	if err != nil {
		return &coreapi.ListSchedulesServiceUnavailable{}, nil
	}
	state := params.State.Or(coreapi.ListSchedulesStateAll)
	rows := make([]coreapi.Schedule, 0, len(items))
	for _, item := range items {
		row := projectSchedule(item)
		if state == coreapi.ListSchedulesStateAll || string(row.State) == string(state) {
			if reportTo := cmp.Or(item.Definition.Alias, item.Definition.Locator); reportTo != "" {
				row.ReportTo.SetTo(reportTo)
			}
			rows = append(rows, row)
		}
	}
	slices.SortFunc(rows, func(a, b coreapi.Schedule) int { return strings.Compare(a.ID, b.ID) })
	if params.Sort.Or(coreapi.ListSchedulesSortAsc) == coreapi.ListSchedulesSortDesc {
		slices.Reverse(rows)
	}
	page, size := params.Page.Or(1), params.PerPage.Or(10)
	total := len(rows)
	start := total
	if page-1 <= total/size {
		start = (page - 1) * size
	}
	return &coreapi.ListSchedulesOK{Items: rows[start : start+min(size, total-start)], Total: total}, nil
}
