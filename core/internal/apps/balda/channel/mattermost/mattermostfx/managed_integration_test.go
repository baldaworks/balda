//go:build integration

package mattermostfx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/auth"
	"github.com/baldaworks/balda/core/internal/apps/balda/channel/mattermost"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliverycmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/integrationcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/integrationruntime"
	"github.com/baldaworks/balda/core/internal/apps/balda/turncmd"
	"github.com/gorilla/websocket"
	"github.com/rs/zerolog"
)

type mmSink struct {
	messages chan mattermost.InboundMessage
	commands chan mattermost.InboundCommand
}

func (s mmSink) ProcessInbound(_ context.Context, msg mattermost.InboundMessage) (turncmd.InboundSettlement, error) {
	s.messages <- msg
	return turncmd.InboundSettlement{Outcome: turncmd.InboundTerminal}, nil
}
func (s mmSink) HandleCommand(_ context.Context, cmd mattermost.InboundCommand) error {
	s.commands <- cmd
	return nil
}
func (s mmSink) HandleUnsupportedCommand(context.Context, mattermost.InboundCommand) error {
	return errors.New("unexpected command")
}
func (s mmSink) Supports(channel, name string) bool {
	return channel == mattermost.ChannelType && name == "status"
}

func receive[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case x := <-ch:
		return x
	case <-time.After(12 * time.Second):
		t.Fatal("Mattermost event timeout")
	}
	var zero T
	return zero
}

func postFrame(t *testing.T, ws *websocket.Conn, kind, text string) {
	t.Helper()
	raw, err := json.Marshal(mattermost.Post{ID: "post", ChannelID: "shared", UserID: "human", Message: text})
	if err != nil {
		t.Fatal(err)
	}
	err = ws.WriteJSON(map[string]any{"event": "posted", "data": map[string]string{
		"post": string(raw), "channel_type": kind, "team_id": "team", "sender_name": "human",
	}})
	if err != nil {
		t.Fatal(err)
	}
}

func TestManagedMattermostReconnect(t *testing.T) {
	ctx := t.Context()
	firstCtx, cancelFirst := context.WithCancel(ctx)
	defer cancelFirst()
	reconnecting := make(chan struct{})
	var attempts atomic.Int32
	sockets := map[string]chan *websocket.Conn{"one": make(chan *websocket.Conn, 3), "two": make(chan *websocket.Conn, 3)}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bot := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if sockets[bot] == nil {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/v4/users/me":
			_, _ = fmt.Fprintf(w, `{"id":%q,"username":%q,"is_bot":true}`, bot, bot)
		case "/api/v4/websocket":
			if bot == "one" && attempts.Add(1) == 3 {
				close(reconnecting)
				select {
				case <-firstCtx.Done():
				case <-r.Context().Done():
					return
				case <-time.After(15 * time.Second):
					return
				}
			}
			var upgrader websocket.Upgrader
			conn, err := upgrader.Upgrade(w, r, nil)
			if err != nil {
				t.Error(err)
				return
			}
			sockets[bot] <- conn
		case "/api/v4/channels/shared":
			_, _ = fmt.Fprint(w, `{"id":"shared","type":"D"}`)
		case "/api/v4/posts":
			var post mattermost.Post
			if err := json.NewDecoder(r.Body).Decode(&post); err != nil || post.ChannelID != "shared" || post.RootID != "post" {
				t.Error("wrong thread")
			}
			_, _ = fmt.Fprintf(w, `{"id":%q}`, "reply-"+bot)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	opts := integrationcmd.Options{ServerURL: server.URL, BotUserID: "one", BotUsername: "one"}
	if key, err := VerifyAccount(ctx, opts, map[string]string{"token": "one"}); err != nil || key != server.URL+"#one" || attempts.Load() != 0 {
		t.Fatalf("probe opened a receiver or returned the wrong account: %v", err)
	}
	if _, err := VerifyAccount(ctx, opts, map[string]string{"token": "two"}); !errors.Is(err, integrationcmd.ErrIdentity) {
		t.Fatalf("accepted a different bot: %v", err)
	}

	sink := mmSink{messages: make(chan mattermost.InboundMessage, 8), commands: make(chan mattermost.InboundCommand, 8)}
	channels := auth.NewBindingChannels(nil)
	const a = "7b15c5d8-1252-4859-9cd9-0bce506fdcad"
	const b = "d3bfc36c-8304-4d72-9e9a-599a124a147b"
	factory := ManagedFactory(func(_ context.Context, r integrationcmd.Record) (Connection, error) {
		return Connection{Token: r.DisplayName, CommandsToken: "slash-" + r.DisplayName, Processor: sink, Commands: sink, Channels: channels, Logger: zerolog.Nop()}, nil
	})
	open := func(id, bot string, commands bool, ready <-chan struct{}) integrationruntime.Client {
		t.Helper()
		raw, err := json.Marshal(Settings{ServerURL: server.URL, BotUserID: bot, BotUsername: bot, CommandsEnabled: commands})
		if err != nil {
			t.Fatal(err)
		}
		lifetime := ctx
		if id == a {
			lifetime = firstCtx
		}
		live, err := factory.Open(lifetime, integrationcmd.Record{
			Revision: integrationcmd.Revision{ID: integrationcmd.ID(id), Version: 1}, ChannelType: mattermost.ChannelType,
			AccountKey: server.URL + "#" + bot, SettingsJSON: string(raw), DisplayName: bot,
		}, ready)
		if err != nil {
			t.Fatal(err)
		}
		return live
	}
	ready := make(chan struct{})
	one := open(a, "one", false, ready)
	t.Cleanup(func() {
		if one.Close != nil {
			one.Close()
		}
	})
	two := open(b, "two", true, ready)
	defer two.Close()
	if len(one.Callbacks) != 0 || len(two.Callbacks) != 1 {
		t.Fatal("wrong command exposure")
	}
	ws1, ws2 := receive(t, sockets["one"]), receive(t, sockets["two"])
	defer func() { _ = ws1.Close(); _ = ws2.Close() }()
	postFrame(t, ws1, "D", "hi")
	select {
	case <-sink.messages:
		t.Fatal("received before admission")
	case <-time.After(30 * time.Millisecond):
	}
	close(ready)
	assertReply := func(live integrationruntime.Client, id, bot string, direct bool) {
		t.Helper()
		msg := receive(t, sink.messages)
		if msg.Locator.IntegrationID != id || msg.Direct != direct || msg.Text != "hi" {
			t.Fatalf("wrong inbound %+v", msg)
		}
		op := deliverycmd.Operation{Kind: deliverycmd.OperationAgentReply, Text: "answer"}
		result, err := live.Adapter.Deliver(ctx, msg.Locator, op)
		if err != nil || result.ProviderMessageID != "reply-"+bot {
			t.Fatalf("wrong bot for reply: %v, %v", result, err)
		}
		loc := msg.Locator
		loc.IntegrationID = ""
		if _, err := live.Adapter.Deliver(ctx, loc, op); err == nil {
			t.Fatal("unscoped delivery")
		}
	}
	assertReply(one, a, "one", true)
	_ = ws1.Close()
	postFrame(t, ws2, "O", "@two hi")
	assertReply(two, b, "two", false)
	for token, want := range map[string]int{"slash-one": http.StatusUnauthorized, "slash-two": http.StatusOK} {
		r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader("command=%2Fstatus&user_id=human&channel_id=shared&token="+token))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		two.Callbacks["commands"].ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("slash status %d, want %d", w.Code, want)
		}
	}
	if cmd := receive(t, sink.commands); cmd.Locator.IntegrationID != b || cmd.Command != "status" {
		t.Fatal("slash command routed to wrong bot")
	}
	reconnected := receive(t, sockets["one"])
	postFrame(t, reconnected, "O", "@one hi")
	assertReply(one, a, "one", false)
	_ = reconnected.Close()
	receive(t, reconnecting)
	cancelFirst()
	one.Close()
	one.Close = nil
	// A late upgrade must be closed by the cancelled lifetime.
	late := receive(t, sockets["one"])
	defer func() { _ = late.Close() }()
	if err := late.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := late.ReadMessage(); err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("late socket survived disable: %v", err)
	}
	select {
	case <-one.Done:
	default:
		t.Fatal("receiver stayed alive after shutdown")
	}
	if _, ok := channels.Get(a); ok {
		t.Fatal("stale identity")
	}
	postFrame(t, ws2, "D", "hi")
	assertReply(two, b, "two", true)
	postFrame(t, ws2, "D", "/status")
	if cmd := receive(t, sink.commands); cmd.Locator.IntegrationID != b || cmd.PostID != "post" {
		t.Fatal("websocket command routing")
	}
}
