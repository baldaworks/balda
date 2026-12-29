package integrations

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/url"
	"slices"
	"strings"

	"github.com/baldaworks/balda/core/internal/apps/balda/integrationcmd"
)

const (
	modePolling    = "polling"
	modeWebhook    = "webhook"
	mattermostType = "mattermost"
)

type storedOptions struct {
	integrationcmd.Options
	PreviousURL string `json:"previous_url,omitempty"`
}

// CheckOutboundRecord checks persisted settings before opening a receiver.
func CheckOutboundRecord(r integrationcmd.Record) error {
	var options integrationcmd.Options
	if err := json.Unmarshal([]byte(r.SettingsJSON), &options); err != nil {
		return integrationcmd.ErrUnavailable
	}
	return checkOutbound(r.ChannelType, options)
}

func checkOutbound(channel string, options integrationcmd.Options) error {
	switch channel {
	case "telegram":
		if options.Mode == "" || options.Mode == modePolling {
			return nil
		}
		return field("mode", "callbacks_disabled")
	case mattermostType:
		if options.CommandsEnabled == nil || !*options.CommandsEnabled {
			return nil
		}
		return field("commands_enabled", "callbacks_disabled")
	default:
		return field("channel_type", "callbacks_disabled")
	}
}

func (s *Service) webhookAvailable() bool {
	parsed, err := url.Parse(s.gateway)
	return err == nil && parsed.Scheme == "https" && parsed.Hostname() != "" && parsed.User == nil
}

func (s *Service) normalize(ctx context.Context, r integrationcmd.Record, in integrationcmd.Input) (storedOptions, map[string]string, error) {
	var saved storedOptions
	o := in.Options
	if s.gateway == "" {
		if err := checkOutbound(r.ChannelType, o); err != nil {
			return saved, nil, err
		}
	}
	keys := map[string]string{}
	if in.Expected.ID != "" {
		if json.Unmarshal([]byte(r.SettingsJSON), &saved) != nil {
			return saved, nil, integrationcmd.ErrUnavailable
		}
		if saved.ServerURL != "" && strings.TrimSpace(o.ServerURL) != saved.ServerURL {
			return saved, nil, field("server_url", "immutable")
		}
		var err error
		keys, err = s.savedKeys(ctx, r.Revision)
		if err != nil {
			return saved, nil, err
		}
	}
	for purpose, secret := range in.Secrets {
		value := strings.TrimSpace(secret)
		if value == "" {
			continue
		}
		if len(value) > 8192 || strings.ContainsAny(value, "\r\n\x00") {
			return saved, nil, field(purpose, "invalid")
		}
		keys[purpose] = value
	}
	var required, allowed []string
	switch r.ChannelType {
	case "telegram":
		if o.Mode == "" {
			o.Mode = modePolling
			if s.webhookAvailable() {
				o.Mode = modeWebhook
			}
		}
		if o.Mode != modePolling && o.Mode != modeWebhook {
			return saved, nil, field("mode", "invalid")
		}
		if o.Mode == modeWebhook {
			if !s.webhookAvailable() {
				return saved, nil, field("mode", "https_required")
			}
			if keys["auth_token"] == "" {
				var secret [32]byte
				if _, err := rand.Read(secret[:]); err != nil {
					return saved, nil, integrationcmd.ErrUnavailable
				}
				keys["auth_token"] = base64.RawURLEncoding.EncodeToString(secret[:])
			}
			if len(keys["auth_token"]) > 256 || strings.Trim(keys["auth_token"], "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789_-") != "" {
				return saved, nil, field("auth_token", "invalid")
			}
		}
		required = []string{"token"}
		allowed = []string{"auth_token"}
		saved.Options = integrationcmd.Options{Mode: o.Mode, Direct: withDefault(o.Direct, true), Groups: withDefault(o.Groups, true), Formatting: o.Formatting, PlanUpdates: withDefault(o.PlanUpdates, true)}
	case "slackagent":
		required = []string{"bot_token", "signing_secret"}
		saved.Options = integrationcmd.Options{IncludePrivateChannels: withDefault(o.IncludePrivateChannels, false), EnableStreaming: withDefault(o.EnableStreaming, false), SuggestedPrompts: withDefault(o.SuggestedPrompts, false)}
	case mattermostType, "zulip":
		endpoint, err := url.Parse(strings.TrimSpace(o.ServerURL))
		if err != nil || endpoint.Hostname() == "" || endpoint.Scheme != "https" && endpoint.Scheme != "http" || endpoint.User != nil || endpoint.RawQuery != "" || endpoint.ForceQuery || endpoint.Fragment != "" {
			return saved, nil, field("server_url", "invalid")
		}
		endpoint.Host = strings.ToLower(endpoint.Host)
		server := strings.TrimRight(endpoint.String(), "/")
		if r.ChannelType == mattermostType {
			required = []string{"token"}
			allowed = []string{"commands_token"}
			if o.CommandsEnabled != nil && *o.CommandsEnabled {
				required = append(required, "commands_token")
			}
			if strings.TrimSpace(o.BotUserID) == "" {
				return saved, nil, field("bot_user_id", "required")
			}
			if strings.TrimSpace(o.BotUsername) == "" {
				return saved, nil, field("bot_username", "required")
			}
			saved.Options = integrationcmd.Options{ServerURL: server, BotUserID: strings.TrimSpace(o.BotUserID), BotUsername: strings.TrimSpace(o.BotUsername), CommandsEnabled: withDefault(o.CommandsEnabled, false)}
		} else {
			required = []string{"api_key", "webhook_token"}
			if strings.TrimSpace(o.BotEmail) == "" {
				return saved, nil, field("bot_email", "required")
			}
			saved.Options = integrationcmd.Options{ServerURL: server, BotEmail: strings.TrimSpace(o.BotEmail)}
		}
	default:
		return saved, nil, field("channel_type", "invalid")
	}
	for _, purpose := range required {
		if keys[purpose] == "" {
			return saved, nil, field(purpose, "required")
		}
	}
	for purpose := range keys {
		if !slices.Contains(required, purpose) && !slices.Contains(allowed, purpose) {
			return saved, nil, field("credentials", "inapplicable")
		}
	}
	return saved, keys, nil
}

func withDefault(value *bool, fallback bool) *bool {
	if value == nil {
		return &fallback
	}
	return value
}

func (s *Service) savedKeys(ctx context.Context, rev integrationcmd.Revision) (map[string]string, error) {
	keys := make(map[string]string)
	frames, err := s.store.CredentialsFor(ctx, rev)
	if err != nil {
		return nil, err
	}
	if len(frames) == 0 {
		return nil, integrationcmd.ErrConflict
	}
	for _, frame := range frames {
		raw, err := s.credentials.Open(frame)
		if err != nil {
			return nil, integrationcmd.ErrUnavailable
		}
		keys[frame.Purpose] = string(raw)
		clear(raw)
	}
	return keys, nil
}
