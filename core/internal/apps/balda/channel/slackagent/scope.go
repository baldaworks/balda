package slackagent

import (
	"context"
	"net/http"
	"net/url"
	"strings"

	"github.com/baldaworks/balda/core/internal/apps/balda/commandcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliverycmd"
)

// ConnectionScope is installed only after auth.test has verified this workspace.
type ConnectionScope struct {
	Authorize              func(context.Context, deliverycmd.Locator, string) (commandcmd.Access, error)
	IntegrationID          string
	TeamID                 string
	IncludePrivateChannels bool
	Client                 *Client
	Resolve                func(context.Context, deliverycmd.Locator) (deliverycmd.Locator, error)
}

// admit runs after signature verification and before invitation, chat, stop
// or command handling. Neither the workspace nor the UUID comes from the URL.
func (s *ConnectionScope) admit(w http.ResponseWriter, parent context.Context, loc *deliverycmd.Locator) bool {
	address, ok, err := DecodeLocator(*loc)
	if err != nil || !ok || address.TeamID != s.TeamID || s.IntegrationID == "" {
		http.Error(w, "forbidden", http.StatusForbidden)
		return false
	}
	ctx, cancel := context.WithTimeout(parent, commandProcessingTimeout)
	defer cancel()
	if !s.IncludePrivateChannels && !strings.HasPrefix(address.ConversationID, "D") {
		public, known := s.Client.publicChannel(ctx, address.ConversationID)
		if !known {
			http.Error(w, "channel unavailable", http.StatusServiceUnavailable)
			return false
		}
		if !public {
			w.WriteHeader(http.StatusOK)
			return false
		}
	}
	loc.IntegrationID = s.IntegrationID
	resolved, err := s.Resolve(ctx, *loc)
	if err != nil || resolved.SessionID == "" || resolved.IntegrationID != s.IntegrationID {
		http.Error(w, "session unavailable", http.StatusServiceUnavailable)
		return false
	}
	loc.SessionID = resolved.SessionID
	return true
}

// A C-prefixed Slack conversation can be private. Missing metadata must
// never turn a private conversation into a public one.
func (c *Client) publicChannel(ctx context.Context, id string) (public, known bool) {
	if strings.HasPrefix(id, "G") {
		return false, true
	}
	var result struct {
		OK      bool `json:"ok"`
		Channel struct {
			ID      string `json:"id"`
			Private *bool  `json:"is_private"`
		} `json:"channel"`
	}
	err := c.getJSON(ctx, "conversations.info", url.Values{"channel": {id}}, &result)
	if err != nil || !result.OK || result.Channel.ID != id || result.Channel.Private == nil {
		return false, false
	}
	return !*result.Channel.Private, true
}

func (s *ConnectionScope) access(w http.ResponseWriter, ctx context.Context, loc deliverycmd.Locator, principal string) (commandcmd.Access, bool) {
	access, err := s.Authorize(ctx, loc, strings.TrimPrefix(principal, ChannelType+":"))
	if err != nil {
		http.Error(w, "temporarily unavailable", http.StatusServiceUnavailable)
		return commandcmd.Access{}, false
	}
	if !access.SessionCommands {
		http.Error(w, "forbidden", http.StatusForbidden)
		return commandcmd.Access{}, false
	}
	return access, true
}
