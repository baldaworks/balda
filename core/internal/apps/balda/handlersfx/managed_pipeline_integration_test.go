//go:build integration

package handlersfx

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/actorcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/actors"
	"github.com/baldaworks/balda/core/internal/apps/balda/auth"
	"github.com/baldaworks/balda/core/internal/apps/balda/channel/mattermost"
	"github.com/baldaworks/balda/core/internal/apps/balda/channel/mattermost/mattermostfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/channel/slackagent"
	"github.com/baldaworks/balda/core/internal/apps/balda/channel/slackagent/slackagentfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/channel/telegram"
	"github.com/baldaworks/balda/core/internal/apps/balda/channel/telegram/telegramfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/channel/zulip"
	"github.com/baldaworks/balda/core/internal/apps/balda/channel/zulip/zulipfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/chatapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/commandcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/commandfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/controlapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/controlcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliverycmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/httpfx"
	"github.com/baldaworks/balda/core/internal/apps/balda/ingressapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/integrationcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/integrationruntime"
	"github.com/baldaworks/balda/core/internal/apps/balda/integrations"
	"github.com/baldaworks/balda/core/internal/apps/balda/secrets"
	"github.com/baldaworks/balda/core/internal/apps/balda/session"
	"github.com/baldaworks/balda/core/internal/apps/balda/sessionmemoryapp"
	"github.com/baldaworks/balda/core/internal/apps/balda/sessionmemorycmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/state"
	"github.com/baldaworks/balda/core/internal/apps/balda/statetest"
	"github.com/baldaworks/balda/core/internal/apps/balda/tgbotkit"
	"github.com/baldaworks/balda/core/internal/apps/balda/turncmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
	"github.com/baldaworks/balda/core/sessionmemory"
	badgerstore "github.com/baldaworks/balda/core/sessionmemory/store/badger"
	"github.com/baldaworks/go-actorlayer"
	actortransport "github.com/baldaworks/go-actorlayer/transport"
	"github.com/google/uuid"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
	"github.com/tgbotkit/client"
	"github.com/tgbotkit/runtime/events"
)

type managedPipeline struct {
	opening  chan integrationcmd.ID
	release  chan struct{}
	provider state.Provider
	peers    map[integrationcmd.ID]*managedPeer
	commands *commandfx.CommandIngress
	owners   *auth.OwnerStore
	invites  *auth.BindingInvitations
	channels *auth.BindingChannels
	chat     *chatapp.Service
	receiver chan actorlayer.Envelope
	live     *integrationruntime.Manager
	gateway  http.Handler
	memory   sessionmemoryapp.ScopeResolver
	creds    *integrations.Credentials
}

func (h *managedPipeline) Dispatch(_ context.Context, env actorlayer.Envelope) (*actortransport.DispatchReceipt, error) {
	if env.To.Target != actorcmd.ActorTypeDelivery {
		h.receiver <- env
	}
	return &actortransport.DispatchReceipt{MsgID: env.ID}, nil
}

func (h *managedPipeline) ResolveLocator(ctx context.Context, loc deliverycmd.Locator) (deliverycmd.Locator, error) {
	return session.ResolveLocator(ctx, h.provider.Sessions(), loc)
}

func (h *managedPipeline) prepare(ctx context.Context, in chatapp.InboundContext) (chatapp.SessionPreparation, error) {
	loc, err := h.ResolveLocator(ctx, deliverycmd.Locator{IntegrationID: in.IntegrationID, ChannelType: in.ChannelType, AddressKey: in.AddressKey, AddressJSON: in.AddressJSON, SessionID: in.SessionID})
	if err != nil {
		return chatapp.SessionPreparation{}, err
	}
	err = h.provider.Sessions().Upsert(ctx, state.SessionRecord{IntegrationID: loc.IntegrationID, ChannelType: loc.ChannelType, AddressKey: loc.AddressKey, AddressJSON: loc.AddressJSON, SessionID: loc.SessionID, UserID: in.UserID})
	return chatapp.SessionPreparation{SessionID: loc.SessionID, Ready: err == nil, UserID: in.UserID, RuntimeSnapshotID: "snapshot-1"}, err
}

func (h *managedPipeline) factories() []integrationruntime.Factory {
	logger := zerolog.Nop()
	commands := commandcmd.NewRegistryWithAdvertisements([]commandcmd.Advertisement{
		{Transport: telegram.ChannelType, Names: []string{"status"}, Enabled: true},
		{Transport: mattermost.ChannelType, Names: []string{"status"}, Enabled: true},
	})
	prepare := ingressapp.SessionPreparerFunc(func(ctx context.Context, in ingressapp.InboundContext) (ingressapp.SessionPreparation, error) {
		out, err := h.prepare(ctx, chatapp.InboundContext(in))
		return ingressapp.SessionPreparation(out), err
	})
	confirm := func(ctx context.Context, r integrationcmd.Record, key string) error {
		return h.provider.Integrations().ConfirmOrigin(ctx, r.Revision, key, h.peers[r.ID].scope())
	}
	return []integrationruntime.Factory{
		telegramfx.ManagedFactory(func(ctx context.Context, r integrationcmd.Record) (telegramfx.Connection, error) {
			token, err := h.token(ctx, r.ID)
			if err != nil {
				return telegramfx.Connection{}, err
			}
			peer := h.peers[r.ID]
			api, err := client.NewClientWithResponses(peer.api.URL)
			return telegramfx.Connection{API: api, Token: token, Secret: token, Commands: commands, Logger: logger,
				CallbackURL: "https://test.example/gateway/telegram/" + string(r.ID),
				Confirm:     func(ctx context.Context, bot telegram.BotIdentity) error { return confirm(ctx, r, fmt.Sprint(bot.ID)) },
				Register: func(reg tgbotkit.Registry, a *telegram.Adapter, _ telegram.BotIdentity) error {
					inbound := &telegramInboundHandler{bindings: h.invites, bindingChannels: h.channels, ownerStore: h.owners, actorDispatcher: h, sessionPreparer: prepare, channel: a, logger: logger}
					reg.OnMessage(func(ctx context.Context, event *events.MessageEvent) error {
						msg, ok := a.MessageContextFromEvent(event)
						if !ok || msg.HasCommand {
							return nil
						}
						return inbound.HandleMessage(ctx, msg)
					})
					newTelegramCommandHandler(telegramCommandHandlerParams{OwnerStore: h.owners, Channel: a, CommandIngress: h.commands, Logger: logger}).Register(reg)
					return nil
				},
			}, err
		}),
		slackagentfx.ManagedFactory(func(ctx context.Context, r integrationcmd.Record) (slackagentfx.Connection, error) {
			token, err := h.token(ctx, r.ID)
			if err != nil {
				return slackagentfx.Connection{}, err
			}
			peer := h.peers[r.ID]
			return slackagentfx.Connection{Client: slackagent.NewClientWithBaseURL(peer.api.URL, token), SigningSecret: token, Chat: h.chat, Commands: h.commands, Logger: logger, Channels: h.channels, Invitations: h.invites,
				Resolve: h.ResolveLocator, Access: h.owners.AccessForIntegration,
				Confirm: func(ctx context.Context, id slackagent.BindingIdentity) error {
					return confirm(ctx, r, id.TeamID+":"+id.UserID)
				},
			}, nil
		}),
		mattermostfx.ManagedFactory(func(ctx context.Context, r integrationcmd.Record) (mattermostfx.Connection, error) {
			token, err := h.token(ctx, r.ID)
			if err != nil {
				return mattermostfx.Connection{}, err
			}
			peer := h.peers[r.ID]
			processor := newMattermostInboundHandler(mattermostInboundHandlerParams{Bindings: h.invites, BindingChannels: h.channels, OwnerStore: h.owners, Dispatcher: h, Chat: h.chat, CommandIngress: h.commands, Logger: logger})
			return mattermostfx.Connection{Processor: processor, Token: token, CommandsToken: token, Commands: commands, Logger: logger, Channels: h.channels,
				Confirm: func(ctx context.Context, user mattermost.User) error {
					return confirm(ctx, r, peer.api.URL+"#"+user.ID)
				},
			}, nil
		}),
		zulipfx.ManagedFactory(func(ctx context.Context, r integrationcmd.Record) (zulipfx.Connection, error) {
			token, err := h.token(ctx, r.ID)
			if err != nil {
				return zulipfx.Connection{}, err
			}

			processor := &zulipInboundHandler{bindings: h.invites, bindingChannels: h.channels, ownerStore: h.owners, actorDispatcher: h, sessionPreparer: prepare, commandIngress: h.commands, logger: logger}
			return zulipfx.Connection{Processor: processor, APIKey: token, WebhookToken: token, Commands: commands, Logger: logger, Channels: h.channels,
				Confirm: func(ctx context.Context, bot zulip.BindingIdentity) error {
					return confirm(ctx, r, fmt.Sprintf("%s#%d", bot.RealmURL, bot.UserID))
				},
			}, nil
		}),
	}
}

func (h *managedPipeline) grant(t *testing.T, p *managedPeer) {
	t.Helper()
	ctx := t.Context()
	target, found, err := h.provider.Users().GetUser(ctx, "operator")
	require.NoError(t, err)
	require.True(t, found)
	integration := usercmd.BindingIntegration{IntegrationID: string(p.id), ChannelType: p.channel, Key: p.key()}
	invitation, err := h.invites.Issue(ctx, usercmd.InvitationActor{UserID: "issuer", SessionID: "browser"}, target.ID, target.Version, integration, false)
	require.NoError(t, err)
	_, err = h.invites.Consume(ctx, usercmd.BindingProof{Integration: integration, Principal: p.principal(), Direct: true, Payload: invitation.Payload,
		Locator: deliverycmd.Locator{ChannelType: p.channel, IntegrationID: string(p.id), SessionID: "direct", AddressKey: "direct"}})
	require.NoError(t, err)
}

func (h *managedPipeline) seed(t *testing.T, pairs [][2]*managedPeer) {
	t.Helper()
	ctx := t.Context()
	now := time.Now().UTC()
	for _, id := range []string{"issuer", "operator"} {
		u := usercmd.User{ID: id, DisplayName: id, Username: id, NormalizedUsername: id, Status: usercmd.StatusActive, Role: usercmd.RoleAdministrator,
			Credential: usercmd.Credential{State: usercmd.CredentialStateActive, Version: 1}, Version: 1, CreatedAt: now, UpdatedAt: now}
		if id == "operator" {
			u.Role = usercmd.RoleOperator
		}
		require.NoError(t, h.provider.Users().CreateUser(ctx, u, usercmd.CredentialSecret{UserID: id, PasswordHash: "fixture"}, usercmd.AuditEvent{
			ID: "create-" + id, Action: usercmd.AuditActionUserCreated, Outcome: usercmd.AuditOutcomeSucceeded, TargetType: usercmd.AuditTargetUser, TargetID: id, Source: "fixture", OccurredAt: now,
		}))
	}
	var old []integrations.PreviousConnection
	for _, pair := range pairs {
		p := pair[0]
		h.grant(t, p)
		old = append(old, integrations.PreviousConnection{ChannelType: p.channel, DisplayName: "original", SettingsJSON: p.settings(), Enabled: true, SubjectScope: p.scope(), Secrets: map[string]string{"token": p.secret}})
	}
	store := h.provider.Integrations()
	wrote, err := integrations.ImportPrevious(ctx, store, h.creds, func() ([]integrations.PreviousConnection, error) { return old, nil })
	require.NoError(t, err)
	require.True(t, wrote)
	for _, pair := range pairs {
		a, b := pair[0], pair[1]
		origins, err := store.Destinations(ctx, a.channel)
		require.NoError(t, err)
		a.id = integrationcmd.ID(origins.OriginID)
		b.id = integrationcmd.ID(uuid.NewString())
		token, err := h.creds.Protect(b.id, "token", []byte(b.secret))
		require.NoError(t, err)
		require.NoError(t, store.Create(ctx, integrationcmd.Record{Revision: integrationcmd.Revision{ID: b.id, Version: 1}, ChannelType: b.channel, DisplayName: "second", SettingsJSON: b.settings(), Enabled: true, AccountKey: b.key()}, []integrationcmd.ProtectedCredential{token}))
	}
}

func openPipeline(t *testing.T, file string, pairs [][2]*managedPeer, seed, reverse bool) *managedPipeline {
	t.Helper()
	ctx := t.Context()
	provider, err := state.NewSQLiteProvider(ctx, file)
	require.NoError(t, err)
	owners, err := auth.NewCanonicalOwnerStore(provider.Users())
	require.NoError(t, err)
	invites, err := auth.NewBindingInvitations(provider.Users().(usercmd.InvitationStore))
	require.NoError(t, err)
	root, err := secrets.NewRoot(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{14}, 32)))
	require.NoError(t, err)
	protector, err := root.Protector(secrets.ScopeIntegrationCredential)
	require.NoError(t, err)
	h := &managedPipeline{provider: provider, owners: owners, invites: invites, channels: auth.NewBindingChannels(nil), receiver: make(chan actorlayer.Envelope, 32),
		peers: map[integrationcmd.ID]*managedPeer{}, creds: integrations.NewCredentials(protector)}
	if seed {
		h.seed(t, pairs)
	}
	for _, pair := range pairs {
		for _, peer := range pair {
			h.peers[peer.id] = peer
		}
	}
	h.commands = commandfx.NewCommandIngress(h, fixedZulipSnapshotResolver{})
	h.commands.SetSessionResolver(h)
	h.chat, err = chatapp.NewService(chatapp.ServiceParams{Sessions: chatapp.SessionPreparerFunc(h.prepare), Dispatcher: h, Logger: zerolog.Nop()})
	require.NoError(t, err)
	h.memory = sessionmemoryapp.NewScopeResolver(map[string]sessionmemoryapp.ScopeClassifier{
		telegram.ChannelType: telegram.ClassifyLocatorScope, slackagent.ChannelType: slackagent.ClassifyLocatorScope,
		mattermost.ChannelType: mattermost.ClassifyLocatorScope, zulip.ChannelType: zulip.ClassifyLocatorScope,
	}).WithOrigins(func(ctx context.Context, ch string) (string, bool, error) {
		set, err := provider.Integrations().Destinations(ctx, ch)
		return set.OriginID, set.Imported, err
	})
	factories := h.factories()
	h.opening = make(chan integrationcmd.ID, 1)
	h.release = make(chan struct{})
	for i := range factories {
		open := factories[i].Open
		factories[i].Open = func(ctx context.Context, r integrationcmd.Record, ready <-chan struct{}) (integrationruntime.Client, error) {
			client, err := open(ctx, r, ready)
			if err == nil && r.Version == 2 {
				h.opening <- r.ID
				select {
				case <-h.release:
				case <-time.After(10 * time.Second):
				}
			}
			return client, err
		}
	}
	if reverse {
		slices.Reverse(factories)
	}
	h.live, err = integrationruntime.New(provider.Integrations(), factories)
	require.NoError(t, err)
	t.Cleanup(func() { h.stop(t) })
	require.NoError(t, h.live.Prepare(ctx))
	registry, err := httpfx.NewRegistry("")
	require.NoError(t, err)
	require.NoError(t, registry.SetGateway("managed", h.live))
	h.gateway = registry.Handler()
	require.NoError(t, h.live.Start(ctx))
	return h
}
func (h *managedPipeline) stop(t *testing.T) {
	if h.live == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	require.NoError(t, h.live.Stop(ctx))
	require.NoError(t, h.provider.Close())
	h.live = nil
	for _, p := range h.peers {
		for len(p.sockets) > 0 {
			_ = (<-p.sockets).Close()
		}
	}
}

func (h *managedPipeline) phase(t *testing.T, p *managedPeer, phase integrationcmd.Phase) {
	t.Helper()
	require.Eventually(t, func() bool {
		status, found := h.live.Status(p.id)
		return found && status.Phase == phase
	}, 10*time.Second, 10*time.Millisecond, p.channel)
}

func (h *managedPipeline) accept(t *testing.T, p *managedPeer) deliverycmd.Locator {
	t.Helper()
	require.Equal(t, http.StatusOK, p.send(t, h.gateway, false))
	env := waitManaged(t, h.receiver)
	require.Equal(t, actorcmd.ActorTypeSession, env.To.Target)
	var payload turncmd.SessionTurnPayload
	require.NoError(t, actorlayer.UnmarshalPayload(env.Payload, &payload))
	require.Equal(t, string(p.id), payload.Locator.IntegrationID)
	require.Equal(t, payload.Locator.SessionID, env.To.Key)
	require.Contains(t, payload.DedupeKey, string(p.id))
	require.Equal(t, http.StatusOK, p.send(t, h.gateway, true))
	cmd := waitManaged(t, h.receiver)
	request, err := commandcmd.Decode(cmd)
	require.NoError(t, err)
	require.Equal(t, "status", request.Name)
	require.Equal(t, string(p.id), request.Locator.IntegrationID)
	require.True(t, request.Access.Collaborator)
	require.False(t, request.Access.Owner)
	require.Contains(t, cmd.DedupeKey, string(p.id))
	return payload.Locator
}

func (h *managedPipeline) deliver(t *testing.T, p *managedPeer, loc deliverycmd.Locator) {
	t.Helper()
	label := fmt.Sprintf("reply%d", p.number)
	_, err := h.live.Deliver(t.Context(), loc, deliverycmd.Operation{Kind: deliverycmd.OperationPlain, Text: label})
	require.NoError(t, err)
	require.Contains(t, waitManaged(t, p.deliveries), label)
}

func checkManagedCancellation(t *testing.T, a, b deliverycmd.Locator) {
	t.Helper()
	ctx := t.Context()
	queue := actors.NewTurnDispatcher(zerolog.Nop())
	defer func() { require.NoError(t, queue.Shutdown(context.Background())) }()
	control := controlapp.New(queue, nil, nil, nil, nil, zerolog.Nop())
	start := func(loc deliverycmd.Locator) <-chan error {
		entered := make(chan struct{})
		done, _, err := queue.Enqueue(ctx, actors.TurnTask{SessionID: loc.SessionID, Run: func(ctx context.Context) error { close(entered); <-ctx.Done(); return ctx.Err() }})
		require.NoError(t, err)
		waitManaged(t, entered)
		return done
	}
	first, second := start(a), start(b)
	cancel := func(loc deliverycmd.Locator) {
		require.NoError(t, control.CancelSessionTurn(ctx, controlcmd.Payload{Locator: loc, SessionID: loc.SessionID}))
	}
	cancel(a)
	require.ErrorIs(t, waitManaged(t, first), context.Canceled)
	select {
	case err := <-second:
		t.Fatalf("cancellation crossed bots: %v", err)
	default:
	}
	cancel(b)
	require.ErrorIs(t, waitManaged(t, second), context.Canceled)
}

func TestManagedPipeline(t *testing.T) {
	ctx := t.Context()
	file := statetest.SeedSQLite(t, filepath.Join(t.TempDir(), "sessions.db"))
	var pairs [][2]*managedPeer
	for i, kind := range []string{telegram.ChannelType, slackagent.ChannelType, mattermost.ChannelType, zulip.ChannelType} {
		pairs = append(pairs, [2]*managedPeer{newManagedPeer(t, kind, 21+2*i), newManagedPeer(t, kind, 22+2*i)})
	}
	h := openPipeline(t, file, pairs, true, false)
	saved := make(map[integrationcmd.ID]deliverycmd.Locator)
	scopes := make(map[integrationcmd.ID]string)
	for _, pair := range pairs {
		a, b := pair[0], pair[1]
		t.Log(a.channel)
		h.phase(t, a, integrationcmd.Connected)
		h.phase(t, b, integrationcmd.Connected)
		denied, err := h.owners.AccessForIntegration(ctx, deliverycmd.Locator{ChannelType: b.channel, IntegrationID: string(b.id)}, b.principal())
		require.NoError(t, err)
		require.Empty(t, denied.UserID)
		for _, command := range []bool{false, true} {
			code := b.send(t, h.gateway, command)
			if b.channel == slackagent.ChannelType {
				require.Equal(t, http.StatusForbidden, code)
			} else {
				require.Equal(t, http.StatusOK, code)
			}
		}
		select {
		case <-h.receiver:
			t.Fatal("unauthorized message or command reached queue")
		case <-time.After(100 * time.Millisecond):
		}
		h.grant(t, b)
		for _, peer := range pair {
			loc := h.accept(t, peer)
			saved[peer.id] = loc
			scope, err := h.memory.Resolve(ctx, loc)
			require.NoError(t, err)
			scopes[peer.id] = scope.Key
			h.deliver(t, peer, loc)
			require.NoError(t, h.provider.ScheduledJobs().Upsert(ctx, state.ScheduledJobRecord{
				JobID: string(peer.id), SessionID: loc.SessionID, IntegrationID: loc.IntegrationID, ChannelType: loc.ChannelType, AddressKey: loc.AddressKey, AddressJSON: loc.AddressJSON,
				Content: "delayed", ScheduleSpec: "@once", NextRunAt: time.Now().UTC().Add(time.Minute),
			}))
		}
		require.Equal(t, saved[a.id].AddressKey, saved[b.id].AddressKey)
		require.NotEqual(t, saved[a.id].SessionID, saved[b.id].SessionID)
		require.NotEqual(t, scopes[a.id], scopes[b.id])
		checkManagedCancellation(t, saved[a.id], saved[b.id])
	}
	memoryPath := filepath.Join(t.TempDir(), "memory")
	h.checkMemory(t, memoryPath, saved)
	h.stop(t)
	for _, pair := range pairs {
		pair[1].offline.Store(true)
	}
	h = openPipeline(t, file, pairs, false, true)
	memory, err := badgerstore.OpenBadgerSessionMemoryStore(memoryPath)
	require.NoError(t, err)
	defer func() { _ = memory.Close() }()
	slices.Reverse(pairs)
	for _, pair := range pairs {
		a, b := pair[0], pair[1]
		h.phase(t, a, integrationcmd.Connected)
		h.phase(t, b, integrationcmd.Failed)
		h.deliver(t, a, saved[a.id])
		_, err := h.live.Deliver(ctx, saved[b.id], deliverycmd.Operation{Kind: deliverycmd.OperationPlain, Text: "wrong"})
		require.Error(t, err)
		b.offline.Store(false)
		require.NoError(t, h.live.Apply(ctx, integrationcmd.Revision{ID: b.id, Version: 1}))
		h.phase(t, b, integrationcmd.Connected)
		for _, peer := range []*managedPeer{b, a} {
			loc := h.accept(t, peer)
			require.Equal(t, saved[peer.id], loc)
			scope, err := h.memory.Resolve(ctx, loc)
			require.NoError(t, err)
			require.Equal(t, scopes[peer.id], scope.Key)
			refs, _, err := memory.ListCanonicalSourceRefs(ctx, scope, "", 10)
			require.NoError(t, err)
			require.Len(t, refs, 1)
			job, found, err := h.provider.ScheduledJobs().GetByID(ctx, string(peer.id))
			require.NoError(t, err)
			require.True(t, found)
			h.deliver(t, peer, deliverycmd.Locator{SessionID: job.SessionID, IntegrationID: job.IntegrationID, ChannelType: job.ChannelType, AddressKey: job.AddressKey, AddressJSON: job.AddressJSON})
		}
		h.lateEdit(t, file, a, b, saved)
	}
}

func (h *managedPipeline) token(ctx context.Context, id integrationcmd.ID) (string, error) {
	frames, err := h.provider.Integrations().Credentials(ctx)
	if err != nil {
		return "", err
	}
	for _, frame := range frames {
		if frame.ID == id && frame.Purpose == "token" {
			raw, err := h.creds.Open(frame)
			defer clear(raw)
			return string(raw), err
		}
	}
	return "", integrationcmd.ErrUnavailable
}

// Stage an edit at the SQL boundary. HTTP editing is covered separately.
func (h *managedPipeline) lateEdit(t *testing.T, file string, a, b *managedPeer, saved map[integrationcmd.ID]deliverycmd.Locator) {
	t.Helper()
	ctx := t.Context()
	db, err := sql.Open("sqlite", file)
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	_, err = db.ExecContext(ctx, `UPDATE balda_integrations SET version=2,display_name='renamed' WHERE integration_id=? AND version=1`, b.id)
	require.NoError(t, err)
	rev := integrationcmd.Revision{ID: b.id, Version: 2}
	require.NoError(t, h.live.Apply(ctx, rev))
	require.Equal(t, b.id, waitManaged(t, h.opening))
	h.deliver(t, a, saved[a.id])
	lifecycle := integrations.NewLifecycle(h.provider.Integrations(), h.live)
	disabled, err := lifecycle.SetEnabled(ctx, integrationcmd.SetEnabled{Expected: rev, Enabled: false})
	require.NoError(t, err)
	h.release <- struct{}{}
	require.Error(t, h.live.Apply(ctx, rev))
	h.phase(t, b, integrationcmd.Disabled)
	_, err = h.live.Deliver(ctx, saved[b.id], deliverycmd.Operation{Kind: deliverycmd.OperationPlain, Text: "stale"})
	require.Error(t, err)
	require.Equal(t, http.StatusNotFound, b.send(t, h.gateway, true))
	_, err = lifecycle.SetEnabled(ctx, integrationcmd.SetEnabled{Expected: disabled, Enabled: true})
	require.NoError(t, err)
	h.phase(t, b, integrationcmd.Connected)
	h.deliver(t, b, saved[b.id])
}

type pipelineMemory struct {
	turn sessionmemory.Turn
}

func (p *pipelineMemory) Publish(_ context.Context, e sessionmemorycmd.Export) error {
	p.turn = *e.Turn
	return nil
}
func (*pipelineMemory) ExtractCanonicalSemantics(context.Context, sessionmemory.CanonicalExtractionRequest) ([]sessionmemory.SemanticCandidate, error) {
	return nil, nil
}

func (h *managedPipeline) checkMemory(t *testing.T, path string, saved map[integrationcmd.ID]deliverycmd.Locator) {
	t.Helper()
	ctx := t.Context()
	db, err := badgerstore.OpenBadgerSessionMemoryStore(path)
	require.NoError(t, err)
	memory := &pipelineMemory{}
	processor, err := sessionmemory.NewCanonicalTurnProcessor(db, memory, sessionmemory.PolicyRegistry{Version: "test"})
	require.NoError(t, err)
	capture := sessionmemoryapp.NewTurnCapture(memory, h.memory)
	for id, loc := range saved {
		_, err := capture.Capture(ctx, sessionmemoryapp.CaptureRequest{Locator: loc, AgentSessionID: "agent", SourceTurnID: "same", UserText: "prompt", AssistantText: string(id)})
		require.NoError(t, err)
		refs, _, err := db.ListCanonicalSourceRefs(ctx, memory.turn.Scope, "", 10)
		require.NoError(t, err)
		require.Empty(t, refs)
		_, err = processor.ProcessTurn(ctx, memory.turn, sessionmemory.LegacyDerivationRef())
		require.NoError(t, err)
	}
	require.NoError(t, db.Close())
}
