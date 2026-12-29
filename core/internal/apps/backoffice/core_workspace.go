package backoffice

import (
	"context"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"github.com/baldaworks/balda/core/internal/apps/backoffice/internal/projection"
	"github.com/baldaworks/balda/core/internal/apps/backoffice/security"
	"github.com/baldaworks/balda/core/internal/apps/balda/users"
)

type workspacePrincipalKey struct{}

func workspacePrincipal(ctx context.Context) (security.Principal, error) {
	principal, ok := ctx.Value(workspacePrincipalKey{}).(security.Principal)
	if !ok || !users.BackofficeCapabilities(principal.User).Overview {
		return security.Principal{}, security.ErrForbidden
	}
	return principal, nil
}

func (a *coreApplication) GetViewer(ctx context.Context) (coreapi.GetViewerRes, error) {
	principal, err := workspacePrincipal(ctx)
	if err != nil {
		return nil, err
	}
	groups := projection.Navigation(users.BackofficeCapabilities(principal.User), "")
	navigation := make([]coreapi.NavGroup, 0, len(groups))
	for _, group := range groups {
		items := make([]coreapi.NavItem, 0, len(group.Items))
		for _, item := range group.Items {
			items = append(items, coreapi.NavItem{Label: item.Label, Href: string(item.Href), Icon: item.Icon})
		}
		navigation = append(navigation, coreapi.NavGroup{ID: group.ID, Label: group.Label, Items: items})
	}
	return &coreapi.Viewer{
		Username: principal.User.Username, Role: string(principal.User.Role), Navigation: navigation,
	}, nil
}

func (a *coreApplication) GetOverview(ctx context.Context) (coreapi.GetOverviewRes, error) {
	if _, err := workspacePrincipal(ctx); err != nil {
		return nil, err
	}
	cards := make([]coreapi.OverviewIntegration, 0, len(a.cards))
	if a.integrations != nil {
		items, err := a.integrations.Inventory(ctx)
		if err != nil {
			return nil, err
		}
		for _, item := range items {
			card := coreapi.OverviewIntegration{ID: string(item.ID), Name: item.DisplayName, Mode: item.Options.Mode,
				Settings:  []coreapi.OverviewSetting{{Label: "Transport", Value: item.ChannelType}, {Label: "Status", Value: string(item.Phase)}},
				Endpoints: make([]coreapi.OverviewEndpoint, 0, len(item.Endpoints))}
			if card.Mode == "" {
				card.Mode = item.ChannelType
			}
			for _, ep := range item.Endpoints {
				card.Endpoints = append(card.Endpoints, coreapi.OverviewEndpoint{Label: ep.Name, URL: ep.URL})
			}
			cards = append(cards, card)
		}
	}
	for _, c := range a.cards {
		if a.integrations != nil && c.ID != "webhooks" {
			continue
		}
		card := coreapi.OverviewIntegration{ID: c.ID, Name: c.Name, Mode: c.Mode, RouteCount: c.RouteCount,
			Settings:  make([]coreapi.OverviewSetting, 0, len(c.Settings)),
			Endpoints: make([]coreapi.OverviewEndpoint, 0, len(c.Endpoints))}
		for _, setting := range c.Settings {
			card.Settings = append(card.Settings, coreapi.OverviewSetting{Label: setting.Label, Value: setting.Value})
		}
		for _, endpoint := range c.Endpoints {
			card.Endpoints = append(card.Endpoints, coreapi.OverviewEndpoint{Label: endpoint.Label, URL: endpoint.URL})
		}
		cards = append(cards, card)
	}
	return &coreapi.Overview{Integrations: cards}, nil
}

func (a *coreApplication) GetAgent(ctx context.Context) (coreapi.GetAgentRes, error) {
	if _, err := workspacePrincipal(ctx); err != nil {
		return nil, err
	}
	return &coreapi.Agent{
		ProviderID: a.agent.ProviderID, ProviderType: a.agent.ProviderType, Profile: a.agent.Profile,
		Model: a.agent.Model, ReasoningEffort: a.agent.ReasoningEffort, GlobalInstruction: a.agent.GlobalInstruction,
	}, nil
}
