package routes

import (
	"net/http"
	"os"
	"strings"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"go.laravel.com/inertia"
	"go.laravel.com/web"
)

var navigationRoutes = map[string]string{
	"/ssh-connections": sshPath,
	"/integrations":    integrationsPath,
	"/overview":        "/",
	"/agent":           "/agent",
	"/schedules":       schedulesPath,
	"/access":          accessPath,
	"/providers":       providersPath,
	"/aliases":         aliasesPath,
	"/hooks":           hooksPath,
	"/mcp":             mcpPath,
	"/webhooks":        webhooksPath,
	"/skills":          skillsPath,
	"/plugins":         pluginsPath,
	"/memory":          memoryPath,
	"/chat-sessions":   archivePath,
	"/audit":           auditPath,
}

func shareViewer(r *web.Request, client *coreapi.Client) (*coreapi.Client, *web.Response) {
	if r.Method != http.MethodGet {
		return client, nil
	}
	result, err := client.GetViewer(r)
	if err != nil {
		return nil, web.Abort(http.StatusServiceUnavailable)
	}
	switch viewer := result.(type) {
	case *coreapi.Viewer:
		webhooks := true
		if viewer.Role == "administrator" && os.Getenv("BALDA_QUICKSTART") == "simple" {
			res, err := client.GetTransportCapabilities(r)
			caps, ok := res.(*coreapi.TransportCapabilities)
			if err != nil || !ok {
				if strings.HasPrefix(r.URL.Path, integrationsPath+"/") {
					return nil, web.Abort(http.StatusServiceUnavailable)
				}
				// Keep unrelated administration pages available during a transport outage.
				caps = &coreapi.TransportCapabilities{}
			}
			inertia.Share(r, "callbacks", caps.Callbacks)
			if !caps.Webhooks {
				if r.URL.Path == webhooksPath || strings.HasPrefix(r.URL.Path, webhooksPath+"/") {
					return nil, web.Abort(http.StatusNotFound)
				}
				webhooks = false
			}
		}
		groups := make([]coreapi.NavGroup, 0, len(viewer.Navigation))
		for _, group := range viewer.Navigation {
			if group.ID == "nav-administration" && viewer.Role == "administrator" {
				group.Items = append([]coreapi.NavItem{{Label: "Integrations", Href: "/integrations", Icon: "bi-plug"}}, group.Items...)
			}
			items := make([]coreapi.NavItem, 0, len(group.Items))
			for _, item := range group.Items {
				href, published := navigationRoutes[item.Href]
				if published && (webhooks || href != webhooksPath) {
					item.Href = href
					items = append(items, item)
				}
			}
			if len(items) > 0 {
				group.Items = items
				groups = append(groups, group)
			}
		}
		viewer.Navigation = groups
		inertia.Share(r, "viewer", viewer)
		inertia.Share(r, "serviceAccount", len(r.Header.Values("Authorization")) != 0)
		return client, nil
	case *coreapi.GetViewerUnauthorized:
		return nil, unauthorized(r)
	case *coreapi.GetViewerForbidden:
		return nil, web.Abort(http.StatusForbidden)
	default:
		return nil, web.Abort(http.StatusServiceUnavailable)
	}
}

func (b backend) overview(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	result, err := client.GetOverview(r)
	if err != nil {
		return web.Abort(http.StatusServiceUnavailable)
	}
	switch overview := result.(type) {
	case *coreapi.Overview:
		return inertia.Render("Overview", inertia.Props{"integrations": overview.Integrations})
	case *coreapi.GetOverviewUnauthorized:
		return unauthorized(r)
	case *coreapi.GetOverviewForbidden:
		return web.Abort(http.StatusForbidden)
	default:
		return web.Abort(http.StatusServiceUnavailable)
	}
}

func (b backend) agent(r *web.Request) *web.Response {
	client, fail := b.authenticated(r)
	if fail != nil {
		return fail
	}
	result, err := client.GetAgent(r)
	if err != nil {
		return web.Abort(http.StatusServiceUnavailable)
	}
	switch agent := result.(type) {
	case *coreapi.Agent:
		return inertia.Render("Agent", inertia.Props{"agent": agent})
	case *coreapi.GetAgentUnauthorized:
		return unauthorized(r)
	case *coreapi.GetAgentForbidden:
		return web.Abort(http.StatusForbidden)
	default:
		return web.Abort(http.StatusServiceUnavailable)
	}
}
