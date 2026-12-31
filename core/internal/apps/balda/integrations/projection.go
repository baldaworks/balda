package integrations

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/baldaworks/balda/core/internal/apps/balda/integrationcmd"
)

func (s *Service) project(r integrationcmd.Record) (integrationcmd.Item, error) {
	status, ok := s.live.Status(r.ID)
	if !ok || status.Revision != r.Revision {
		status = integrationcmd.Status{Revision: r.Revision, ChannelType: r.ChannelType, Phase: integrationcmd.Disabled}
		if r.Enabled {
			status.Phase = integrationcmd.Connecting
		}
	}
	item := integrationcmd.Item{Status: status, DisplayName: r.DisplayName, ProviderID: r.ProviderID, Enabled: r.Enabled}
	if json.Unmarshal([]byte(r.SettingsJSON), &item.Options) != nil {
		return integrationcmd.Item{}, integrationcmd.ErrUnavailable
	}
	if s.gateway == "" {
		return item, nil
	}
	add := func(name, transport, endpoint string) {
		item.Endpoints = append(item.Endpoints, integrationcmd.Endpoint{Name: name, URL: s.gateway + "/" + transport + "/" + string(r.ID) + endpoint})
	}
	switch r.ChannelType {
	case "telegram":
		if item.Options.Mode == modeWebhook {
			add("webhook", "telegram", "")
		}
	case "slackagent":
		add("events", "slack", "/events")
		add("commands", "slack", "/commands")
	case mattermostType:
		if item.Options.CommandsEnabled != nil && *item.Options.CommandsEnabled {
			add("commands", mattermostType, "/commands")
		}
	case "zulip":
		add("webhook", "zulip", "")
	}
	return item, nil
}

func (s *Service) Get(ctx context.Context, id integrationcmd.ID) (integrationcmd.Item, error) {
	r, err := s.store.Get(ctx, id)
	if err != nil {
		return integrationcmd.Item{}, err
	}
	if r.Deleted {
		return integrationcmd.Item{}, integrationcmd.ErrNotFound
	}
	return s.project(r)
}

func (s *Service) Inventory(ctx context.Context) ([]integrationcmd.Item, error) {
	records, err := s.store.List(ctx)
	if err != nil {
		return nil, err
	}
	items := make([]integrationcmd.Item, 0, len(records))
	for _, r := range records {
		if r.Deleted {
			continue
		}
		item, err := s.project(r)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, nil
}

func (s *Service) List(ctx context.Context, q integrationcmd.Query) (integrationcmd.Page, error) {
	var out integrationcmd.Page
	if q.ChannelType != "" && s.verify[q.ChannelType] == nil {
		return out, field("channel_type", "invalid")
	}
	switch integrationcmd.Phase(q.Status) {
	case "", integrationcmd.Disabled, integrationcmd.Connected, integrationcmd.Connecting, integrationcmd.Failed:
	default:
		return out, field("status", "invalid")
	}
	if q.Direction != "" && q.Direction != "asc" && q.Direction != "desc" {
		return out, field("direction", "invalid")
	}
	if q.Sort != "" && q.Sort != "display_name" && q.Sort != "channel_type" && q.Sort != "status" {
		return out, field("sort", "invalid")
	}
	if q.PerPage == 0 {
		q.PerPage = 10
	}
	if q.PerPage < 1 || q.PerPage > 100 || q.Page < 0 {
		return out, field("page", "invalid")
	}
	items, err := s.Inventory(ctx)
	if err != nil {
		return out, err
	}
	search := strings.ToLower(strings.TrimSpace(q.Search))
	items = slices.DeleteFunc(items, func(i integrationcmd.Item) bool {
		return q.ChannelType != "" && i.ChannelType != q.ChannelType || q.Status != "" && string(i.Phase) != q.Status || !strings.Contains(strings.ToLower(i.DisplayName), search)
	})
	key := func(i integrationcmd.Item) string {
		switch q.Sort {
		case "status":
			return string(i.Phase)
		case "channel_type":
			return i.ChannelType
		default:
			return strings.ToLower(i.DisplayName)
		}
	}
	slices.SortFunc(items, func(a, b integrationcmd.Item) int {
		order := cmp.Or(cmp.Compare(key(a), key(b)), cmp.Compare(a.ID, b.ID))
		if q.Direction == "desc" {
			return -order
		}
		return order
	})
	out.Total, out.PerPage, out.WebhookAvailable = len(items), q.PerPage, s.webhookAvailable()
	out.Page = max(1, min(q.Page, (len(items)+q.PerPage-1)/q.PerPage))
	start := (out.Page - 1) * q.PerPage
	out.Items = items[start:min(start+q.PerPage, len(items))]
	return out, nil
}
