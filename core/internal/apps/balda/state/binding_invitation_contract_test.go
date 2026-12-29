//go:build integration && (sqlite || postgres)

package state

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/auth"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliverycmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/integrationcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/users"
	"github.com/google/uuid"
)

func checkBindingInvitations(t *testing.T, factory func(*testing.T) contractOpener) {
	fixture := func(t *testing.T) (Provider, *auth.BindingInvitations, usercmd.User) {
		t.Helper()
		p := newContractProvider(t, factory(t))
		t.Cleanup(func() { closeContractProvider(t, p) })
		now := time.Now().UTC()
		targetID := uuid.NewString()
		admin := contractUser(targetID+"-issuer", targetID+"-issuer", false, now)
		target := contractUser(targetID, targetID, false, now)
		target.Role = usercmd.RoleOperator
		for _, user := range []usercmd.User{admin, target} {
			if err := p.Users().CreateUser(t.Context(), user, contractSecret(user.ID), contractAudit("create-"+user.ID, usercmd.AuditActionUserCreated, user.ID, now)); err != nil {
				t.Fatal(err)
			}
		}
		service, err := auth.NewBindingInvitations(p.Users().(usercmd.InvitationStore))
		if err != nil {
			t.Fatal(err)
		}
		return p, service, target
	}
	issue := func(t *testing.T, s *auth.BindingInvitations, target usercmd.User, integration usercmd.BindingIntegration, replace bool) usercmd.IssuedBindingInvitation {
		t.Helper()
		got, err := s.Issue(t.Context(), usercmd.InvitationActor{UserID: target.ID + "-issuer", SessionID: "browser-family"}, target.ID, target.Version, integration, replace)
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Invitation.TokenDigest) != 0 || got.Invitation.ExpiresAt.Sub(got.Invitation.CreatedAt) != 24*time.Hour {
			t.Fatal("issuance must disclose only payload with fixed lifetime")
		}
		return got
	}
	proof := func(i usercmd.IssuedBindingInvitation, principal string) usercmd.BindingProof {
		return usercmd.BindingProof{Payload: i.Payload, Integration: i.Invitation.Integration, Principal: principal, Direct: true,
			Locator: deliverycmd.Locator{IntegrationID: i.Invitation.Integration.IntegrationID, ChannelType: i.Invitation.Integration.ChannelType, AddressKey: "direct-address", SessionID: "session"}}
	}
	t.Run("original rights only on imported bot", func(t *testing.T) {
		p, s, target := fixture(t)
		ctx := t.Context()
		old := issue(t, s, target, usercmd.BindingIntegration{ChannelType: "telegram", Key: "11"}, false)
		if _, err := s.Consume(ctx, proof(old, "101")); err != nil {
			t.Fatal(err)
		}
		first, second := uuid.NewString(), uuid.NewString()
		for _, record := range []integrationcmd.Record{
			{Revision: integrationcmd.Revision{ID: integrationcmd.ID(first), Version: 1}, ChannelType: "telegram", DisplayName: "old", AccountKey: "11", SettingsJSON: "{}", Enabled: true},
			{Revision: integrationcmd.Revision{ID: integrationcmd.ID(second), Version: 1}, ChannelType: "telegram", DisplayName: "new", AccountKey: "22", SettingsJSON: "{}", Enabled: true},
		} {
			if err := p.Integrations().Create(ctx, record, nil); err != nil {
				t.Fatal(err)
			}
		}
		store := p.Users().(*sqlUserStore)
		if _, err := store.db.ExecContext(ctx, store.bind(`INSERT INTO balda_integration_origins(channel_type,integration_id) VALUES ('telegram',?)`), first); err != nil {
			t.Fatal(err)
		}
		if got, found, err := store.GetUserByIntegration(ctx, first, "telegram", "101"); err != nil || !found || got.ID != target.ID || got.Role != target.Role {
			t.Fatalf("imported user = %+v, %v", got, err)
		}
		if _, found, err := store.GetUserByIntegration(ctx, second, "telegram", "101"); err != nil || found {
			t.Fatalf("second bot inherited access: %t, %v", found, err)
		}
		if _, found, err := store.GetUserByBinding(ctx, "telegram", "101"); err != nil || found {
			t.Fatalf("unscoped access: %t, %v", found, err)
		}
	})
	t.Run("scoped operator and owner on different servers", func(t *testing.T) {
		ctx := t.Context()
		p, s, target := fixture(t)
		adminID := target.ID + "-issuer"
		owners, err := auth.NewCanonicalOwnerStore(p.Users())
		if err != nil {
			t.Fatal(err)
		}
		newBot := func(key string) usercmd.BindingIntegration {
			t.Helper()
			i := usercmd.BindingIntegration{IntegrationID: uuid.NewString(), ChannelType: "zulip", Key: key}
			if err := p.Integrations().Create(ctx, integrationcmd.Record{
				Revision:    integrationcmd.Revision{ID: integrationcmd.ID(i.IntegrationID), Version: 1},
				DisplayName: "test", ChannelType: i.ChannelType, AccountKey: key, SettingsJSON: "{}", Enabled: true,
			}, nil); err != nil {
				t.Fatal(err)
			}
			return i
		}
		first := newBot("https://one.example#111")
		second := newBot("https://one.example#222")
		other := newBot("https://two.example#111")
		check := func(i usercmd.BindingIntegration, want string) {
			t.Helper()
			loc := deliverycmd.Locator{IntegrationID: i.IntegrationID, ChannelType: i.ChannelType}
			got, err := owners.AccessForIntegration(ctx, loc, "101")
			if err != nil || got.UserID != want || got.Owner != (want == adminID) || got.Collaborator != (want == target.ID) {
				t.Fatalf("rights for %q = %+v, %v", i.Key, got, err)
			}
		}
		invite := issue(t, s, target, first, false)
		wrong := proof(invite, "101")
		wrong.Locator.IntegrationID = second.IntegrationID
		if _, err := s.Consume(ctx, wrong); !errors.Is(err, usercmd.ErrBindingInvitationScope) {
			t.Fatalf("wrong locator = %v", err)
		}
		wrong.Integration = second
		if _, err := s.Consume(ctx, wrong); !errors.Is(err, usercmd.ErrBindingInvitationScope) {
			t.Fatalf("wrong connection = %v", err)
		}
		if id, err := s.Consume(ctx, proof(invite, "101")); err != nil || id != target.ID {
			t.Fatalf("first binding = %q, %v", id, err)
		}
		check(first, target.ID)
		check(second, "")
		check(other, "")
		issueAdmin := func(i usercmd.BindingIntegration) usercmd.IssuedBindingInvitation {
			t.Helper()
			admin, _, err := p.Users().GetUser(ctx, adminID)
			if err != nil {
				t.Fatal(err)
			}
			token, err := s.Issue(ctx, usercmd.InvitationActor{UserID: adminID, SessionID: "browser-family"}, adminID, admin.Version, i, false)
			if err != nil {
				t.Fatal(err)
			}
			return token
		}
		if _, err := s.Consume(ctx, proof(issueAdmin(second), "101")); !errors.Is(err, usercmd.ErrBindingPrincipalInUse) {
			t.Fatalf("same service subject changed user: %v", err)
		}
		if _, err := s.Consume(ctx, proof(issueAdmin(other), "101")); err != nil {
			t.Fatal(err)
		}
		check(other, adminID)
		check(second, "")
		if !owners.HasOwner() || owners.IsOwnerSubject(auth.ZulipSubject(101)) {
			t.Fatal("owner lost or projected to a global subject")
		}
		bound, _, err := p.Users().GetUser(ctx, target.ID)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.Consume(ctx, proof(issue(t, s, bound, second, false), "101")); err != nil {
			t.Fatal(err)
		}
		check(first, target.ID)
		check(second, target.ID)
		bound, _, err = p.Users().GetUser(ctx, target.ID)
		if err != nil || len(bound.Bindings) != 2 || users.ValidateUser(bound) != nil || bound.Role != usercmd.RoleOperator {
			t.Fatalf("two explicit grants for one user = %+v, %v", bound, err)
		}
		pending := issue(t, s, bound, second, false)
		if _, err := p.Integrations().SetEnabled(ctx, integrationcmd.SetEnabled{Expected: integrationcmd.Revision{ID: integrationcmd.ID(second.IntegrationID), Version: 1}}); err != nil {
			t.Fatal(err)
		}
		check(second, "")
		check(first, target.ID)
		check(other, adminID)
		if _, err := s.Consume(ctx, proof(pending, "102")); !errors.Is(err, usercmd.ErrBindingInvitationScope) {
			t.Fatalf("consumed while disabled: %v", err)
		}
		for _, b := range bound.Bindings {
			if b.IntegrationID == second.IntegrationID {
				audit := contractAudit(uuid.NewString(), usercmd.AuditActionBindingDetached, b.ID, time.Now().UTC())
				if err := p.Users().DeleteBinding(ctx, bound.ID, b.ID, bound.Version, audit); err != nil {
					t.Fatal(err)
				}
			}
		}
		if _, err := p.Integrations().SetEnabled(ctx, integrationcmd.SetEnabled{
			Expected: integrationcmd.Revision{ID: integrationcmd.ID(second.IntegrationID), Version: 2}, Enabled: true,
		}); err != nil {
			t.Fatal(err)
		}
		check(first, target.ID)
		check(second, "")
		check(other, adminID)
		if _, err := s.Consume(ctx, proof(pending, "102")); err != nil {
			t.Fatalf("disabled attempt burned the proof: %v", err)
		}
	})
	t.Run("selected operator and four integrations", func(t *testing.T) {
		p, s, target := fixture(t)
		for _, channel := range []struct{ name, principal string }{{"telegram", "101"}, {"slackagent", "T1:U1"}, {"zulip", "202"}, {"mattermost", "opaque-user"}} {
			i := issue(t, s, target, usercmd.BindingIntegration{ChannelType: channel.name, Key: "verified-instance"}, false)
			pending, err := s.Pending(t.Context(), target.ID)
			if err != nil || len(pending) != 1 || len(pending[0].TokenDigest) != 0 {
				t.Fatalf("safe pending metadata = %+v, %v", pending, err)
			}
			got, err := s.Consume(t.Context(), proof(i, channel.principal))
			if err != nil || got != target.ID {
				t.Fatalf("consume %s = %q, %v", channel.name, got, err)
			}
			target, _, err = p.Users().GetUser(t.Context(), target.ID)
			if err != nil || target.Role != usercmd.RoleOperator || target.Primary || target.Status != usercmd.StatusActive {
				t.Fatalf("bound target = %+v, %v", target, err)
			}
			if _, err := s.Consume(t.Context(), proof(i, channel.principal)); !errors.Is(err, usercmd.ErrBindingInvitationUnavailable) {
				t.Fatalf("replay error = %v", err)
			}
		}
		if len(target.Bindings) != 4 {
			t.Fatalf("confirmed bindings = %d", len(target.Bindings))
		}
		audits, err := p.Users().ListAuditEvents(t.Context(), usercmd.PageRequest{Limit: usercmd.MaxPageSize})
		if err != nil {
			t.Fatal(err)
		}
		for _, event := range audits.Events {
			if event.Action == usercmd.AuditActionInvitationIssued && event.ActorSessionID != "browser-family" {
				t.Fatal("issuance audit lost browser family")
			}
			if strings.Contains(fmt.Sprintf("%+v", event), "bind_") {
				t.Fatal("audit contains raw credential")
			}
		}
	})
	t.Run("named service account issuance and revocation", func(t *testing.T) {
		p, s, target := fixture(t)
		const name = "invitation-issuer"
		digest := fmt.Sprintf("%x", sha256.Sum256([]byte(target.ID)))
		if err := p.Users().CreateServiceAccount(t.Context(), name, usercmd.RoleAdministrator, digest); err != nil {
			t.Fatal(err)
		}
		actor := usercmd.InvitationActor{UserID: usercmd.ServiceAccountActorID(name), ServiceAccountDigest: digest}
		integration := usercmd.BindingIntegration{ChannelType: "telegram", Key: "verified-instance"}
		issued, err := s.Issue(t.Context(), actor, target.ID, target.Version, integration, false)
		if err != nil {
			t.Fatal(err)
		}
		pending, err := s.Pending(t.Context(), target.ID)
		if err != nil || len(pending) != 1 || pending[0].IssuedBy != actor.UserID {
			t.Fatalf("pending invitation did not preserve its service-account issuer: %v", err)
		}
		if err := p.Users().RevokeServiceAccount(t.Context(), name); err != nil {
			t.Fatal(err)
		}
		if err := s.Cancel(t.Context(), actor, target.ID, issued.Invitation.ID, issued.Invitation.Version); !errors.Is(err, usercmd.ErrForbidden) {
			t.Fatalf("revoked service account cancellation = %v, want forbidden", err)
		}
		if _, err := s.Consume(t.Context(), proof(issued, "112")); err != nil {
			t.Fatalf("redeem the issued invitation: %v", err)
		}
	})
	t.Run("authorization scope and conflict preserve proof", func(t *testing.T) {
		p, s, target := fixture(t)
		integration := usercmd.BindingIntegration{ChannelType: "telegram", Key: "bot-one"}
		if _, err := s.Issue(t.Context(), usercmd.InvitationActor{UserID: target.ID}, target.ID, target.Version, integration, false); !errors.Is(err, usercmd.ErrForbidden) {
			t.Fatalf("operator issuance = %v", err)
		}
		if _, err := s.Issue(t.Context(), usercmd.InvitationActor{UserID: target.ID + "-issuer", SessionID: "browser-family"}, target.ID, 99, integration, false); !errors.Is(err, usercmd.ErrConflict) {
			t.Fatalf("stale issuance = %v", err)
		}
		i := issue(t, s, target, integration, false)
		wrong := proof(i, "301")
		wrong.Integration.Key = "bot-two"
		if _, err := s.Consume(t.Context(), wrong); !errors.Is(err, usercmd.ErrBindingInvitationScope) {
			t.Fatalf("wrong instance = %v", err)
		}
		wrong = proof(i, "T1:U1")
		wrong.Integration.ChannelType, wrong.Locator.ChannelType = "slackagent", "slackagent"
		if _, err := s.Consume(t.Context(), wrong); !errors.Is(err, usercmd.ErrBindingInvitationScope) {
			t.Fatalf("wrong transport = %v", err)
		}
		wrong = proof(i, "301")
		wrong.Direct = false
		if _, err := s.Consume(t.Context(), wrong); !errors.Is(err, usercmd.ErrBindingInvitationUnavailable) {
			t.Fatalf("non-direct = %v", err)
		}
		now := time.Now().UTC()
		binding := usercmd.Binding{ID: "existing", UserID: target.ID + "-issuer", ChannelType: "telegram", Principal: "301", CreatedAt: now, UpdatedAt: now}
		if err := p.Users().CreateManagedBinding(t.Context(), binding, 1, contractAudit("existing-binding", usercmd.AuditActionBindingAttached, binding.ID, now)); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Consume(t.Context(), proof(i, "301")); !errors.Is(err, usercmd.ErrBindingPrincipalInUse) {
			t.Fatalf("principal conflict = %v", err)
		}
		if got, err := s.Consume(t.Context(), proof(i, "302")); err != nil || got != target.ID {
			t.Fatalf("valid proof after failures = %q, %v", got, err)
		}
	})
	t.Run("replace cancel and disable", func(t *testing.T) {
		p, s, target := fixture(t)
		integration := usercmd.BindingIntegration{ChannelType: "telegram", Key: "bot"}
		first := issue(t, s, target, integration, false)
		second := issue(t, s, target, integration, true)
		if _, err := s.Consume(t.Context(), proof(first, "101")); !errors.Is(err, usercmd.ErrBindingInvitationUnavailable) {
			t.Fatalf("replaced proof = %v", err)
		}
		if err := s.Cancel(t.Context(), usercmd.InvitationActor{UserID: target.ID + "-issuer", SessionID: "browser-family"}, target.ID, second.Invitation.ID, 99); !errors.Is(err, usercmd.ErrConflict) {
			t.Fatalf("stale cancel = %v", err)
		}
		if err := s.Cancel(t.Context(), usercmd.InvitationActor{UserID: target.ID + "-issuer", SessionID: "browser-family"}, target.ID, second.Invitation.ID, second.Invitation.Version); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Consume(t.Context(), proof(second, "101")); !errors.Is(err, usercmd.ErrBindingInvitationUnavailable) {
			t.Fatalf("cancelled proof = %v", err)
		}
		third := issue(t, s, target, integration, false)
		now := time.Now().UTC()
		target.Status, target.Version, target.UpdatedAt = usercmd.StatusDisabled, 2, now
		if err := p.Users().UpdateUser(t.Context(), target, 1, contractAudit("disable-target", usercmd.AuditActionUserStatusChanged, target.ID, now)); err != nil {
			t.Fatal(err)
		}
		target.Status, target.Version = usercmd.StatusActive, 3
		if err := p.Users().UpdateUser(t.Context(), target, 2, contractAudit("enable-target", usercmd.AuditActionUserStatusChanged, target.ID, now)); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Consume(t.Context(), proof(third, "101")); !errors.Is(err, usercmd.ErrBindingInvitationUnavailable) {
			t.Fatalf("disabled/re-enabled proof = %v", err)
		}
	})
	t.Run("transaction rollback expiry and concurrency", func(t *testing.T) {
		p, s, target := fixture(t)
		integration := usercmd.BindingIntegration{ChannelType: "telegram", Key: "bot"}
		i := issue(t, s, target, integration, false)
		store := p.Users().(usercmd.InvitationStore)
		digest := sha256.Sum256([]byte(i.Payload))
		audits, err := p.Users().ListAuditEvents(t.Context(), usercmd.PageRequest{Limit: usercmd.MaxPageSize})
		if err != nil {
			t.Fatal(err)
		}
		var issuedAudit usercmd.AuditEvent
		for _, a := range audits.Events {
			if a.Action == usercmd.AuditActionInvitationIssued && a.TargetID == target.ID {
				issuedAudit = a
			}
		}
		pending, err := store.ListBindingInvitations(t.Context(), target.ID)
		if err != nil || len(pending) != 1 {
			t.Fatalf("stored invitations = %+v, %v", pending, err)
		}
		replacement := pending[0]
		replacement.ID = "failed-replacement"
		replacement.TokenDigest = make([]byte, 32)
		if err := store.IssueBindingInvitation(t.Context(), usercmd.InvitationIssue{Invitation: replacement, ExpectedUserVersion: target.Version, Replace: true, Audit: issuedAudit}); !errors.Is(err, usercmd.ErrConflict) {
			t.Fatalf("failed replacement = %v", err)
		}
		now := time.Now().UTC()
		binding := usercmd.Binding{ID: "rolled-back-binding", ChannelType: "telegram", Principal: "501"}
		audit := contractAudit(issuedAudit.ID, usercmd.AuditActionBindingAttached, binding.ID, now)
		consume := usercmd.InvitationConsume{TokenDigest: digest[:], Integration: integration, Binding: binding, ConsumedAt: now, Audit: audit}
		if _, err := store.ConsumeBindingInvitation(t.Context(), consume); !errors.Is(err, usercmd.ErrConflict) {
			t.Fatalf("failed binding/audit transaction = %v", err)
		}
		if _, found, err := p.Users().GetUserByBinding(t.Context(), "telegram", "501"); err != nil || found {
			t.Fatalf("rolled back binding found = %t, %v", found, err)
		}
		consume.ConsumedAt = i.Invitation.ExpiresAt
		consume.Audit.ID = "expired-consume"
		if _, err := store.ConsumeBindingInvitation(t.Context(), consume); !errors.Is(err, usercmd.ErrBindingInvitationUnavailable) {
			t.Fatalf("absolute expiry = %v", err)
		}
		var wg sync.WaitGroup
		outcomes := make(chan error, 2)
		for n := range 2 {
			wg.Go(func() {
				_, err := s.Consume(t.Context(), proof(i, fmt.Sprint(501+n)))
				outcomes <- err
			})
		}
		wg.Wait()
		close(outcomes)
		wins := 0
		for err := range outcomes {
			if err == nil {
				wins++
			} else if !errors.Is(err, usercmd.ErrBindingInvitationUnavailable) {
				t.Fatalf("concurrent consume = %v", err)
			}
		}
		if wins != 1 {
			t.Fatalf("concurrent winners = %d", wins)
		}
	})
	t.Run("non-primary administrator and deleted target", func(t *testing.T) {
		p, s, target := fixture(t)
		now := time.Now().UTC()
		target.Role, target.Version = usercmd.RoleAdministrator, 2
		if err := p.Users().UpdateUser(t.Context(), target, 1, contractAudit("promote-"+target.ID, usercmd.AuditActionUserRoleChanged, target.ID, now)); err != nil {
			t.Fatal(err)
		}
		i := issue(t, s, target, usercmd.BindingIntegration{ChannelType: "mattermost", Key: "server-bot"}, false)
		if got, err := s.Consume(t.Context(), proof(i, "non-primary-admin")); err != nil || got != target.ID {
			t.Fatalf("non-primary administrator = %q, %v", got, err)
		}
		bound, _, err := p.Users().GetUser(t.Context(), target.ID)
		if err != nil || bound.Primary || bound.Role != usercmd.RoleAdministrator {
			t.Fatalf("administrator role/primary = %+v, %v", bound, err)
		}
		i = issue(t, s, bound, usercmd.BindingIntegration{ChannelType: "telegram", Key: "bot"}, false)
		db := contractDatabase(p).db
		query := `DELETE FROM balda_users WHERE user_id = ?`
		if _, ok := p.(*postgresProvider); ok {
			query = postgresBind(query)
		}
		if _, err := db.ExecContext(t.Context(), query, target.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Consume(t.Context(), proof(i, "701")); !errors.Is(err, usercmd.ErrBindingInvitationUnavailable) {
			t.Fatalf("deleted target proof = %v", err)
		}
	})
}
