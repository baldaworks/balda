//go:build e2e

package main

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/backoffice/security"
	"github.com/baldaworks/balda/core/internal/apps/balda/state"
	"github.com/baldaworks/balda/core/internal/apps/balda/statetest"
	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/userpassword"
)

func TestStartRequiresAdministratorBeforeChannelConstruction(t *testing.T) {
	workingDir := t.TempDir()
	t.Chdir(workingDir)
	if err := writeFile(filepath.Join(workingDir, ".config", "balda", "config.yaml"), `runtime:
  providers:
    balda_agent:
      type: opencode_acp
      opencode_acp:
        model: opencode/big-pickle
balda:
  provider: balda_agent
  telegram:
    token: invalid-test-token
  state_dir: .config/balda
`); err != nil {
		t.Fatal(err)
	}
	command, err := newRootCommand()
	if err != nil {
		t.Fatal(err)
	}
	command.SetOut(&bytes.Buffer{})
	command.SetErr(&bytes.Buffer{})
	command.SetArgs([]string{"start"})
	err = command.Execute()
	if err == nil || !strings.Contains(err.Error(), "bootstrap-admin") {
		t.Fatalf("Start() error = %v, want administrator bootstrap instruction", err)
	}
	if _, statErr := os.Stat(filepath.Join(workingDir, ".config", "balda", "state.db")); statErr != nil {
		t.Fatalf("embedded migrations did not create selected database: %v", statErr)
	}
}

func TestStartMigrationFailureDoesNotBindBackoffice(t *testing.T) {
	workingDir := t.TempDir()
	t.Chdir(workingDir)
	reserved, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := reserved.Addr().String()
	if err := reserved.Close(); err != nil {
		t.Fatal(err)
	}
	config := fmt.Sprintf(`runtime:
  providers:
    balda_agent:
      type: opencode_acp
      opencode_acp:
        model: opencode/big-pickle
balda:
  provider: balda_agent
  telegram:
    token: invalid-test-token
  state_dir: .config/balda
  backoffice:
    listen_addr: %q
    public_url: "http://127.0.0.1:8095"
`, address)
	if err := writeFile(filepath.Join(workingDir, ".config", "balda", "config.yaml"), config); err != nil {
		t.Fatal(err)
	}
	if err := writeFile(filepath.Join(workingDir, ".config", "balda", "state.db"), "not a sqlite database"); err != nil {
		t.Fatal(err)
	}
	command, err := newRootCommand()
	if err != nil {
		t.Fatal(err)
	}
	command.SetOut(&bytes.Buffer{})
	command.SetErr(&bytes.Buffer{})
	command.SetArgs([]string{"start"})
	if err := command.Execute(); err == nil {
		t.Fatal("start succeeded with invalid database")
	}
	listener, err := net.Listen("tcp", address)
	if err != nil {
		t.Fatalf("Backoffice address remained bound after migration failure: %v", err)
	}
	_ = listener.Close()
}

func TestStartUpgradesUsersBeforeAdministratorReadiness(t *testing.T) {
	t.Setenv("BALDA_SECURITY_KEY", base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{43}, 32)))
	fixture := readUserUpgradeFixture(t)
	workingDir := t.TempDir()
	t.Chdir(workingDir)
	if err := writeFile(filepath.Join(workingDir, ".config", "balda", "config.yaml"), `runtime:
  providers:
    balda_agent:
      type: opencode_acp
      opencode_acp:
        model: opencode/big-pickle
balda:
  provider: balda_agent
  telegram:
    token: invalid-test-token
  state_dir: .config/balda
`); err != nil {
		t.Fatal(err)
	}
	databasePath := filepath.Join(workingDir, ".config", "balda", "state.db")
	seedUserUpgradeDatabase(t, databasePath, fixture)
	if _, err := prepareBaldaCommand(t.Context(), true); err != nil {
		t.Fatalf("startup after user migration: %v", err)
	}
	provider, err := state.Open(t.Context(), state.DatabaseConfig{
		Type: "sqlite", SQLite: state.SQLiteConfig{Path: databasePath},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = provider.Close() }()
	records, err := provider.Integrations().List(t.Context())
	if err != nil || len(records) != 1 || records[0].ChannelType != "telegram" || records[0].AccountKey != "" {
		t.Fatalf("expected one offline imported bot, count=%d err=%v", len(records), err)
	}
	rev := records[0].Revision
	if _, found, err := provider.Users().GetUserByIntegration(t.Context(), string(rev.ID), "telegram", "101"); err != nil || found {
		t.Fatalf("owner exposed before verification: found=%t err=%v", found, err)
	}
	if err := provider.Integrations().ConfirmOrigin(t.Context(), rev, "42", "global"); err != nil {
		t.Fatal(err)
	}
	owner, found, err := provider.Users().GetUserByIntegration(t.Context(), string(rev.ID), "telegram", "101")

	if err != nil || !found || !owner.Primary || owner.Credential.State != usercmd.CredentialStateTemporary {
		t.Fatalf("owner after startup readiness check = %+v, found=%t, err=%v", owner, found, err)
	}
}

func TestBackofficeRecoveryConfirmedCLI(t *testing.T) {
	workingDir := t.TempDir()
	t.Chdir(workingDir)
	if err := writeFile(filepath.Join(workingDir, ".config", "balda", "config.yaml"), `runtime:
  providers:
    balda_agent:
      type: opencode_acp
      opencode_acp:
        model: opencode/big-pickle
balda:
  provider: balda_agent
  state_dir: .config/balda
`); err != nil {
		t.Fatal(err)
	}
	p, err := state.NewSQLiteProvider(t.Context(), statetest.SeedSQLite(t, filepath.Join(workingDir, ".config", "balda", "state.db")))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = p.Close() }()
	now := time.Now().UTC()
	hash, err := userpassword.Hash([]byte("correct horse battery staple"))
	if err != nil {
		t.Fatal(err)
	}
	u := usercmd.User{ID: "recover-cli", DisplayName: "Recovery", Username: "recovery", NormalizedUsername: "recovery", Role: usercmd.RoleAdministrator, Status: usercmd.StatusActive, Credential: usercmd.Credential{State: usercmd.CredentialStateActive, Version: 1}, Version: 1, CreatedAt: now, UpdatedAt: now}
	audit := usercmd.AuditEvent{ID: "create-cli", Action: usercmd.AuditActionCredentialChanged, Outcome: usercmd.AuditOutcomeSucceeded, TargetType: usercmd.AuditTargetUser, TargetID: u.ID, Source: "test", OccurredAt: now}
	if err := p.Users().CreateUser(t.Context(), u, usercmd.CredentialSecret{UserID: u.ID, PasswordHash: hash}, audit); err != nil {
		t.Fatal(err)
	}
	service, err := security.NewService(p.Users(), security.Config{AccessTTL: time.Minute, RefreshTTL: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	credentials, err := service.Login(t.Context(), u.Username, []byte("correct horse battery staple"))
	if err != nil {
		t.Fatal(err)
	}
	principal, err := service.ValidateAccess(t.Context(), credentials.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	audit.ID = "enable-cli"
	audit.Action = usercmd.AuditActionMFAEnabled
	err = p.Users().ApplyMFAChange(t.Context(), usercmd.MFAChange{UserID: u.ID, ExpectedUserVersion: 1, ExpectedCredentialVersion: 1, Purpose: usercmd.MFAEnable, BoundSessionID: principal.FamilyID, ExpectedSessionVersion: principal.Version, ChangedAt: now, Audit: audit, Credential: usercmd.MFACredential{ID: "cli-key", UserID: u.ID, RPID: "localhost", CredentialID: []byte("credential"), PublicKey: []byte("public-key"), Data: []byte(`{}`), CreatedAt: now}})
	if err != nil {
		t.Fatal(err)
	}
	for index, username := range []string{"missing", "recovery", "recovery"} {
		command, err := newRootCommand()
		if err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		command.SetOut(&out)
		command.SetErr(&bytes.Buffer{})
		command.SilenceUsage = true
		command.SetArgs([]string{"backoffice", "recover-2fa", "--username", username, "--confirm"})
		err = command.Execute()
		if index == 1 {
			if err != nil {
				t.Fatal(err)
			}
			if out.String() != "2FA disabled for recovery; browser sessions revoked\n" {
				t.Fatalf("unexpected recovery output %q", out.String())
			}
		} else if err == nil || out.Len() != 0 {
			t.Fatalf("failed target recovery err=%v output=%q", err, out.String())
		}
	}
	profile, err := p.Users().GetMFAProfile(t.Context(), u.ID)
	if err != nil || profile.Enabled {
		t.Fatalf("profile=%+v err=%v", profile, err)
	}
	secret, _, err := p.Users().GetCredentialSecret(t.Context(), u.ID)
	if err != nil || secret.PasswordHash != hash {
		t.Fatalf("password changed: %v", err)
	}
}
