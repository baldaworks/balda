//go:build integration

package zulipfx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/auth"
	"github.com/baldaworks/balda/core/internal/apps/balda/channel/zulip"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliverycmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/httpfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/integrationcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/integrationruntime"
	"github.com/baldaworks/balda/core/internal/apps/balda/turncmd"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

type zulipRecords []integrationcmd.Record

func (r zulipRecords) List(context.Context) ([]integrationcmd.Record, error) { return r, nil }
func (r zulipRecords) Get(_ context.Context, id integrationcmd.ID) (integrationcmd.Record, error) {
	for _, rec := range r {
		if rec.ID == id {
			return rec, nil
		}
	}
	return integrationcmd.Record{}, integrationcmd.ErrUnavailable
}

type inboundSink struct {
	messages []zulip.InboundMessage
	commands []zulip.InboundCommand
}

func (p *inboundSink) ProcessInbound(_ context.Context, msg zulip.InboundMessage) (turncmd.InboundSettlement, error) {
	p.messages = append(p.messages, msg)
	return turncmd.InboundSettlement{Outcome: turncmd.InboundTerminal}, nil
}
func (p *inboundSink) HandleCommand(_ context.Context, cmd zulip.InboundCommand) error {
	p.commands = append(p.commands, cmd)
	return nil
}
func (p *inboundSink) HandleUnsupportedCommand(context.Context, zulip.InboundCommand) error {
	return errors.New("unsupported command")
}

func testRealm(t *testing.T, id integrationcmd.ID, email string, reply int) integrationcmd.Record {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, key, ok := r.BasicAuth()
		if !ok || user != email || key != "key-"+email {
			t.Error("wrong REST credentials")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/v1/users/me":
			_, _ = fmt.Fprintf(w, `{"result":"success","user_id":7,"email":%q,"is_active":true,"is_bot":true}`, email)
		case "/api/v1/messages":
			if r.FormValue("content") != email {
				t.Error("reply crossed servers")
			}
			switch r.FormValue("type") {
			case "stream":
				if r.FormValue("to") != "42" || r.FormValue("topic") != "ops" {
					t.Error("wrong topic")
				}
			case "direct":
				if r.FormValue("to") != "[8]" {
					t.Error("wrong DM")
				}
			default:
				t.Error("unknown destination")
			}
			_, _ = fmt.Fprintf(w, `{"result":"success","id":%d}`, reply)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	raw, err := json.Marshal(Settings{ServerURL: server.URL, BotEmail: email})
	require.NoError(t, err)
	return integrationcmd.Record{Revision: integrationcmd.Revision{ID: id, Version: 1}, ChannelType: zulip.ChannelType,
		AccountKey: server.URL + "#7", DisplayName: email, Enabled: true, SettingsJSON: string(raw)}
}

func TestManagedZulipRealms(t *testing.T) {
	ctx := t.Context()
	first := testRealm(t, "9fb0cf11-9856-4c6a-b3d3-0d69b4ce29cb", "one@example.test", 501)
	second := testRealm(t, "58fd14bd-d547-4054-8b1a-07b0863082a7", "two@example.test", 502)
	store := zulipRecords{first, second}
	for _, r := range store {
		var options integrationcmd.Options
		require.NoError(t, json.Unmarshal([]byte(r.SettingsJSON), &options))
		account, err := VerifyAccount(ctx, options, map[string]string{"api_key": "key-" + r.DisplayName})
		require.NoError(t, err)
		require.Equal(t, r.AccountKey, account)
	}
	sink := &inboundSink{}
	channels := auth.NewBindingChannels(nil)
	factory := ManagedFactory(func(_ context.Context, r integrationcmd.Record) (Connection, error) {
		return Connection{APIKey: "key-" + r.DisplayName, WebhookToken: "hook-" + r.DisplayName, Processor: sink, Channels: channels, Logger: zerolog.Nop()}, nil
	})
	mismatch := first
	mismatch.AccountKey = second.AccountKey
	_, err := factory.Open(ctx, mismatch, nil)
	require.ErrorIs(t, err, integrationcmd.ErrIdentity)
	runtime, err := integrationruntime.New(store, []integrationruntime.Factory{factory})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, runtime.Stop(context.Background())) })
	require.NoError(t, runtime.Prepare(ctx))
	registry, err := httpfx.NewRegistry("/base")
	require.NoError(t, err)
	require.NoError(t, registry.SetGateway("zulip", runtime))
	require.NoError(t, runtime.Start(ctx))
	handler := registry.Handler()
	callback := func(rec integrationcmd.Record, bot, secret, kind, content string, want int) {
		t.Helper()
		body := fmt.Sprintf(`{"bot_email":%q,"token":%q,"message":{"id":15,"sender_id":8,"sender_email":"user@example.test","content":%q,"type":%q,"stream_id":42,"subject":"ops"}}`, bot, secret, content, kind)
		r := httptest.NewRequest(http.MethodPost, "/base/gateway/zulip/"+string(rec.ID), strings.NewReader(body))
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		require.Equal(t, want, w.Code)
	}
	verify := func(rec integrationcmd.Record, kind string, reply int) deliverycmd.Locator {
		t.Helper()
		before := len(sink.messages)
		callback(rec, rec.DisplayName, "hook-"+rec.DisplayName, kind, "hello", 200)
		require.Len(t, sink.messages, before+1)
		msg := sink.messages[before]
		require.Equal(t, string(rec.ID), msg.Locator.IntegrationID)
		require.Equal(t, kind == "private", msg.Direct)
		result, err := runtime.Deliver(ctx, msg.Locator, deliverycmd.Operation{Kind: deliverycmd.OperationAgentReply, Text: rec.DisplayName})
		require.NoError(t, err)
		require.Equal(t, strconv.Itoa(reply), result.ProviderMessageID)
		return msg.Locator
	}
	for i, rec := range store {
		require.Eventually(t, func() bool {
			status, ok := runtime.Status(rec.ID)
			return ok && status.Phase == integrationcmd.Connected
		}, 4*time.Second, 5*time.Millisecond)
		other := store[1-i]
		callback(rec, other.DisplayName, "hook-"+rec.DisplayName, "private", "hello", 401)
		callback(rec, rec.DisplayName, "hook-"+other.DisplayName, "stream", "hello", 401)
		callback(rec, rec.DisplayName, "hook-"+rec.DisplayName, "private", "/status", 200)
		require.Len(t, sink.commands, i+1)
		require.Equal(t, string(rec.ID), sink.commands[i].Locator.IntegrationID)
	}
	require.Empty(t, sink.messages)
	var old deliverycmd.Locator
	for _, kind := range []string{"stream", "private"} {
		old = verify(first, kind, 501)
		other := verify(second, kind, 502)
		require.Equal(t, old.AddressKey, other.AddressKey)
		require.NotEqual(t, old.ScopedKey("15"), other.ScopedKey("15"))
	}
	require.NoError(t, runtime.Disable(integrationcmd.Revision{ID: first.ID, Version: 2}))
	callback(first, first.DisplayName, "hook-"+first.DisplayName, "private", "hi", 404)
	_, err = runtime.Deliver(ctx, old, deliverycmd.Operation{Kind: deliverycmd.OperationPlain, Text: "stale"})
	require.Error(t, err)
	verify(second, "stream", 502)
}

func (zulipRecords) OriginalRoutes(context.Context) ([]integrationcmd.OriginalRoute, error) {
	return nil, nil
}
func (zulipRecords) ConfirmCallback(context.Context, integrationcmd.ID, string) error {
	return integrationcmd.ErrConflict
}
