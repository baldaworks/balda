//go:build integration

package slackagentfx

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/auth"
	"github.com/baldaworks/balda/core/internal/apps/balda/channel/slackagent"
	"github.com/baldaworks/balda/core/internal/apps/balda/chatapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/commandcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliverycmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/integrationcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/integrationruntime"
	"github.com/rs/zerolog"
)

type managedIngress struct {
	chats    []chatapp.Request
	commands []commandcmd.Request
}

func (m *managedIngress) HandleChat(_ context.Context, r chatapp.Request) (chatapp.Result, error) {
	m.chats = append(m.chats, r)
	return chatapp.Result{}, nil
}
func (m *managedIngress) PublishCommand(_ context.Context, r commandcmd.Request) error {
	m.commands = append(m.commands, r)
	return nil
}
func signedCallback(t *testing.T, h http.Handler, secret, body string, want int) {
	t.Helper()
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = fmt.Fprintf(mac, "v0:%s:%s", ts, body)
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	req.Header.Set("X-Slack-Request-Timestamp", ts)
	req.Header.Set("X-Slack-Signature", fmt.Sprintf("v0=%x", mac.Sum(nil)))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != want {
		t.Fatalf("callback returned %d, want %d", w.Code, want)
	}
}

func TestManagedSlackApps(t *testing.T) {
	ctx := t.Context()
	const (
		a       = "9414c406-96cb-49b0-9016-ce0203565a9c"
		b       = "87204689-d69f-4555-8a83-82f00d9091af"
		event   = `{"type":"event_callback","team_id":"T1","event":{"type":"message","channel_type":"im","channel":"D1","user":"U1","text":"reply","thread_ts":"10.1","ts":"11.2"}}`
		command = "command=%2Fbalda&team_id=T1&channel_id=D1&user_id=U1&text=status"
	)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if id != a && id != b {
			t.Error("unexpected token")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/auth.test":
			_, _ = fmt.Fprintf(w, `{"ok":true,"team_id":"T1","user_id":"U%s","bot_id":"B1"}`, id)
			return
		case "/conversations.info":
			if id != b {
				t.Error("unexpected visibility lookup")
			}
			channel := r.URL.Query().Get("channel")
			if channel == "Cunknown" {
				_, _ = fmt.Fprint(w, `{"ok":false}`)
				return
			}
			_, _ = fmt.Fprintf(w, `{"ok":true,"channel":{"id":%q,"is_private":%t}}`, channel, channel == "Cprivate")
			return
		case "/chat.startStream", "/chat.postMessage":
			body, _ := io.ReadAll(r.Body)
			if (r.URL.Path == "/chat.startStream") != (id == a) || strings.Contains(string(body), "Try next:") != (id == a) || !strings.Contains(string(body), `"thread_ts":"10.1"`) {
				t.Error("incorrect reply options or thread")
			}
		case "/chat.stopStream":
			if id != a {
				t.Error("stopped wrong stream")
			}
		}
		_, _ = fmt.Fprintf(w, `{"ok":true,"ts":%q}`, id)
	}))
	defer api.Close()
	sink := &managedIngress{}
	channels := auth.NewBindingChannels(nil)
	factory := ManagedFactory(func(_ context.Context, r integrationcmd.Record) (Connection, error) {
		id := string(r.ID)
		return Connection{
			Client: slackagent.NewClientWithBaseURL(api.URL, id), SigningSecret: "secret-" + id,
			Chat: sink, Commands: sink, Channels: channels, Logger: zerolog.Nop(),
			Access: func(_ context.Context, _ deliverycmd.Locator, principal string) (auth.IntegrationAccess, error) {
				return auth.IntegrationAccess{Collaborator: principal == "T1:U1"}, nil
			},
			Resolve: func(_ context.Context, loc deliverycmd.Locator) (deliverycmd.Locator, error) {
				loc.SessionID = loc.IntegrationID + ":" + loc.AddressKey
				return loc, nil
			},
		}, nil
	})
	open := func(id, account, settings string) (integrationruntime.Client, error) {
		return factory.Open(ctx, integrationcmd.Record{Revision: integrationcmd.Revision{ID: integrationcmd.ID(id), Version: 1}, ChannelType: slackagent.ChannelType, AccountKey: account, SettingsJSON: settings}, nil)
	}
	first, err := open(a, "T1:U"+a, `{"enable_streaming":true,"suggested_prompts":true,"include_private_channels":true}`)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	if _, err := open(b, "T1:U"+a, "{}"); !errors.Is(err, integrationcmd.ErrIdentity) {
		t.Fatalf("wrong account accepted: %v", err)
	}
	second, err := open(b, "T1:U"+b, "{}")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := channels.Get(slackagent.ChannelType); ok {
		t.Fatal("ambiguous fallback")
	}
	for i, app := range []integrationruntime.Client{first, second} {
		id, other := a, b
		if i == 1 {
			id, other = b, a
		}
		for name, body := range map[string]string{"commands": command, "events": event} {
			h := app.Callbacks[name]
			signedCallback(t, h, "secret-"+other, body, 401)
			signedCallback(t, h, "secret-"+id, strings.Replace(body, "T1", "T2", 1), 403)
			signedCallback(t, h, "secret-"+id, strings.Replace(body, "U1", "U2", 1), 403)
			signedCallback(t, h, "secret-"+id, body, 200)
		}
		if len(sink.chats) != i+1 || len(sink.commands) != i+1 {
			t.Fatal("callback crossed apps")
		}
		chat, cmd := sink.chats[i], sink.commands[i]
		if !cmd.Payload.Access.Collaborator || cmd.Payload.Access.WorkspaceMember {
			t.Fatal("workspace grant survived scoped admission")
		}
		if chat.Locator.IntegrationID != id || chat.QuestionReply == nil || chat.QuestionReply.SessionID != id+":t:T1:D1:10.1" || cmd.Payload.Locator.IntegrationID != id || cmd.Payload.Locator.SessionID != id+":c:T1:D1" {
			t.Fatal("unscoped ingress")
		}
		op := deliverycmd.Operation{Kind: deliverycmd.OperationAgentReply, Text: "answer"}
		foreign := chat.Locator
		foreign.IntegrationID = other
		if _, err := app.Adapter.Deliver(ctx, foreign, op); err == nil {
			t.Fatal("accepted foreign locator")
		}
		result, err := app.Adapter.Deliver(ctx, chat.Locator, op)
		if err != nil || result.ProviderMessageID != id {
			t.Fatalf("wrong reply %v, %v", result, err)
		}
	}
	privateEvent := `{"type":"event_callback","team_id":"T1","event":{"type":"app_mention","channel":"Cprivate","user":"U1","text":"mention","ts":"10.1"}}`
	signedCallback(t, second.Callbacks["events"], "secret-"+b, privateEvent, 200)
	signedCallback(t, first.Callbacks["events"], "secret-"+a, privateEvent, 200)
	if len(sink.chats) != 3 || sink.chats[2].Locator.IntegrationID != a {
		t.Fatal("private event filter")
	}
	private := strings.Replace(command, "D1", "Cprivate", 1)
	signedCallback(t, second.Callbacks["commands"], "secret-"+b, private, 200)
	signedCallback(t, second.Callbacks["commands"], "secret-"+b, strings.Replace(command, "D1", "Cunknown", 1), 503)
	signedCallback(t, second.Callbacks["commands"], "secret-"+b, strings.Replace(command, "D1", "Cpublic", 1), 200)
	if len(sink.commands) != 3 || sink.commands[2].Payload.Locator.AddressKey != "c:T1:Cpublic" {
		t.Fatal("visibility filter")
	}
	second.Close()
	if info, ok := channels.Get(slackagent.ChannelType); !ok || info.Integration.IntegrationID != a {
		t.Fatal("wrong identity unregistered")
	}
	signedCallback(t, first.Callbacks["commands"], "secret-"+a, private, 200)
	if len(sink.commands) != 4 || sink.commands[3].Payload.Locator.IntegrationID != a {
		t.Fatal("unaffected app stopped")
	}
}
