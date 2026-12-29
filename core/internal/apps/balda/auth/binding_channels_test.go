//go:build unit || (!integration && !e2e)

package auth

import (
	"context"
	"errors"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
)

func TestBindingChannelsIdentityRecovery(t *testing.T) {
	t.Parallel()
	registry := NewBindingChannels([]string{ChannelTelegram, ChannelSlack})
	telegram := usercmd.BindingChannel{Integration: usercmd.BindingIntegration{ChannelType: ChannelTelegram, Key: "123"}, BotUsername: "verified_bot"}
	if err := registry.Register(telegram); err != nil {
		t.Fatal(err)
	}
	if got, err := registry.Refresh(t.Context(), ChannelTelegram); err != nil || got.BotUsername != telegram.BotUsername {
		t.Fatalf("started Telegram identity = %+v: %v", got, err)
	}
	slack := usercmd.BindingChannel{Integration: usercmd.BindingIntegration{ChannelType: ChannelSlack, Key: "T1:U1"}}
	unavailable := errors.New("provider unavailable")
	resolveError := error(nil)
	if err := registry.RegisterResolver(ChannelSlack, func(context.Context) (usercmd.BindingChannel, error) { return slack, resolveError }); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Refresh(t.Context(), ChannelSlack); err != nil {
		t.Fatal(err)
	}
	resolveError = unavailable
	if _, err := registry.Refresh(t.Context(), ChannelSlack); !errors.Is(err, unavailable) {
		t.Fatalf("failed lookup = %v", err)
	}
	if info, _ := registry.Get(ChannelSlack); info.Integration.Key != "" {
		t.Fatal("failed identity lookup left issuance available")
	}
	resolveError = nil
	slack.Integration.ChannelType = ChannelTelegram
	if _, err := registry.Refresh(t.Context(), ChannelSlack); !errors.Is(err, usercmd.ErrBindingInvitationScope) {
		t.Fatalf("wrong adapter scope = %v", err)
	}
	slack.Integration.ChannelType = ChannelSlack
	if got, err := registry.Refresh(t.Context(), ChannelSlack); err != nil || got.Integration.Key != "T1:U1" {
		t.Fatalf("identity recovery = %+v: %v", got, err)
	}
}

func TestBindingChannelsLiveSelection(t *testing.T) {
	r := NewBindingChannels(nil)
	a := usercmd.BindingChannel{Integration: usercmd.BindingIntegration{ChannelType: ChannelTelegram, Key: "42", IntegrationID: "02c6074d-6a2e-4ade-afd1-52ce2d229ed0"}}
	b := usercmd.BindingChannel{Integration: usercmd.BindingIntegration{ChannelType: ChannelTelegram, Key: "43", IntegrationID: "999263c9-9b22-410b-b02c-b66159780d50"}}
	for _, channel := range []usercmd.BindingChannel{b, a} {
		if err := r.Register(channel); err != nil {
			t.Fatal(err)
		}
	}
	if _, ok := r.Get(ChannelTelegram); ok {
		t.Fatal("selected an ambiguous bot")
	}
	if got := r.List(); len(got) != 2 || got[0] != a || got[1] != b {
		t.Fatalf("live choices = %+v", got)
	}
	if got, err := r.Refresh(t.Context(), a.Integration.IntegrationID); err != nil || got != a {
		t.Fatalf("specific choice = %+v, %v", got, err)
	}
	wrong := a
	wrong.Integration.Key = b.Integration.Key
	if err := r.Register(wrong); !errors.Is(err, usercmd.ErrBindingInvitationScope) {
		t.Fatalf("swapped identity = %v", err)
	}
	r.Unregister(a.Integration)
	if _, ok := r.Get(a.Integration.IntegrationID); ok {
		t.Fatal("removed instance is still available")
	}
	if got, ok := r.Get(ChannelTelegram); !ok || got != b {
		t.Fatalf("remaining option = %+v", got)
	}
}

func TestVerifiedSubjectScopes(t *testing.T) {
	for _, tt := range []struct{ channel, key, want string }{
		{ChannelSlack, "T1:U2", "T1"},
		{ChannelMattermost, "https://ONE.example/#id", "https://one.example"},
		{ChannelZulip, "https://two.example#3", "https://two.example"},
		{ChannelTelegram, "42", "global"},
		{ChannelZulip, "3", ""},
		{ChannelSlack, "T1", ""},
	} {
		i := usercmd.BindingIntegration{IntegrationID: "02c6074d-6a2e-4ade-afd1-52ce2d229ed0", ChannelType: tt.channel, Key: tt.key}
		if got, err := verifiedSubjectScope(i); got != tt.want || (err != nil) != (tt.want == "") {
			t.Fatalf("%s scope = %q, %v", tt.channel, got, err)
		}
	}
}
