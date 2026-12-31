package routes

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"go.laravel.com/inertia"
	"go.laravel.com/pagination"
	"go.laravel.com/routing"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"
)

const providersPath = "/providers"

type providerFilters struct {
	Tab       string `json:"tab,omitempty"`
	Lifecycle string `json:"lifecycle"`
	Search    string `json:"q"`
	Sort      string `json:"sort"`
	Page      int    `json:"page"`
}

func (f *providerFilters) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.Lifecycle, rule.In("active", "deleted", "all")),
		rule.Field(&f.Search, rule.Max(100)), rule.Field(&f.Sort, rule.In("asc", "desc")), rule.Field(&f.Page, rule.Min(1)))
}

func (f providerFilters) listPath() string {
	query := url.Values{}
	if f.Tab == "pools" {
		query.Set("tab", f.Tab)
	}
	if f.Lifecycle != "active" {
		query.Set("lifecycle", f.Lifecycle)
	}
	if f.Search != "" {
		query.Set("q", f.Search)
	}
	if f.Sort == "desc" {
		query.Set("sort", f.Sort)
	}
	if f.Page > 1 {
		query.Set("page", strconv.Itoa(f.Page))
	}
	return (&url.URL{Path: providersPath, RawQuery: query.Encode()}).String()
}

type providerInput struct {
	ProbeHandle             string                  `json:"probe_handle"`
	ProbeRevision           int64                   `json:"probe_revision"`
	ResetOptions            bool                    `json:"reset_options"`
	BinaryPath              string                  `json:"binary_path"`
	SSHConnectionID         string                  `json:"ssh_connection_id"`
	ID                      string                  `json:"id"`
	Type                    string                  `json:"type"`
	Version                 coreapi.ProviderVersion `json:"expected_version"`
	Model                   string                  `json:"model"`
	ReasoningEffort         string                  `json:"reasoning_effort"`
	Mode                    string                  `json:"mode"`
	Timeout                 string                  `json:"timeout"`
	BridgeVersion           string                  `json:"bridge_version"`
	RegistryID              string                  `json:"registry_id"`
	ModelConfigID           string                  `json:"model_config_id"`
	ReasoningEffortConfigID string                  `json:"reasoning_effort_config_id"`
	ExtraArgs               string                  `json:"extra_args"`
	InheritEnv              string                  `json:"inherit_env"`
	PoolMembers             string                  `json:"pool_members"`
	MCPServers              string                  `json:"mcp_servers"`
	SystemInstructions      string                  `json:"system_instructions"`
	APIKeyAction            string                  `json:"api_key_action"`
	APIKey                  string                  `json:"api_key"`
	EnvironmentAction       string                  `json:"environment_action"`
	Environment             string                  `json:"environment"`
}

func (d providerInput) request() *coreapi.ProviderForm {
	req := d.providerForm()
	if strings.HasSuffix(d.Type, "_acp") || d.BinaryPath != "" {
		req.BinaryPath.SetTo(d.BinaryPath)
	}
	if d.ProbeHandle != "" {
		req.ProbeHandle.SetTo(d.ProbeHandle)
		req.ProbeRevision.SetTo(d.ProbeRevision)
	}
	if d.ResetOptions {
		req.ResetOptions.SetTo(true)
	}
	return req
}

func (d providerInput) providerForm() *coreapi.ProviderForm {
	if d.SSHConnectionID != "" {
		req := &coreapi.ProviderForm{ID: d.ID, Type: d.Type, ExpectedVersion: d.Version, SSHConnectionID: coreapi.NewOptString(d.SSHConnectionID)}
		if d.Type == "registry_acp" {
			req.RegistryID.SetTo(d.RegistryID)
		}
		return req
	}
	req := &coreapi.ProviderForm{ID: d.ID, Type: d.Type, ExpectedVersion: d.Version,
		Model: coreapi.NewOptString(d.Model), ReasoningEffort: coreapi.NewOptString(d.ReasoningEffort),
		Mode: coreapi.NewOptString(d.Mode), Timeout: coreapi.NewOptString(d.Timeout), BridgeVersion: coreapi.NewOptString(d.BridgeVersion),
		RegistryID: coreapi.NewOptString(d.RegistryID), ModelConfigID: coreapi.NewOptString(d.ModelConfigID),
		ReasoningEffortConfigID: coreapi.NewOptString(d.ReasoningEffortConfigID), ExtraArgs: coreapi.NewOptString(d.ExtraArgs),
		InheritEnv: coreapi.NewOptString(d.InheritEnv), PoolMembers: coreapi.NewOptString(d.PoolMembers),
		McpServers: coreapi.NewOptString(d.MCPServers), SystemInstructions: coreapi.NewOptString(d.SystemInstructions),
	}
	if d.APIKeyAction != "" {
		req.APIKeyAction.SetTo(coreapi.ProviderFormAPIKeyAction(d.APIKeyAction))
	}
	if d.APIKey != "" {
		req.APIKey.SetTo(d.APIKey)
	}
	if d.EnvironmentAction != "" {
		req.EnvironmentAction.SetTo(coreapi.ProviderFormEnvironmentAction(d.EnvironmentAction))
	}
	if d.Environment != "" {
		req.Environment.SetTo(d.Environment)
	}
	return req
}

func (b backend) providerRoutes(router *routing.Router) {
	router.Get("/providers", b.providerList)
	router.Post("/providers", b.providerCreate)
	router.Post("/providers/probes", b.providerProbe)
	router.Get("/providers/probes/{handle}", b.providerProbe)
	router.Patch("/providers/probes/{handle}", b.providerProbe)
	router.Delete("/providers/probes/{handle}", b.providerProbe)
	router.Post("/providers/catalog/models", b.providerModels)
	router.Post("/providers/check/configuration", b.providerCheck)
	router.Get("/providers/{id}", b.providerDetail)
	router.Post("/providers/{id}", b.providerUpdate)
	router.Post("/providers/{id}/default", b.providerDefault)
	router.Post("/providers/{id}/selection", b.providerSelection)
	router.Post("/providers/{id}/delete", b.providerDelete)
}

func (b backend) providerList(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	f := providerFilters{Lifecycle: "active", Sort: "asc", Page: 1}
	if err := r.QueryInto(&f); err != nil {
		return web.Fail(err)
	}
	kind := coreapi.ListProvidersKindProvider
	if f.Tab == "pools" {
		kind = coreapi.ListProvidersKindPool
	}
	const size = 10
	res, err := client.ListProviders(r, coreapi.ListProvidersParams{
		Kind:      coreapi.NewOptListProvidersKind(kind),
		Lifecycle: coreapi.NewOptListProvidersLifecycle(coreapi.ListProvidersLifecycle(f.Lifecycle)), Q: coreapi.NewOptString(f.Search),
		Sort: coreapi.NewOptListProvidersSort(coreapi.ListProvidersSort(f.Sort)), Page: coreapi.NewOptInt(f.Page), PerPage: coreapi.NewOptInt(size),
	})
	if page, ok := res.(*coreapi.ProviderPage); ok && err == nil {
		if r.URL.Query().Get("new") == "1" {
			if kind == coreapi.ListProvidersKindPool {
				for _, driver := range page.Types {
					if driver.Type == "pool" {
						options, fail := poolOptions(r, client)
						if fail != nil {
							return fail
						}
						return inertia.Render("PoolNew", inertia.Props{"options": options, "driver": driver, "version": page.Version, "list": f.listPath()})
					}
				}
				return web.Abort(http.StatusNotFound)
			}
			var ssh []sshOption
			for _, driver := range page.Types {
				if driver.SupportsSSH {
					ssh, fail = sshOptions(r, client)
					if fail != nil {
						return fail
					}
					break
				}
			}
			return inertia.Render("ProviderNew", inertia.Props{"noDefault": !page.DefaultProviderID.Set, "csrf": r.Session().Token(), "connections": ssh, "types": page.Types, "version": page.Version, "list": f.listPath()})
		}
		applied := url.Values{"q": {f.Search}, "lifecycle": {f.Lifecycle}, "sort": {f.Sort}}
		if kind == coreapi.ListProvidersKindPool {
			applied.Set("tab", "pools")
		}
		pager := pagination.New(page.Items, page.Total, pagination.Page{
			URL: &url.URL{Path: providersPath}, Number: f.Page, Size: size,
		}).Appends(applied)
		return inertia.Render("Providers", inertia.Props{
			"defaultID": page.DefaultProviderID.Or(""), "defaultUnavailable": page.DefaultUnavailable.Or(false),
			"rows": page.Items, "total": page.Total, "filters": f, "previous": pager.PreviousPageURL(), "next": pager.NextPageURL(),
		})
	}
	return providerFailure(r, "", res, err)
}

func poolOptions(r *web.Request, client *coreapi.Client) ([]string, *web.Response) {
	options := []string{}
	for number := 1; ; number++ {
		res, err := client.ListProviders(r, coreapi.ListProvidersParams{
			Kind: coreapi.NewOptListProvidersKind(coreapi.ListProvidersKindProvider),
			Page: coreapi.NewOptInt(number), PerPage: coreapi.NewOptInt(100),
		})
		page, ok := res.(*coreapi.ProviderPage)
		if err != nil || !ok {
			return nil, providerFailure(r, "", res, err)
		}
		for _, item := range page.Items {
			if item.Enabled && !item.Deleted && item.SSHConnectionID.Or("") == "" && item.Type != "pool" {
				options = append(options, item.ID)
			}
		}
		if len(page.Items) == 0 || number*100 >= page.Total {
			return options, nil
		}
	}
}

func (b backend) providerDetail(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	res, err := client.GetProvider(r, coreapi.GetProviderParams{ID: r.PathValue("id")})
	if detail, ok := res.(*coreapi.ProviderEditor); ok && err == nil {
		f := providerFilters{Lifecycle: "active", Sort: "asc", Page: 1}
		if err := r.QueryInto(&f); err != nil {
			return web.Fail(err)
		}
		var ssh []sshOption
		if detail.Driver.SupportsSSH {
			ssh, fail = sshOptions(r, client)
			if fail != nil {
				return fail
			}
		}
		var options []string
		if detail.Row.Type == "pool" {
			f.Tab = "pools"
			if !detail.Row.Deleted && !detail.Row.ReadOnly {
				options, fail = poolOptions(r, client)
				if fail != nil {
					return fail
				}
			}
		}
		return inertia.Render("Provider", inertia.Props{"csrf": r.Session().Token(), "options": options, "connections": ssh, "provider": detail, "list": f.listPath()})
	}
	return providerFailure(r, "", res, err)
}

// Validate formats that Core reports as a generic bad request. Never echo a secret.
func (d providerInput) validate(location string) *web.Response {
	if id := strings.TrimSpace(d.ID); id == "" || len(id) > 128 {
		return web.Redirect(location).WithError("id", "Enter a provider ID of up to 128 bytes.")
	}
	if d.APIKeyAction == "replace" && strings.TrimSpace(d.APIKey) == "" {
		return web.Redirect(location).WithError("api_key", "Enter a non-empty API key.")
	}
	if d.SSHConnectionID != "" {
		allowed := providerInput{BinaryPath: d.BinaryPath, ProbeHandle: d.ProbeHandle, ProbeRevision: d.ProbeRevision, ResetOptions: d.ResetOptions, ID: d.ID, Type: d.Type, Version: d.Version, SSHConnectionID: d.SSHConnectionID}
		if d.Type == "registry_acp" {
			allowed.RegistryID = d.RegistryID
		}
		if d != allowed {
			return web.Redirect(location).WithError("provider", "Remove local settings before using SSH.")
		}
	}
	switch d.Type {
	case "aistudio", "openai", "deepseek":
		if strings.TrimSpace(d.Model) == "" {
			return web.Redirect(location).WithError("model", "Enter a model name.")
		}
	case "registry_acp":
		if strings.TrimSpace(d.RegistryID) == "" {
			return web.Redirect(location).WithError("registry_id", "Enter a registry ID.")
		}
	case "pool":
		if strings.Trim(d.PoolMembers, ", \t\r\n") == "" {
			return web.Redirect(location).WithError("pool_members", "Enter at least one provider ID.")
		}
	}
	if raw := strings.TrimSpace(d.Timeout); raw != "" {
		if duration, err := time.ParseDuration(raw); err != nil || duration <= 0 {
			return web.Redirect(location).WithError("timeout", "Enter a positive duration such as 30s.")
		}
	}
	if d.EnvironmentAction == "replace" {
		if strings.TrimSpace(d.Environment) == "" {
			return web.Redirect(location).WithError("environment", "Enter at least one NAME=value pair.")
		}
		for line := range strings.SplitSeq(d.Environment, "\n") {
			if strings.TrimSpace(line) == "" {
				continue
			}
			if key, _, ok := strings.Cut(line, "="); !ok || strings.TrimSpace(key) == "" {
				return web.Redirect(location).WithError("environment", "Enter one NAME=value pair per line.")
			}
		}
	}
	return nil
}

func providerReturnQuery(r *web.Request) (string, error) {
	f := providerFilters{Lifecycle: "active", Sort: "asc", Page: 1}
	if err := r.QueryInto(&f); err != nil {
		return "", err
	}
	return strings.TrimPrefix(f.listPath(), providersPath), nil
}

// providerCheck validates the draft against the current catalog without writing
// credentials, starting an agent or contacting a hosted provider.
func (b backend) providerCheck(r *web.Request) *web.Response {
	return b.providerDraft(r, true)
}

func (b backend) providerCreate(r *web.Request) *web.Response {
	return b.providerDraft(r, false)
}

func (b backend) providerDraft(r *web.Request, check bool) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	query, err := providerReturnQuery(r)
	if err != nil {
		return web.Fail(err)
	}
	location := providersPath + "?new=1"
	if query != "" {
		location += "&" + query[1:]
	}
	var input providerInput
	if err := r.BindInto(&input); err != nil {
		return invalidAccessInput(location, err)
	}
	if fail := input.validate(location); fail != nil {
		return fail
	}
	if check {
		id := strings.TrimSpace(input.ID)
		query := []rune(id)
		params := coreapi.ListProvidersParams{
			Q:       coreapi.NewOptString(string(query[:min(100, len(query))])),
			PerPage: coreapi.NewOptInt(100),
		}
		var types []coreapi.ProviderType
		for number := 1; ; number++ {
			params.Page = coreapi.NewOptInt(number)
			res, err := client.ListProviders(r, params)
			page, ok := res.(*coreapi.ProviderPage)
			if err != nil || !ok {
				return providerFailure(r, location, res, err)
			}
			if page.Version != input.Version {
				return web.Redirect(location).WithError("provider", "The provider list changed. Reload before continuing.")
			}
			for _, item := range page.Items {
				if item.ID == id {
					return web.Redirect(location).WithError("id", "This provider ID is already in use.")
				}
			}
			if len(page.Items) == 0 || number*100 >= page.Total {
				types = page.Types
				break
			}
		}
		for _, preset := range types {
			if preset.Type != input.Type {
				continue
			}
			if preset.RequireAPIKey && strings.TrimSpace(input.APIKey) == "" {
				return web.Redirect(location).WithError("api_key", "Enter a non-empty API key.")
			}
			if input.SSHConnectionID == "" {
				return web.Redirect(location)
			}
			if preset.SupportsSSH {
				options, fail := sshOptions(r, client)
				if fail != nil {
					return fail
				}
				for _, option := range options {
					if option.ID == input.SSHConnectionID {
						return web.Redirect(location)
					}
				}
			}
			return web.Redirect(location).WithError("provider", "Choose an available SSH connection.")
		}
		return web.Redirect(location).WithError("provider", "Choose an available preset.")
	}
	res, err := client.CreateProvider(r, input.request())
	if result, ok := res.(*coreapi.ProviderWriteResult); ok && err == nil {
		return web.Redirect(providersPath + "/" + url.PathEscape(result.ID) + query)
	}
	return providerFailure(r, location, res, err)
}

func (b backend) providerUpdate(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	id := r.PathValue("id")
	query, err := providerReturnQuery(r)
	if err != nil {
		return web.Fail(err)
	}
	location := providersPath + "/" + url.PathEscape(id) + query
	var input providerInput
	if err := r.BindInto(&input); err != nil {
		return invalidAccessInput(location, err)
	}
	if fail := input.validate(location); fail != nil {
		return fail
	}
	res, err := client.UpdateProvider(r, input.request(), coreapi.UpdateProviderParams{ID: id})
	if _, ok := res.(*coreapi.ProviderWriteResult); ok && err == nil {
		return web.Redirect(location)
	}
	return providerFailure(r, location, res, err)
}

func (b backend) providerSelection(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	id := r.PathValue("id")
	query, err := providerReturnQuery(r)
	if err != nil {
		return web.Fail(err)
	}
	location := providersPath + "/" + url.PathEscape(id) + query
	var input coreapi.ProviderSelectRequest
	if err := r.BindInto(&input); err != nil {
		return invalidAccessInput(location, err)
	}
	res, err := client.SelectProvider(r, &input, coreapi.SelectProviderParams{ID: id})
	if _, ok := res.(*coreapi.SelectProviderNoContent); ok && err == nil {
		return web.Redirect(location)
	}
	return providerFailure(r, location, res, err)
}

func (b backend) providerDefault(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	id := r.PathValue("id")
	query, err := providerReturnQuery(r)
	if err != nil {
		return web.Fail(err)
	}
	location := providersPath + "/" + url.PathEscape(id) + query
	var input struct {
		ExpectedVersion coreapi.ProviderVersion `json:"expected_version"`
		Confirm         bool                    `json:"confirm"`
	}
	if err := r.BindInto(&input); err != nil {
		return invalidAccessInput(location, err)
	}
	if !input.Confirm {
		return web.Redirect(location).WithError("provider", "Confirm the change of default provider.")
	}
	res, err := client.SetDefaultProvider(r, &coreapi.SetDefaultProviderReq{ProviderID: id, ExpectedVersion: input.ExpectedVersion})
	if _, ok := res.(*coreapi.SetDefaultProviderOK); ok && err == nil {
		return web.Redirect(location)
	}
	return providerFailure(r, location, res, err)
}

func (b backend) providerDelete(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	id := r.PathValue("id")
	query, err := providerReturnQuery(r)
	if err != nil {
		return web.Fail(err)
	}
	location := providersPath + "/" + url.PathEscape(id) + query
	var input coreapi.ProviderDeleteRequest
	if err := r.BindInto(&input); err != nil {
		return invalidAccessInput(location, err)
	}
	res, err := client.DeleteProvider(r, &input, coreapi.DeleteProviderParams{ID: id})
	if _, ok := res.(*coreapi.DeleteProviderNoContent); ok && err == nil {
		return web.Redirect(providersPath + query)
	}
	return providerFailure(r, location, res, err)
}

func providerFailure(r *web.Request, location string, result any, err error) *web.Response {
	if err != nil {
		return web.Abort(http.StatusServiceUnavailable)
	}
	switch result.(type) {
	case *coreapi.ListProvidersUnauthorized, *coreapi.GetProviderUnauthorized, *coreapi.CreateProviderUnauthorized,
		*coreapi.UpdateProviderUnauthorized, *coreapi.SelectProviderUnauthorized, *coreapi.DeleteProviderUnauthorized, *coreapi.SetDefaultProviderUnauthorized:
		return unauthorized(r)
	case *coreapi.ListProvidersForbidden, *coreapi.GetProviderForbidden, *coreapi.CreateProviderForbidden,
		*coreapi.UpdateProviderForbidden, *coreapi.SelectProviderForbidden, *coreapi.DeleteProviderForbidden, *coreapi.SetDefaultProviderForbidden:
		return web.Abort(http.StatusForbidden)
	case *coreapi.GetProviderNotFound, *coreapi.UpdateProviderNotFound, *coreapi.SelectProviderNotFound, *coreapi.DeleteProviderNotFound:
		return web.Abort(http.StatusNotFound)
	case *coreapi.ListProvidersBadRequest, *coreapi.GetProviderBadRequest:
		return web.Abort(http.StatusBadRequest)
	case *coreapi.CreateProviderBadRequest, *coreapi.UpdateProviderBadRequest, *coreapi.SelectProviderBadRequest, *coreapi.DeleteProviderBadRequest, *coreapi.SetDefaultProviderBadRequest:
		return web.Redirect(location).WithError("provider", "Review the fields and confirmation for this provider type.")
	case *coreapi.CreateProviderGone, *coreapi.UpdateProviderGone:
		return web.Redirect(location).WithError("provider", "Connection expired. Reconnect before saving.")
	case *coreapi.SetDefaultProviderUnprocessableEntity:
		return web.Redirect(location).WithError("provider", "This provider is unavailable. Check its configuration or choose another provider.")
	case *coreapi.CreateProviderUnprocessableEntity, *coreapi.UpdateProviderUnprocessableEntity:
		return web.Redirect(location).WithError("provider", "Check the agent settings and try again.")
	case *coreapi.CreateProviderConflict, *coreapi.UpdateProviderConflict, *coreapi.SelectProviderConflict, *coreapi.DeleteProviderConflict, *coreapi.SetDefaultProviderConflict:
		return web.Redirect(location).WithError("provider", "The provider inventory changed. Review the current values before trying again.")
	default:
		return web.Abort(http.StatusServiceUnavailable)
	}
}

func (b backend) providerModels(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	var input struct {
		Type string `json:"type"`
		Key  string `json:"api_key"`
	}
	if err := r.BindInto(&input); err != nil {
		return web.JSON(nil).WithStatus(http.StatusBadRequest)
	}
	req := &coreapi.DiscoverProviderModelsReq{Type: coreapi.DiscoverProviderModelsReqType(input.Type)}
	if input.Key != "" {
		req.APIKey.SetTo(input.Key)
	}
	result, err := client.DiscoverProviderModels(r, req)
	if models, ok := result.(*coreapi.DiscoverProviderModelsOK); ok && err == nil {
		return web.JSON(models).WithHeader("Cache-Control", "no-store")
	}
	return web.JSON(nil).WithStatus(http.StatusServiceUnavailable)
}
