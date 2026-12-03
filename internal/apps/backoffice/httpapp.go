package backoffice

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/baldaworks/balda/internal/apps/backoffice/access"
	"github.com/baldaworks/balda/internal/apps/backoffice/audit"
	"github.com/baldaworks/balda/internal/apps/backoffice/internal/webui"
	"github.com/baldaworks/balda/internal/apps/backoffice/security"
	"github.com/baldaworks/balda/internal/apps/balda/mcpcmd"
	"github.com/baldaworks/balda/internal/apps/balda/usercmd"
	"github.com/baldaworks/balda/internal/apps/balda/users"
	"github.com/baldaworks/balda/internal/apps/balda/webhookroutecmd"
)

const checkedFormValue = "yes"
const sessionPageSize = 20
const changedAdministratorAuthorityMessage = "Your administrator authority changed. Sign in again."

type httpApp struct {
	renderer          *webui.Renderer
	browser           *security.Browser
	security          *security.Service
	access            *access.Service
	auditLog          *audit.Service
	cards             []webui.CapabilityCard
	agent             webui.AgentView
	bindingChoices    []string
	invitations       BindingInvitations
	bindingChannels   BindingChannels
	mcp               MCPOperations
	providers         ProvidersOperations
	schedules         SchedulesOperations
	webhooks          WebhooksOperations
	aliases           AliasesOperations
	factMemory        FactMemoryOperations
	chatArchive       ChatArchiveOperations
	hooks             HookOperations
	plugins           PluginsOperations
	skills            SkillsOperations
	mcpAuthorizations MCPAuthorizations
	qa                bool
	basePath          string
	publicOrigin      string
	webhookURLPrefix  string

	mcpBrowserHandoffs *mcpBrowserHandoffs
}

func newHTTPApp(store usercmd.Store, config ResolvedConfig) (*httpApp, error) {
	renderer, err := webui.NewRenderer(config.Server.BasePath)
	if err != nil {
		return nil, err
	}
	service, err := newSecurityService(store, config.Server)
	if err != nil {
		return nil, err
	}
	bindingChoices := configuredBindingChannels(config.Balda)
	webhookOrigin, webhookPrefix := webhookPublicEndpoint(config.Server)
	app := &httpApp{renderer: renderer, security: service, access: access.NewService(store), auditLog: audit.NewService(store), cards: ProjectCapabilityCards(config.Balda), agent: webui.AgentView{
		ProviderID: config.Agent.ProviderID, ProviderType: config.Agent.ProviderType, Profile: config.Agent.Profile,
		Model: config.Agent.Model, ReasoningEffort: config.Agent.ReasoningEffort, GlobalInstruction: config.Agent.GlobalInstruction,
	}, bindingChoices: bindingChoices, qa: config.Server.QAUI, basePath: config.Server.BasePath, publicOrigin: webhookOrigin,
		webhookURLPrefix: webhookPrefix}
	browser, err := security.NewBrowser(service, security.HTTPConfig{
		TrustedOrigin: config.Server.PublicURL, SecureCookies: config.Server.SecureCookies, BasePath: config.Server.BasePath,
		ErrorHandler:      app.renderSecurityError,
		CeremonyResponder: app.renderMFACeremony,
		MutationResponder: func(w http.ResponseWriter, r *http.Request, location string) error {
			return webui.RespondMutationAt(w, r, webui.Location(strings.TrimPrefix(location, config.Server.BasePath)), config.Server.BasePath)
		},
	})
	if err != nil {
		return nil, err
	}
	app.browser = browser
	return app, nil
}

func webhookPublicEndpoint(config ResolvedServerConfig) (string, string) {
	basePath := config.BasePath
	if config.WebhookURLBasePath != nil {
		basePath = *config.WebhookURLBasePath
	}
	origin := config.PublicURL
	if config.WebhookPublicOrigin != nil {
		origin = *config.WebhookPublicOrigin
	}
	return origin, origin + webhookroutecmd.CanonicalPath(basePath, "")
}

func (a *httpApp) handler() (http.Handler, error) {
	assets, err := webui.Assets()
	if err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	mux.Handle("GET "+a.path("/assets/"), http.StripPrefix(a.basePath, assets))
	mux.Handle("GET "+a.path("/healthz"), http.StripPrefix(a.basePath, healthHandler()))
	mux.HandleFunc("GET "+a.path("/"), func(w http.ResponseWriter, r *http.Request) {
		if a.basePath != "" && r.URL.Path != a.path("/") {
			http.NotFound(w, r)
			return
		}
		http.Redirect(w, r, a.path(string(webui.LocationOverview)), http.StatusSeeOther)
	})
	mux.HandleFunc("GET "+a.path("/login"), a.loginPage)
	mux.HandleFunc("POST "+a.path("/login"), a.browser.Login)
	mux.HandleFunc("POST "+a.path("/auth/webauthn/finish"), a.browser.FinishLogin)
	mux.HandleFunc("POST "+a.path("/account/2fa/enable/start"), a.browser.BeginEnable)
	mux.HandleFunc("POST "+a.path("/account/2fa/enable/finish"), a.browser.FinishEnable)
	mux.HandleFunc("POST "+a.path("/account/2fa/replace/start"), a.browser.BeginReplace)
	mux.HandleFunc("POST "+a.path("/account/2fa/replace/finish"), a.browser.FinishReplace)
	mux.HandleFunc("POST "+a.path("/account/2fa/disable"), a.browser.Disable)
	mux.HandleFunc("GET "+a.path(security.RefreshPath), a.refreshPage)
	mux.HandleFunc("POST "+a.path(security.RefreshPath), a.browser.Refresh)
	mux.HandleFunc("POST "+a.path("/logout"), a.browser.Logout)
	mux.Handle("GET "+a.path("/account/password"), a.browser.Authenticate(http.HandlerFunc(a.passwordPage)))
	mux.HandleFunc("POST "+a.path("/account/password"), a.browser.ReplacePassword)
	mux.Handle("GET "+a.path("/overview"), a.browser.Authenticate(a.browser.RequireNormal(http.HandlerFunc(a.overview))))
	mux.Handle("GET "+a.path("/agent"), a.browser.Authenticate(a.browser.RequireNormal(http.HandlerFunc(a.agentPage))))
	mux.Handle("GET "+a.path("/account"), a.browser.Authenticate(a.browser.RequireNormal(http.HandlerFunc(a.account))))
	mux.HandleFunc("POST "+a.path("/account/sessions/{session_id}/revoke"), a.browser.RevokeSession)
	for _, route := range []string{"/mcp", "/mcp/new", "/mcp/connections/{connection_id}"} {
		mux.Handle("GET "+a.path(route), a.browser.Authenticate(a.browser.RequireAdministrator(http.HandlerFunc(a.mcpPage))))
	}
	mux.HandleFunc("POST "+a.path("/mcp/connections"), a.mcpCreate)
	mux.HandleFunc("POST "+a.path("/mcp/connections/{connection_id}"), a.mcpUpdate)
	mux.HandleFunc("POST "+a.path("/mcp/connections/{connection_id}/selection"), a.mcpSelection)
	mux.HandleFunc("POST "+a.path("/mcp/connections/{connection_id}/delete"), a.mcpDelete)
	mux.HandleFunc("POST "+a.path("/mcp/connections/{connection_id}/diagnostic"), a.mcpDiagnostic)
	for _, route := range []string{"/providers", "/providers/{provider_id}"} {
		mux.Handle("GET "+a.path(route), a.browser.Authenticate(a.browser.RequireAdministrator(http.HandlerFunc(a.providersPage))))
	}
	mux.HandleFunc("POST "+a.path("/providers"), a.providerCreate)
	mux.HandleFunc("POST "+a.path("/providers/{provider_id}"), a.providerUpdate)
	mux.HandleFunc("POST "+a.path("/providers/{provider_id}/selection"), a.providerSelection)
	mux.HandleFunc("POST "+a.path("/providers/{provider_id}/delete"), a.providerDelete)
	for _, route := range []string{"/schedules", "/schedules/{schedule_id}"} {
		mux.Handle("GET "+a.path(route), a.browser.Authenticate(a.browser.RequireAdministrator(http.HandlerFunc(a.schedulesPage))))
	}
	mux.HandleFunc("POST "+a.path("/schedules"), a.scheduleCreate)
	mux.HandleFunc("POST "+a.path("/schedules/{schedule_id}"), a.scheduleUpdate)
	mux.HandleFunc("POST "+a.path("/schedules/{schedule_id}/selection"), a.scheduleSelection)
	mux.HandleFunc("POST "+a.path("/schedules/{schedule_id}/delete"), a.scheduleDelete)
	mux.HandleFunc("POST "+a.path("/schedules/{schedule_id}/runs"), a.scheduleRunNow)
	for _, route := range []string{"/webhooks", "/webhooks/{webhook_name}"} {
		mux.Handle("GET "+a.path(route), a.browser.Authenticate(a.browser.RequireAdministrator(http.HandlerFunc(a.webhooksPage))))
	}
	mux.HandleFunc("POST "+a.path("/webhooks"), a.webhookCreate)
	mux.HandleFunc("POST "+a.path("/webhooks/{webhook_name}"), a.webhookUpdate)
	mux.HandleFunc("POST "+a.path("/webhooks/{webhook_name}/selection"), a.webhookSelection)
	mux.HandleFunc("POST "+a.path("/webhooks/{webhook_name}/delete"), a.webhookDelete)
	mux.HandleFunc("POST "+a.path("/webhooks/{webhook_name}/rotate"), a.webhookRotate)
	mux.HandleFunc("POST "+a.path("/webhooks/{webhook_name}/test"), a.webhookTestPost)
	for _, route := range []string{"/aliases", "/aliases/{alias_name}"} {
		mux.Handle("GET "+a.path(route), a.browser.Authenticate(a.browser.RequireAdministrator(http.HandlerFunc(a.aliasesPage))))
	}
	mux.HandleFunc("POST "+a.path("/aliases"), a.aliasCreate)
	mux.HandleFunc("POST "+a.path("/aliases/{alias_name}"), a.aliasRetarget)
	mux.HandleFunc("POST "+a.path("/aliases/{alias_name}/delete"), a.aliasDelete)
	for _, route := range []string{"/hooks", "/hooks/{hook_name}"} {
		mux.Handle("GET "+a.path(route), a.browser.Authenticate(a.browser.RequireAdministrator(http.HandlerFunc(a.hooksPage))))
	}
	mux.HandleFunc("POST "+a.path("/hooks"), a.hookMutation)
	mux.HandleFunc("POST "+a.path("/hooks/{hook_name}"), a.hookMutation)
	mux.HandleFunc("POST "+a.path("/hooks/{hook_name}/delete"), a.hookDelete)
	for _, route := range []string{"/memory", "/memory/{fact_id}"} {
		mux.Handle("GET "+a.path(route), a.browser.Authenticate(a.browser.RequireAdministrator(http.HandlerFunc(a.factMemoryPage))))
	}
	mux.HandleFunc("POST "+a.path("/memory"), a.factMemoryMutation)
	mux.HandleFunc("POST "+a.path("/memory/{fact_id}"), a.factMemoryMutation)
	mux.HandleFunc("POST "+a.path("/memory/{fact_id}/delete"), a.factMemoryDelete)
	for _, route := range []string{pluginInstallPath, pluginInstalledPath + "/upgrade"} {
		mux.Handle("GET "+a.path(route), a.browser.Authenticate(a.browser.RequireAdministrator(http.HandlerFunc(a.pluginReviewPage))))
	}
	mux.Handle("GET "+a.path(pluginInstalledPath), a.browser.Authenticate(a.browser.RequireAdministrator(http.HandlerFunc(a.pluginDetailPage))))
	mux.HandleFunc("POST "+a.path(pluginInstallPath), a.pluginLifecycleMutation)
	mux.HandleFunc("POST "+a.path(pluginInstalledPath+"/{plugin_operation}"), a.pluginLifecycleMutation)
	for _, route := range []string{"/chat-sessions", "/chat-sessions/{archive_id}"} {
		mux.Handle("GET "+a.path(route), a.browser.Authenticate(a.browser.RequireAdministrator(http.HandlerFunc(a.chatArchivePage))))
	}
	a.registerSkills(mux)
	mux.Handle("GET "+a.path("/plugins"), a.browser.Authenticate(a.browser.RequireAdministrator(http.HandlerFunc(a.pluginsPage))))
	for _, route := range []string{pluginMarketplacesPath, pluginMarketplaceNewPath, pluginMarketplaceDefinitionsPath + "{marketplace_name}"} {
		mux.Handle("GET "+a.path(route), a.browser.Authenticate(a.browser.RequireAdministrator(http.HandlerFunc(a.pluginMarketplacesPage))))
	}
	mux.HandleFunc("POST "+a.path(pluginMarketplacesPath), a.pluginMarketplaceCreate)
	mux.HandleFunc("POST "+a.path(pluginMarketplaceDefinitionsPath+"{marketplace_name}/refresh"), a.pluginMarketplaceRefresh)
	mux.HandleFunc("POST "+a.path(pluginMarketplaceDefinitionsPath+"{marketplace_name}/remove"), a.pluginMarketplaceRemove)
	a.mcpAuthorizationRoutes(mux)
	mux.Handle("GET "+a.path("/audit"), a.browser.Authenticate(a.browser.RequireAdministrator(http.HandlerFunc(a.audit))))
	mux.Handle("GET "+a.path("/access"), a.browser.Authenticate(a.browser.RequireAdministrator(http.HandlerFunc(a.accessList))))
	mux.Handle("GET "+a.path("/access/new"), a.browser.Authenticate(a.browser.RequireAdministrator(http.HandlerFunc(a.accessCreatePage))))
	mux.Handle("GET "+a.path("/access/users/{user_id}"), a.browser.Authenticate(a.browser.RequireAdministrator(http.HandlerFunc(a.accessDetail))))
	mux.HandleFunc("POST "+a.path("/access/users"), a.accessCreate)
	mux.HandleFunc("POST "+a.path("/access/users/{user_id}"), a.accessUpdate)
	for _, channel := range a.bindingChoices {
		route := "/access/users/{user_id}/invitations/" + channel
		mux.HandleFunc("POST "+a.path(route), func(w http.ResponseWriter, r *http.Request) { a.issueBindingInvitation(w, r, channel) })
		mux.HandleFunc("POST "+a.path(route+"/cancel"), func(w http.ResponseWriter, r *http.Request) { a.cancelBindingInvitation(w, r, channel) })
		mux.HandleFunc("POST "+a.path(route+"/identity"), func(w http.ResponseWriter, r *http.Request) { a.refreshBindingIdentity(w, r, channel) })
		mux.Handle("GET "+a.path(route), a.browser.Authenticate(a.browser.RequireAdministrator(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, a.path("/access/users/"+url.PathEscape(r.PathValue("user_id"))), http.StatusSeeOther)
		}))))
	}
	mux.HandleFunc("POST "+a.path("/access/users/{user_id}/bindings/{binding_id}/delete"), a.accessBindingDelete)
	mux.HandleFunc("POST "+a.path("/access/users/{user_id}/credential"), a.accessCredentialReset)
	mux.HandleFunc("POST "+a.path("/access/users/{user_id}/sessions/{session_id}/revoke"), a.accessSessionRevoke)
	qaHandler, err := QAHandler(a.basePath)
	if err != nil {
		return nil, err
	}
	mux.HandleFunc("GET "+a.path("/qa/ui/"), func(w http.ResponseWriter, r *http.Request) {
		if !a.qa {
			http.NotFound(w, r)
			return
		}
		qaHandler.ServeHTTP(w, r)
	})
	return securityHeaders(a.mcpCallbackHandler(mux), a.basePath), nil
}

func (a *httpApp) path(route string) string { return a.basePath + route }

func (a *httpApp) loginPage(w http.ResponseWriter, r *http.Request) {
	csrf, err := a.browser.EnsureCSRF(w, r)
	if err != nil {
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	a.render(w, r, http.StatusOK, webui.TemplateLogin, webui.Page{Title: "Sign in · Balda", Current: webui.LocationLogin, CSRFToken: csrf})
}

func (a *httpApp) refreshPage(w http.ResponseWriter, r *http.Request) {
	csrf, err := a.browser.EnsureCSRF(w, r)
	if err != nil {
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	returnTo := a.browser.SafeReturnPath(r.URL.Query().Get("return_to"), a.path(string(webui.LocationOverview)))
	a.render(w, r, http.StatusOK, webui.TemplateRefresh, webui.Page{Title: "Restore session · Balda", CSRFToken: csrf, ReturnTo: returnTo, AutoRefresh: true})
}

func (a *httpApp) passwordPage(w http.ResponseWriter, r *http.Request) {
	a.render(w, r, http.StatusOK, webui.TemplatePassword, webui.Page{
		Title: "Change password · Balda", Current: webui.LocationAccount, CSRFToken: a.browser.CSRFToken(r),
	})
}

func (a *httpApp) overview(w http.ResponseWriter, r *http.Request) {
	principal, ok := security.PrincipalFromContext(r.Context())
	if !ok {
		a.renderSecurityError(w, r, http.StatusUnauthorized)
		return
	}
	capabilities := users.BackofficeCapabilities(principal.User)
	a.render(w, r, http.StatusOK, webui.TemplateOverview, webui.Page{
		Title: "Overview · Balda", Current: webui.LocationOverview,
		Navigation: webui.Navigation(capabilities, webui.LocationOverview), Capabilities: a.cards,
	})
}

func (a *httpApp) agentPage(w http.ResponseWriter, r *http.Request) {
	principal, ok := security.PrincipalFromContext(r.Context())
	if !ok {
		a.renderSecurityError(w, r, http.StatusUnauthorized)
		return
	}
	capabilities := users.BackofficeCapabilities(principal.User)
	a.render(w, r, http.StatusOK, webui.TemplateAgent, webui.Page{
		Title: "Agent · Balda", Current: webui.LocationAgent,
		Navigation: webui.Navigation(capabilities, webui.LocationAgent), Agent: &a.agent,
	})
}

func (a *httpApp) account(w http.ResponseWriter, r *http.Request) {
	principal, ok := security.PrincipalFromContext(r.Context())
	if !ok {
		a.browser.WriteError(w, r, security.ErrUnauthenticated)
		return
	}
	accessCookie, err := r.Cookie(security.AccessCookieName)
	if err != nil || accessCookie.Value == "" {
		a.browser.WriteError(w, r, security.ErrUnauthenticated)
		return
	}
	sessionPage, err := a.security.ListSessions(r.Context(), accessCookie.Value, "", usercmd.PageRequest{
		Limit: sessionPageSize, AfterID: r.URL.Query().Get("after_session"),
	})
	if err != nil {
		a.browser.WriteError(w, r, err)
		return
	}
	sessions := make([]webui.SessionView, 0, len(sessionPage.Sessions))
	for _, session := range sessionPage.Sessions {
		sessions = append(sessions, webui.ProjectSession(session, principal.FamilyID, time.Now().UTC()))
	}
	nextURL := ""
	if sessionPage.NextAfterID != "" {
		nextURL = "/account?after_session=" + url.QueryEscape(sessionPage.NextAfterID)
	}
	var mfa *webui.MFAView
	if principal.User.Role == usercmd.RoleAdministrator {
		status, err := a.security.MFAStatus(r.Context(), accessCookie.Value)
		if err != nil {
			a.browser.WriteError(w, r, err)
			return
		}
		mfa = &webui.MFAView{Enabled: status.Enabled, Available: status.Available, CreatedAt: status.CreatedAt, LastUsedAt: status.LastUsedAt}
	}
	view := webui.ProjectUser(principal.User)
	capabilities := users.BackofficeCapabilities(principal.User)
	a.render(w, r, http.StatusOK, webui.TemplateAccount, webui.Page{
		Title: "Account · Balda", Current: webui.LocationAccount,
		Navigation: webui.Navigation(capabilities, webui.LocationAccount),
		User:       &view, MFA: mfa, Sessions: sessions, CSRFToken: a.browser.CSRFToken(r),
		SessionActionPrefix: "/account/sessions", SessionNextURL: nextURL,
	})
}

func (a *httpApp) audit(w http.ResponseWriter, r *http.Request) {
	principal, ok := security.PrincipalFromContext(r.Context())
	if !ok {
		a.browser.WriteError(w, r, security.ErrUnauthenticated)
		return
	}
	request := audit.Request{
		AfterID: r.URL.Query().Get("after"),
		Action:  usercmd.AuditAction(r.URL.Query().Get("action")), Outcome: usercmd.AuditOutcome(r.URL.Query().Get("outcome")),
		TargetType: usercmd.AuditTargetType(r.URL.Query().Get("target")), ActorUserID: r.URL.Query().Get("actor"),
	}
	fromText := strings.TrimSpace(r.URL.Query().Get("from"))
	toText := strings.TrimSpace(r.URL.Query().Get("to"))
	limit := 0
	if rawLimit := strings.TrimSpace(r.URL.Query().Get("limit")); rawLimit != "" {
		parsed, err := strconv.Atoi(rawLimit)
		if err != nil {
			a.renderAuditError(w, r, principal.User, request, fromText, toText, usercmd.ErrInvalid)
			return
		}
		limit = parsed
	}
	var from, before time.Time
	if fromText != "" {
		parsed, parseErr := time.Parse("2006-01-02", fromText)
		if parseErr != nil {
			a.renderAuditError(w, r, principal.User, request, "", toText, usercmd.ErrInvalid)
			return
		}
		from = parsed
	}
	if toText != "" {
		lastDay, parseErr := time.Parse("2006-01-02", toText)
		if parseErr != nil {
			a.renderAuditError(w, r, principal.User, request, fromText, "", usercmd.ErrInvalid)
			return
		}
		before = lastDay.AddDate(0, 0, 1)
	}
	request.Limit, request.From, request.Before = limit, from, before
	page, err := a.auditLog.List(r.Context(), principal.User, request)
	if err != nil {
		a.renderAuditError(w, r, principal.User, request, fromText, toText, err)
		return
	}
	events := make([]webui.AuditView, 0, len(page.Events))
	actor := access.Actor{User: principal.User, SessionID: principal.FamilyID}
	knownUsers := make(map[string]string)
	userName := func(id string) (string, error) {
		if name, ok := knownUsers[id]; ok {
			return name, nil
		}
		user, lookupErr := a.access.GetUser(r.Context(), actor, id)
		if errors.Is(lookupErr, usercmd.ErrNotFound) {
			knownUsers[id] = ""
			return "", nil
		}
		if lookupErr != nil {
			return "", lookupErr
		}
		knownUsers[id] = user.DisplayName
		return user.DisplayName, nil
	}
	for _, event := range page.Events {
		view := webui.ProjectAudit(event)
		if event.ActorUserID != "" {
			name, lookupErr := userName(event.ActorUserID)
			if lookupErr != nil {
				a.renderAuditError(w, r, principal.User, request, fromText, toText, lookupErr)
				return
			}
			if name != "" {
				view.ActorName = name
			}
		}
		if event.TargetType == usercmd.AuditTargetUser && event.TargetID != "" {
			name, lookupErr := userName(event.TargetID)
			if lookupErr != nil {
				a.renderAuditError(w, r, principal.User, request, fromText, toText, lookupErr)
				return
			}
			if name != "" {
				view.TargetName = name
			}
		}
		events = append(events, view)
	}
	nextURL := ""
	if page.NextAfterID != "" {
		query := url.Values{"after": {page.NextAfterID}}
		if request.Limit != 0 {
			query.Set("limit", strconv.Itoa(request.Limit))
		}
		if request.Action != "" {
			query.Set("action", string(request.Action))
		}
		if request.Outcome != "" {
			query.Set("outcome", string(request.Outcome))
		}
		if request.TargetType != "" {
			query.Set("target", string(request.TargetType))
		}
		if request.ActorUserID != "" {
			query.Set("actor", request.ActorUserID)
		}
		if fromText != "" {
			query.Set("from", fromText)
		}
		if toText != "" {
			query.Set("to", toText)
		}
		nextURL = a.path("/audit?") + query.Encode()
	}
	view := auditView(principal.User, request, fromText, toText)
	view.Audit, view.NextURL = events, nextURL
	a.render(w, r, http.StatusOK, webui.TemplateAudit, view)
}

func auditView(user usercmd.User, request audit.Request, fromText, toText string) webui.Page {
	if request.Action != "" && !request.Action.Valid() {
		request.Action = ""
	}
	if request.Outcome != "" && !request.Outcome.Valid() {
		request.Outcome = ""
	}
	if request.TargetType != "" && !request.TargetType.Valid() {
		request.TargetType = ""
	}
	request.ActorUserID = strings.TrimSpace(request.ActorUserID)
	if len(request.ActorUserID) > 128 {
		request.ActorUserID = ""
	}
	return webui.Page{
		Title: "Audit · Balda", Current: webui.LocationAudit, ViewerUsername: user.Username,
		Navigation:  webui.Navigation(users.BackofficeCapabilities(user), webui.LocationAudit),
		AuditAction: string(request.Action), AuditActions: webui.AuditActionOptions(), AuditOutcome: string(request.Outcome),
		AuditTargetType: string(request.TargetType), AuditTargets: webui.AuditTargetOptions(), AuditActor: request.ActorUserID,
		AuditFrom: fromText, AuditTo: toText,
	}
}

func (a *httpApp) renderAuditError(w http.ResponseWriter, r *http.Request, user usercmd.User, request audit.Request, fromText, toText string, err error) {
	status, message := http.StatusServiceUnavailable, "Audit events are temporarily unavailable. Reopen Audit to retry."
	switch {
	case errors.Is(err, usercmd.ErrInvalid):
		status, message = http.StatusBadRequest, "One or more filters are invalid. Review the retained filters and try again."
	case errors.Is(err, usercmd.ErrForbidden):
		status, message = http.StatusForbidden, changedAdministratorAuthorityMessage
	}
	page := auditView(user, request, fromText, toText)
	page.Error = &webui.ErrorView{Heading: "Audit could not be filtered", Message: message}
	a.render(w, r, status, webui.TemplateAudit, page)
}

func (a *httpApp) accessList(w http.ResponseWriter, r *http.Request) {
	principal, ok := security.PrincipalFromContext(r.Context())
	if !ok {
		a.browser.WriteError(w, r, security.ErrUnauthenticated)
		return
	}
	userList, err := a.access.ListUsers(r.Context(), access.Actor{User: principal.User, SessionID: principal.FamilyID})
	if err != nil {
		a.browser.WriteError(w, r, err)
		return
	}
	search := strings.TrimSpace(r.URL.Query().Get("q"))
	role := r.URL.Query().Get("role")
	status := r.URL.Query().Get("status")
	if len(search) > 100 || (role != "" && role != string(usercmd.RoleAdministrator) && role != string(usercmd.RoleOperator)) ||
		(status != "" && status != string(usercmd.StatusActive) && status != string(usercmd.StatusDisabled)) {
		a.browser.WriteError(w, r, usercmd.ErrInvalid)
		return
	}
	views := make([]webui.UserView, 0, len(userList))
	for _, user := range userList {
		if (role != "" && string(user.Role) != role) || (status != "" && string(user.Status) != status) ||
			(search != "" && !strings.Contains(strings.ToLower(user.DisplayName+" "+user.Username), strings.ToLower(search))) {
			continue
		}
		views = append(views, webui.ProjectUser(user))
	}
	capabilities := users.BackofficeCapabilities(principal.User)
	a.render(w, r, http.StatusOK, webui.TemplateAccess, webui.Page{
		Title: "Access · Balda", Current: webui.LocationAccess,
		Navigation: webui.Navigation(capabilities, webui.LocationAccess), Users: views,
		CSRFToken: a.browser.CSRFToken(r), AccessSearch: search, AccessRole: role, AccessStatus: status,
	})
}

func (a *httpApp) accessCreatePage(w http.ResponseWriter, r *http.Request) {
	principal, ok := security.PrincipalFromContext(r.Context())
	if !ok {
		a.browser.WriteError(w, r, security.ErrUnauthenticated)
		return
	}
	capabilities := users.BackofficeCapabilities(principal.User)
	a.render(w, r, http.StatusOK, webui.TemplateAccess, webui.Page{
		Title: "Create user · Balda", Current: webui.LocationAccess,
		Navigation: webui.Navigation(capabilities, webui.LocationAccess),
		CreateUser: true, CSRFToken: a.browser.CSRFToken(r),
		AccessDraftRole: string(usercmd.RoleOperator), AccessDraftStatus: string(usercmd.StatusActive),
	})
}

func (a *httpApp) accessDetail(w http.ResponseWriter, r *http.Request) {
	principal, ok := security.PrincipalFromContext(r.Context())
	if !ok {
		a.browser.WriteError(w, r, security.ErrUnauthenticated)
		return
	}
	page, err := a.bindingDetailPage(r, principal, r.PathValue("user_id"))
	if err != nil {
		a.browser.WriteError(w, r, err)
		return
	}
	a.render(w, r, http.StatusOK, webui.TemplateAccess, page)
}

func (a *httpApp) accessBindingDelete(w http.ResponseWriter, r *http.Request) {
	form, principal, ok := a.browser.AdministratorMutation(w, r)
	if !ok {
		return
	}
	version, err := parseFormVersion(form.Get("expected_version"))
	if err != nil {
		a.renderAccessMutationError(w, r, principal, "access-binding-delete", err)
		return
	}
	err = a.access.RemoveBinding(r.Context(), access.Actor{User: principal.User, SessionID: principal.FamilyID}, access.BindingRemoval{
		UserID: r.PathValue("user_id"), BindingID: r.PathValue("binding_id"),
		ExpectedVersion: version, ConfirmImpact: form.Get("confirm_bot_impact") == checkedFormValue,
	})
	if err != nil {
		a.renderAccessMutationError(w, r, principal, "access-binding-delete", err)
		return
	}
	a.respondAccessDetailMutation(w, r, r.PathValue("user_id"))
}

func (a *httpApp) respondAccessDetailMutation(w http.ResponseWriter, r *http.Request, userID string) {
	location := a.path("/access/users/" + url.PathEscape(userID))
	if err := webui.RespondMutationPath(w, r, location); err != nil {
		a.browser.WriteError(w, r, err)
	}
}

func (a *httpApp) accessCreate(w http.ResponseWriter, r *http.Request) {
	form, principal, ok := a.browser.AdministratorMutation(w, r)
	if !ok {
		return
	}
	password := []byte(form.Get("temporary_password"))
	defer clear(password)
	_, err := a.access.CreateUser(r.Context(), access.Actor{User: principal.User, SessionID: principal.FamilyID}, access.CreateInput{
		DisplayName: form.Get("display_name"), Username: form.Get("username"), TemporaryPassword: password,
		Role: usercmd.Role(form.Get("role")), Status: usercmd.UserStatus(form.Get("status")),
	})
	if err != nil {
		a.renderAccessMutationError(w, r, principal, "access-create", err)
		return
	}
	a.respondMutation(w, r, webui.LocationAccess)
}

func (a *httpApp) accessUpdate(w http.ResponseWriter, r *http.Request) {
	form, principal, ok := a.browser.AdministratorMutation(w, r)
	if !ok {
		return
	}
	expectedVersion, err := parseFormVersion(form.Get("expected_version"))
	if err != nil {
		a.renderAccessMutationError(w, r, principal, "access-user-update", err)
		return
	}
	_, err = a.access.UpdateUser(r.Context(), access.Actor{User: principal.User, SessionID: principal.FamilyID}, access.UpdateInput{
		UserID: r.PathValue("user_id"), DisplayName: form.Get("display_name"), Username: form.Get("username"),
		Role: usercmd.Role(form.Get("role")), Status: usercmd.UserStatus(form.Get("status")), ExpectedVersion: expectedVersion,
		AcknowledgeBotAccessImpact: form.Get("confirm_bot_impact") == checkedFormValue,
	})
	if err != nil {
		a.renderAccessMutationError(w, r, principal, "access-user-update", err)
		return
	}
	a.respondMutation(w, r, webui.LocationAccess)
}

func (a *httpApp) accessCredentialReset(w http.ResponseWriter, r *http.Request) {
	form, principal, ok := a.browser.AdministratorMutation(w, r)
	if !ok {
		return
	}
	userVersion, err := parseFormVersion(form.Get("expected_user_version"))
	if err != nil {
		a.renderAccessMutationError(w, r, principal, "access-credential-reset", err)
		return
	}
	credentialVersion, err := parseFormVersion(form.Get("expected_credential_version"))
	if err != nil {
		a.renderAccessMutationError(w, r, principal, "access-credential-reset", err)
		return
	}
	if form.Get("confirm_current") != checkedFormValue {
		a.renderAccessMutationError(w, r, principal, "access-credential-reset", usercmd.ErrCurrentSessionConfirmationRequired)
		return
	}
	password := []byte(form.Get("temporary_password"))
	defer clear(password)
	err = a.access.ResetCredential(r.Context(), access.Actor{User: principal.User, SessionID: principal.FamilyID}, access.CredentialInput{
		UserID: r.PathValue("user_id"), ExpectedUserVersion: userVersion,
		ExpectedCredentialVersion: credentialVersion, TemporaryPassword: password,
		ConfirmCurrent: true,
	})
	if err != nil {
		a.renderAccessMutationError(w, r, principal, "access-credential-reset", err)
		return
	}
	if r.PathValue("user_id") == principal.User.ID {
		a.respondMutation(w, r, webui.LocationLogin)
		return
	}
	a.respondMutation(w, r, webui.LocationAccess)
}

func (a *httpApp) renderAccessMutationError(w http.ResponseWriter, r *http.Request, principal security.Principal, formID string, cause error) {
	status, message := http.StatusInternalServerError, "Access management is unavailable. Reopen the page and try again."
	switch {
	case errors.Is(cause, usercmd.ErrInvalid), errors.Is(cause, usercmd.ErrBotImpactAcknowledgementRequired), errors.Is(cause, usercmd.ErrCurrentSessionConfirmationRequired):
		status, message = http.StatusBadRequest, "Review the highlighted form, required values, and confirmation."
	case errors.Is(cause, usercmd.ErrConflict), errors.Is(cause, usercmd.ErrLastAdministrator), errors.Is(cause, usercmd.ErrPrimaryConflict):
		status, message = http.StatusConflict, "This user changed. Reopen the current values before trying again."
	case errors.Is(cause, usercmd.ErrForbidden), errors.Is(cause, security.ErrForbidden):
		status, message = http.StatusForbidden, "You are no longer allowed to make this access change."
	case errors.Is(cause, usercmd.ErrNotFound):
		status, message = http.StatusNotFound, "This user or access record no longer exists. Return to Access."
	}

	var page webui.Page
	if formID == "access-create" {
		page = webui.Page{
			Title: "Create user · Balda", Current: webui.LocationAccess, CreateUser: true,
			Navigation: webui.Navigation(users.BackofficeCapabilities(principal.User), webui.LocationAccess),
			CSRFToken:  a.browser.CSRFToken(r), AccessDisplayName: strings.TrimSpace(r.PostForm.Get("display_name")),
			AccessUsername: strings.TrimSpace(r.PostForm.Get("username")), AccessDraftRole: r.PostForm.Get("role"), AccessDraftStatus: r.PostForm.Get("status"),
		}
	} else {
		var err error
		page, err = a.bindingDetailPage(r, principal, r.PathValue("user_id"))
		if err != nil {
			a.browser.WriteError(w, r, cause)
			return
		}
		if formID == "access-user-update" && (errors.Is(cause, usercmd.ErrInvalid) || errors.Is(cause, usercmd.ErrBotImpactAcknowledgementRequired)) {
			page.AccessOriginalRole = page.User.Role
			page.AccessOriginalStatus = page.User.Status
			page.User.DisplayName = strings.TrimSpace(r.PostForm.Get("display_name"))
			page.User.Username = strings.TrimSpace(r.PostForm.Get("username"))
			if role := usercmd.Role(r.PostForm.Get("role")); role.Valid() {
				page.User.Role = string(role)
			}
			if state := usercmd.UserStatus(r.PostForm.Get("status")); state.Valid() {
				page.User.Status = string(state)
			}
			if expectedVersion, err := parseFormVersion(r.PostForm.Get("expected_version")); err == nil {
				page.User.Version = expectedVersion
			}
		}
	}
	page.Error = &webui.ErrorView{Heading: "Access change not saved", Message: message}
	page.ErrorFormID = formID
	a.render(w, r, status, webui.TemplateAccess, page)
}

func (a *httpApp) accessSessionRevoke(w http.ResponseWriter, r *http.Request) {
	form, principal, ok := a.browser.AdministratorMutation(w, r)
	if !ok {
		return
	}
	if form.Get("confirm_current") != checkedFormValue {
		a.browser.WriteError(w, r, usercmd.ErrCurrentSessionConfirmationRequired)
		return
	}
	err := a.access.RevokeSession(
		r.Context(), access.Actor{User: principal.User, SessionID: principal.FamilyID},
		r.PathValue("user_id"), r.PathValue("session_id"), true,
	)
	if err != nil {
		a.browser.WriteError(w, r, err)
		return
	}
	if r.PathValue("session_id") == principal.FamilyID {
		a.respondMutation(w, r, webui.LocationLogin)
		return
	}
	a.respondAccessDetailMutation(w, r, r.PathValue("user_id"))
}

func (a *httpApp) respondMutation(w http.ResponseWriter, r *http.Request, location webui.Location) {
	if err := webui.RespondMutationAt(w, r, location, a.basePath); err != nil {
		a.browser.WriteError(w, r, fmt.Errorf("respond to mutation: %w", err))
	}
}

func parseFormVersion(raw string) (uint64, error) {
	version, err := strconv.ParseUint(strings.TrimSpace(raw), 10, 64)
	if err != nil || version == 0 {
		return 0, usercmd.ErrInvalid
	}
	return version, nil
}

func (a *httpApp) renderSecurityError(w http.ResponseWriter, r *http.Request, status int) {
	if r.Context().Value(mcpCallbackKey{}) == true {
		a.mcpCallbackResult(w, r, mcpcmd.Item{}, mcpcmd.ErrForbidden)
		return
	}
	message := "The request could not be completed."
	if status == http.StatusServiceUnavailable {
		message = "Passkey verification is unavailable. Use a supported browser at the configured HTTPS domain or localhost. If the key was lost or the domain changed, ask the host administrator to run the confirmed offline 2FA recovery command, then register a new key."
	}
	if status == http.StatusUnauthorized {
		switch r.URL.Path {
		case a.path("/login"):
			message = "Sign-in failed. Check your username and password."
		case a.path(security.RefreshPath):
			message = "This session cannot be restored. Sign in again to continue."
		case a.path("/account/password"):
			message = "The password could not be verified. Check it and try again."
		default:
			message = "Your session is unavailable. The browser will check whether it can restore access. You can also sign in again."
		}
	}
	if status == http.StatusConflict && r.URL.Path == a.path(security.RefreshPath) {
		message = "Another request has just refreshed this session. Reopen the page in a moment."
	}
	if status == http.StatusBadRequest && (r.URL.Path == a.path("/memory") || strings.HasPrefix(r.URL.Path, a.path("/memory/"))) {
		message = "The form could not be read. Shorten the fact and reopen Fact memory before retrying."
	}
	page := webui.Page{Title: http.StatusText(status) + " · Balda", Error: &webui.ErrorView{Heading: http.StatusText(status), Message: message}}
	templateName := webui.TemplateError
	switch {
	case strings.HasPrefix(r.URL.Path, a.path("/account/2fa/")):
		page.Error.Message = "The passkey operation did not complete. Check your current password and verification, then start again from Account. Your second-factor setting has not changed."
		page.RestartURL, page.RestartLabel = a.path(string(webui.LocationAccount)), "Return to Account"
	case r.URL.Path == a.path("/auth/webauthn/finish"):
		page.Error.Message = "Passkey verification failed or expired. Sign in again to start a new verification."
		page.RestartURL, page.RestartLabel = a.path(string(webui.LocationLogin)), "Start sign-in again"
	}
	switch r.URL.Path {
	case a.path("/login"):
		templateName = webui.TemplateLogin
		page.Current = webui.LocationLogin
		page.CSRFToken = a.browser.CSRFToken(r)
		page.LoginUsername = strings.TrimSpace(r.PostForm.Get("username"))
	case a.path(security.RefreshPath):
		templateName = webui.TemplateRefresh
		page.CSRFToken = a.browser.CSRFToken(r)
		page.ReturnTo = a.browser.SafeReturnPath(r.PostForm.Get("return_to"), a.path(string(webui.LocationOverview)))
		page.RefreshRetryable = status == http.StatusConflict
	case a.path("/account/password"):
		templateName = webui.TemplatePassword
		page.CSRFToken = a.browser.CSRFToken(r)
	default:
		if status == http.StatusUnauthorized && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
			csrf, err := a.browser.EnsureCSRF(w, r)
			if err != nil {
				http.Error(w, "internal server error", http.StatusInternalServerError)
				return
			}
			templateName = webui.TemplateRefresh
			page.CSRFToken = csrf
			page.ReturnTo = a.browser.SafeReturnPath(r.URL.RequestURI(), a.path(string(webui.LocationOverview)))
			page.AutoRefresh = true
		}
	}
	a.render(w, r, status, templateName, page)
}

func (a *httpApp) render(w http.ResponseWriter, r *http.Request, status int, name string, page webui.Page) {
	if principal, ok := security.PrincipalFromContext(r.Context()); ok && len(page.Navigation) > 0 {
		page.ViewerUsername = principal.User.Username
		if page.CSRFToken == "" {
			page.CSRFToken = a.browser.CSRFToken(r)
		}
	}
	if err := a.renderer.Render(w, r, status, name, page); err != nil {
		http.Error(w, "internal server error", http.StatusInternalServerError)
	}
}

func securityHeaders(next http.Handler, basePath string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, basePath+"/assets/") {
			w.Header().Set("Cache-Control", "no-store")
		}
		// The pinned HTMX script injects one fixed indicator stylesheet.
		w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self' 'sha256-faU7yAF8NxuMTNEwVmBz+VcYeIoBQ2EMHW3WaVxCvnk='; object-src 'none'; base-uri 'none'; frame-ancestors 'none'")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		next.ServeHTTP(w, r)
	})
}

func newSecurityService(store usercmd.Store, server ResolvedServerConfig) (*security.Service, error) {
	return security.NewService(store, security.Config{
		AccessTTL: server.AccessTokenTTL, RefreshTTL: server.RefreshTokenTTL,
		Origin: server.PublicURL, CeremonyTTL: server.CeremonyTTL,
	})
}
