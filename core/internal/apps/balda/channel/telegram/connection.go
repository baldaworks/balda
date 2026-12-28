package telegram

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"

	"github.com/baldaworks/balda/core/internal/apps/balda/deliverycmd"
	"github.com/tgbotkit/client"
)

const (
	ModePolling = "polling"
	ModeWebhook = "webhook"
)

var (
	ErrConfiguration  = errors.New("invalid Telegram connection settings")
	ErrForeignWebhook = errors.New("telegram webhook belongs to another endpoint")
	ErrRegistration   = errors.New("telegram webhook registration failed")
	ErrIdentity       = errors.New("telegram bot identity unavailable or changed")
)

// ChatFilters apply to all event types, independently of bot activation.
type ChatFilters struct {
	Direct bool `json:"direct"`
	Groups bool `json:"groups"`
}

// Settings is safe to persist without the bot token or webhook secret.
type Settings struct {
	ChatFilters
	Mode        string `json:"mode"`
	Formatting  string `json:"formatting"`
	PlanUpdates bool   `json:"plan_updates"`
}

// ParseSettings defaults missing filters independently. Explicit false values
// survive disabling, re-enabling and changes between webhook and polling.
func ParseSettings(raw, callbackURL string) (Settings, error) {
	mode := ModePolling
	if validWebhookURL(callbackURL) {
		mode = ModeWebhook
	}
	settings := Settings{Mode: mode, ChatFilters: ChatFilters{Direct: true, Groups: true}, PlanUpdates: true}
	if !strings.HasPrefix(strings.TrimSpace(raw), "{") || json.Unmarshal([]byte(raw), &settings) != nil ||
		settings.Mode != ModePolling && settings.Mode != ModeWebhook ||
		settings.Mode == ModeWebhook && !validWebhookURL(callbackURL) {
		return Settings{}, ErrConfiguration
	}
	if _, err := ValidateFormattingMode(settings.Formatting); err != nil {
		return Settings{}, ErrConfiguration
	}
	return settings, nil
}

func validWebhookURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.Fragment == "" && u.RawQuery == ""
}

// PrepareReceiver checks remote ownership before replacing a registration.
// PriorURL may only come from this connection's recorded import mapping.
func PrepareReceiver(ctx context.Context, api client.ClientWithResponsesInterface, mode, callbackURL, priorURL string) error {
	if mode != ModePolling && mode != ModeWebhook || mode == ModeWebhook && !validWebhookURL(callbackURL) {
		return ErrConfiguration
	}
	info, err := api.GetWebhookInfoWithResponse(ctx)
	if err != nil || info == nil || info.JSON200 == nil || !bool(info.JSON200.Ok) {
		return ErrRegistration
	}
	current := info.JSON200.Result.Url
	if current == "" {
		return nil
	}
	if current != callbackURL && current != priorURL {
		return ErrForeignWebhook
	}
	if mode == ModeWebhook {
		return nil
	}
	drop := false
	removed, err := api.DeleteWebhookWithResponse(ctx, client.DeleteWebhookJSONRequestBody{DropPendingUpdates: &drop})
	if err != nil || removed == nil || removed.JSON200 == nil || !bool(removed.JSON200.Ok) || !removed.JSON200.Result {
		return ErrRegistration
	}
	return nil
}

// NewManagedAdapter binds one verified bot to its event and delivery adapter.
func NewManagedAdapter(id string, settings Settings, params AdapterParams) (*Adapter, error) {
	if strings.TrimSpace(id) == "" {
		return nil, ErrConfiguration
	}
	params.PlanUpdatesEnabled = settings.PlanUpdates
	a := NewAdapter(params)
	a.integrationID = id
	a.filters = settings.ChatFilters
	return a, nil
}

func (a *Adapter) accepts(chatType string) bool {
	if a.integrationID == "" {
		return true
	}
	switch chatType {
	case chatTypePrivate:
		return a.filters.Direct
	case "group", "supergroup":
		return a.filters.Groups
	default:
		return false
	}
}

func (a *Adapter) locator(chatID int64, topic int) deliverycmd.Locator {
	loc := NewLocator(chatID, topic)
	loc.IntegrationID = a.integrationID
	return loc
}
