package routes

import (
	"net/http"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"go.laravel.com/inertia"
	"go.laravel.com/web"
)

type destinationOption struct {
	ID          string `json:"id"`
	ChannelType string `json:"channel_type"`
	DisplayName string `json:"display_name"`
}

// Resolve fresh options only for editors. Historical views retain the saved ID
// even when an integration is disabled, deleted or temporarily unavailable.
func destinationEditor(r *web.Request, client *coreapi.Client, view string, props inertia.Props) *web.Response {
	const size = 100
	options := make([]destinationOption, 0)
	pages := 1
	seen := make(map[string]bool)
	for number := 1; number <= pages; number++ {
		res, err := client.ListIntegrations(r, coreapi.ListIntegrationsParams{
			Page: coreapi.NewOptInt(number), PerPage: coreapi.NewOptInt(size),
		})
		page, ok := res.(*coreapi.IntegrationPage)
		if err != nil || !ok {
			return integrationFailure(r, "", res, err)
		}
		if page.Page != number || page.PerPage <= 0 {
			return web.Abort(http.StatusServiceUnavailable)
		}
		if number == 1 && page.Total > 0 {
			pages = 1 + (page.Total-1)/page.PerPage
		}
		for _, item := range page.Items {
			if item.Enabled && !seen[item.ID] {
				options = append(options, destinationOption{item.ID, item.ChannelType, item.DisplayName})
				seen[item.ID] = true
			}
		}
	}
	props["connections"] = options
	return inertia.Render(view, props).WithHeader("Cache-Control", "no-store")
}
