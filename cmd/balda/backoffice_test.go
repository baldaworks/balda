//go:build unit || (!integration && !e2e)

package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestReadBackofficePassword(t *testing.T) {
	t.Parallel()
	password, err := readBackofficePassword(strings.NewReader("correct horse battery staple\n"))
	if err != nil || string(password) != "correct horse battery staple" {
		t.Fatalf("readBackofficePassword() = %q, %v", password, err)
	}
	zeroPassword(password)
	if _, err := readBackofficePassword(strings.NewReader("short\n")); err == nil {
		t.Fatal("short password accepted")
	}
}

func TestBackofficeRecoveryRequiresExplicitConfirmationBeforeOpeningState(t *testing.T) {
	t.Chdir(t.TempDir())
	command, err := newRootCommand()
	if err != nil {
		t.Fatal(err)
	}
	command.SetOut(&bytes.Buffer{})
	command.SetErr(&bytes.Buffer{})
	command.SetArgs([]string{"backoffice", "recover-2fa", "--username", "admin"})
	if err := command.Execute(); err == nil || !strings.Contains(err.Error(), "--confirm") {
		t.Fatalf("unconfirmed recovery = %v", err)
	}
}
