//go:build integration && (sqlite || postgres)

package state

import (
	"bytes"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pressly/goose/v3"

	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
)

func checkPasskeyLoginMigration(t *testing.T, migrations *goose.Provider, previous int64, s *sqlUserStore) {
	t.Helper()
	ctx := t.Context()
	if _, err := migrations.UpTo(ctx, previous); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 27, 10, 0, 0, 123, time.UTC)
	user := contractUser("admin", "admin", true, now)
	audit := func(id string) usercmd.AuditEvent {
		return contractAudit(id, usercmd.AuditActionCredentialChanged, user.ID, now)
	}
	if err := s.CreateUser(ctx, user, contractSecret(user.ID), audit("create")); err != nil {
		t.Fatal(err)
	}
	family := contractSessionFamily(user.ID, now)
	if err := s.CreateSession(ctx, family, audit("password-login")); err != nil {
		t.Fatal(err)
	}
	enable := usercmd.MFACeremony{
		TokenDigest: bytes.Repeat([]byte{1}, 32), BrowserDigest: bytes.Repeat([]byte{2}, 32), CSRFDigest: bytes.Repeat([]byte{3}, 32),
		UserID: user.ID, Purpose: usercmd.MFAEnable, SessionID: family.ID, UserVersion: 1, CredentialVersion: 1,
		Data: []byte("registration"), CreatedAt: now, ExpiresAt: now.Add(time.Minute),
	}
	if err := s.CreateMFACeremony(ctx, enable); err != nil {
		t.Fatal(err)
	}
	if _, err := migrations.Up(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ConsumePasskeyLogin(ctx, enable.TokenDigest, enable.BrowserDigest, enable.CSRFDigest, now); !errors.Is(err, usercmd.ErrSessionUnavailable) {
		t.Fatalf("registration used for direct login: %v", err)
	}
	login := usercmd.PasskeyLogin{
		TokenDigest: bytes.Repeat([]byte{4}, 32), BrowserDigest: enable.BrowserDigest, CSRFDigest: enable.CSRFDigest,
		Data: []byte("discoverable"), CreatedAt: now, ExpiresAt: now.Add(time.Minute),
	}
	if err := s.CreatePasskeyLogin(ctx, login); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ConsumeMFACeremony(ctx, login.TokenDigest, login.BrowserDigest, login.CSRFDigest, usercmd.MFALogin, now); !errors.Is(err, usercmd.ErrSessionUnavailable) {
		t.Fatalf("direct login used as second factor: %v", err)
	}
	got, err := s.ConsumeMFACeremony(ctx, enable.TokenDigest, enable.BrowserDigest, enable.CSRFDigest, enable.Purpose, now)
	if err != nil || !bytes.Equal(got.Data, enable.Data) {
		t.Fatalf("registration after upgrade: data=%q error=%v", got.Data, err)
	}
	t.Run("PasskeyLogin", func(t *testing.T) { checkPasskeyLogin(t, s, login) })
}

func checkPasskeyLogin(t *testing.T, s usercmd.MFAStore, login usercmd.PasskeyLogin) {
	ctx := t.Context()
	now := login.CreatedAt
	if err := s.CreatePasskeyLogin(ctx, login); !errors.Is(err, usercmd.ErrConflict) {
		t.Fatalf("duplicate challenge: %v", err)
	}
	for _, test := range []struct {
		name          string
		browser, csrf []byte
		at            time.Time
	}{
		{"browser", login.CSRFDigest, login.CSRFDigest, now},
		{"csrf", login.BrowserDigest, login.BrowserDigest, now},
		{"future", login.BrowserDigest, login.CSRFDigest, now.Add(-time.Nanosecond)},
		{"expired", login.BrowserDigest, login.CSRFDigest, login.ExpiresAt},
	} {
		data, err := s.ConsumePasskeyLogin(ctx, login.TokenDigest, test.browser, test.csrf, test.at)
		if !errors.Is(err, usercmd.ErrSessionUnavailable) || data != nil {
			t.Errorf("%s: data=%q error=%v", test.name, data, err)
		}
	}
	var successes atomic.Int32
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			data, err := s.ConsumePasskeyLogin(ctx, login.TokenDigest, login.BrowserDigest, login.CSRFDigest, now)
			if errors.Is(err, usercmd.ErrSessionUnavailable) && data == nil {
				return
			}
			if err != nil || !bytes.Equal(data, login.Data) {
				t.Errorf("concurrent consume: data=%q error=%v", data, err)
				return
			}
			successes.Add(1)
		})
	}
	wg.Wait()
	if got := successes.Load(); got != 1 {
		t.Fatalf("successful consumes = %d, want 1", got)
	}
	for _, test := range []struct {
		name   string
		change func(*usercmd.PasskeyLogin)
	}{
		{"no token", func(l *usercmd.PasskeyLogin) { l.TokenDigest = nil }},
		{"no browser", func(l *usercmd.PasskeyLogin) { l.BrowserDigest = nil }},
		{"no CSRF", func(l *usercmd.PasskeyLogin) { l.CSRFDigest = nil }},
		{"empty", func(l *usercmd.PasskeyLogin) { l.Data = nil }},
		{"oversized", func(l *usercmd.PasskeyLogin) { l.Data = make([]byte, 32769) }},
		{"zero lifetime", func(l *usercmd.PasskeyLogin) { l.ExpiresAt = now }},
		{"long lifetime", func(l *usercmd.PasskeyLogin) { l.ExpiresAt = now.Add(15*time.Minute + time.Nanosecond) }},
	} {
		bad := login
		test.change(&bad)
		if err := s.CreatePasskeyLogin(ctx, bad); !errors.Is(err, usercmd.ErrInvalid) {
			t.Errorf("%s: %v", test.name, err)
		}
	}
	for _, id := range []byte{5, 6} {
		login.TokenDigest = bytes.Repeat([]byte{id}, 32)
		if err := s.CreatePasskeyLogin(ctx, login); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := s.DeleteExpiredPasskeyLogins(ctx, login.ExpiresAt.Add(-time.Nanosecond), 100); err != nil || n != 0 {
		t.Fatalf("cleanup before deadline: count=%d error=%v", n, err)
	}
	for _, want := range []int{1, 1, 0} {
		if n, err := s.DeleteExpiredPasskeyLogins(ctx, login.ExpiresAt, 1); err != nil || n != want {
			t.Fatalf("bounded cleanup: count=%d error=%v, want %d", n, err, want)
		}
	}
}
