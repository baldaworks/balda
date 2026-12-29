//go:build integration

package handlersfx

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/channel/mattermost"
	"github.com/baldaworks/balda/core/internal/apps/balda/channel/slackagent"
	"github.com/baldaworks/balda/core/internal/apps/balda/channel/telegram"
	"github.com/baldaworks/balda/core/internal/apps/balda/channel/zulip"
	"github.com/baldaworks/balda/core/internal/apps/balda/integrationcmd"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
)

type managedPeer struct {
	channel    string
	number     int
	id         integrationcmd.ID
	api        *httptest.Server
	secret     string
	deliveries chan string
	sockets    chan *websocket.Conn
	offline    atomic.Bool
}

func newManagedPeer(t *testing.T, channel string, number int) *managedPeer {
	t.Helper()
	p := &managedPeer{channel: channel, number: number, secret: fmt.Sprintf("fixture%d", number), deliveries: make(chan string, 16), sockets: make(chan *websocket.Conn, 8)}
	p.api = httptest.NewServer(http.HandlerFunc(p.serve))
	t.Cleanup(func() {
		p.api.Close()
		for len(p.sockets) > 0 {
			_ = (<-p.sockets).Close()
		}
	})
	return p
}

func (p *managedPeer) principal() string {
	if p.channel == slackagent.ChannelType {
		return "T1:U8"
	}
	return "8"
}
func (p *managedPeer) key() string {
	switch p.channel {
	case telegram.ChannelType:
		return strconv.Itoa(p.number)
	case slackagent.ChannelType:
		return fmt.Sprintf("T1:B%d", p.number)
	default:
		return p.api.URL + "#" + strconv.Itoa(p.number)
	}
}
func (p *managedPeer) scope() string {
	switch p.channel {
	case telegram.ChannelType:
		return "global"
	case slackagent.ChannelType:
		return "T1"
	default:
		return p.api.URL
	}
}
func (p *managedPeer) settings() string {
	switch p.channel {
	case telegram.ChannelType:
		return `{"mode":"webhook"}`
	case slackagent.ChannelType:
		return "{}"
	case mattermost.ChannelType:
		return fmt.Sprintf(`{"server_url":%q,"bot_user_id":"%d","bot_username":"helper","commands_enabled":true}`, p.api.URL, p.number)
	default:
		return fmt.Sprintf(`{"server_url":%q,"bot_email":"helper@example.test"}`, p.api.URL)
	}
}

func (p *managedPeer) serve(w http.ResponseWriter, r *http.Request) {
	if p.offline.Load() {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if p.channel == zulip.ChannelType {
		_, key, ok := r.BasicAuth()
		if !ok || key != p.secret {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
	}
	if (p.channel == mattermost.ChannelType || p.channel == slackagent.ChannelType) && r.Header.Get("Authorization") != "Bearer "+p.secret {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	switch strings.ToLower(path.Base(r.URL.Path)) {
	case "getme":
		_, _ = fmt.Fprintf(w, `{"ok":true,"result":{"id":%d,"is_bot":true,"first_name":"Test","username":"helperbot"}}`, p.number)
	case "getwebhookinfo":
		_, _ = fmt.Fprint(w, `{"ok":true,"result":{"url":"","has_custom_certificate":false,"pending_update_count":0}}`)
	case "setwebhook":
		_, _ = fmt.Fprint(w, `{"ok":true,"result":true}`)
	case "auth.test":
		_, _ = fmt.Fprintf(w, `{"ok":true,"team_id":"T1","user_id":"B%d","bot_id":"BOT%d"}`, p.number, p.number)
	case "me":
		if p.channel == zulip.ChannelType {
			_, _ = fmt.Fprintf(w, `{"result":"success","user_id":%d,"email":"helper@example.test","is_bot":true,"is_active":true}`, p.number)
		} else {
			_, _ = fmt.Fprintf(w, `{"id":"%d","username":"helper","is_bot":true}`, p.number)
		}
	case "websocket":
		var u websocket.Upgrader
		ws, err := u.Upgrade(w, r, nil)
		if err == nil {
			p.sockets <- ws
		}
	case "same":
		_, _ = fmt.Fprint(w, `{"type":"D","id":"same"}`)
	case "sendmessage", "chat.postmessage", "posts", "messages":
		raw, _ := io.ReadAll(r.Body)
		p.deliveries <- string(raw)
		switch p.channel {
		case telegram.ChannelType:
			_, _ = fmt.Fprint(w, `{"ok":true,"result":{"message_id":91,"date":1713221000,"chat":{"id":8,"type":"private"}}}`)
		case slackagent.ChannelType:
			_, _ = fmt.Fprint(w, `{"ok":true,"ts":"91.1"}`)
		case mattermost.ChannelType:
			_, _ = fmt.Fprint(w, `{"id":"91"}`)
		case zulip.ChannelType:
			_, _ = fmt.Fprint(w, `{"result":"success","id":91}`)
		}
	default:
		_, _ = fmt.Fprint(w, `{"ok":true}`)
	}
}

func waitManaged[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-time.After(8 * time.Second):
		t.Fatal("timed out waiting for transport")
	}
	var zero T
	return zero
}

func (p *managedPeer) send(t *testing.T, gateway http.Handler, command bool) int {
	t.Helper()
	text := "hello"
	if command {
		text = "/status"
	}
	var body string
	route := "/gateway/" + p.channel + "/" + string(p.id)
	switch p.channel {
	case telegram.ChannelType:
		entities := ""
		if command {
			entities = `,"entities":[{"type":"bot_command","offset":0,"length":7}]`
		}
		body = fmt.Sprintf(`{"update_id":%d,"message":{"message_id":5,"date":1713221000,"from":{"id":8,"first_name":"U","is_bot":false},"chat":{"id":8,"type":"private"},"message_thread_id":9,"text":%q%s}}`, time.Now().UnixNano()%1000000000, text, entities)
	case slackagent.ChannelType:
		route = "/gateway/slack/" + string(p.id)
		if command {
			route += "/commands"
			body = "command=%2Fbalda&team_id=T1&channel_id=D1&user_id=U8&text=status"
		} else {
			route += "/events"
			body = `{"type":"event_callback","team_id":"T1","event":{"type":"message","channel_type":"im","channel":"D1","user":"U8","text":"hello","ts":"10.1"}}`
		}
	case mattermost.ChannelType:
		if !command {
			ws := waitManaged(t, p.sockets)
			data, err := json.Marshal(mattermost.Post{ID: "post", ChannelID: "same", UserID: "8", Message: text})
			require.NoError(t, err)
			require.NoError(t, ws.WriteJSON(map[string]any{"event": "posted", "data": map[string]string{"channel_type": "D", "post": string(data)}}))
			p.sockets <- ws
			return http.StatusOK
		}
		route += "/commands"
		body = "command=%2Fstatus&user_id=8&channel_id=same&token=" + p.secret
	case zulip.ChannelType:
		body = fmt.Sprintf(`{"bot_email":"helper@example.test","token":%q,"message":{"id":5,"sender_id":8,"sender_email":"user@example.test","type":"stream","stream_id":42,"subject":"ops","content":%q}}`, p.secret, text)
	}
	req := httptest.NewRequest(http.MethodPost, route, strings.NewReader(body))
	req.Header.Set("X-Telegram-Bot-Api-Secret-Token", p.secret)
	if p.channel == slackagent.ChannelType {
		ts := strconv.FormatInt(time.Now().Unix(), 10)
		mac := hmac.New(sha256.New, []byte(p.secret))
		_, _ = fmt.Fprintf(mac, "v0:%s:%s", ts, body)
		req.Header.Set("X-Slack-Request-Timestamp", ts)
		req.Header.Set("X-Slack-Signature", fmt.Sprintf("v0=%x", mac.Sum(nil)))
	}
	if command {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	w := httptest.NewRecorder()
	gateway.ServeHTTP(w, req)
	return w.Code
}
