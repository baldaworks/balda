//go:build integration

package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/statetest"
)

func TestPreflightCommandRunsRuntimeCheck(t *testing.T) {
	workingDir := t.TempDir()
	statetest.SeedSQLite(t, filepath.Join(workingDir, baldaRuntimeStatePath, "state.db"))
	if err := writeFile(filepath.Join(workingDir, ".config", "balda", "config.yaml"), `runtime:
  providers:
    balda_agent:
      type: opencode_acp
      opencode_acp:
        model: opencode/big-pickle
balda:
  provider: balda_agent
  telegram:
    token: test-token
`); err != nil {
		t.Fatalf("write balda config: %v", err)
	}
	originalWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd: %v", err)
	}
	if err := os.Chdir(workingDir); err != nil {
		t.Fatalf("Chdir: %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(originalWD) })

	originalValidate := validateBaldaApplicationFn
	originalPreflight := preflightBaldaRuntimeFn
	t.Cleanup(func() {
		validateBaldaApplicationFn = originalValidate
		preflightBaldaRuntimeFn = originalPreflight
	})

	validated := false
	preflighted := false
	validateBaldaApplicationFn = func(prepared preparedBaldaCommand) error {
		validated = prepared.baldaCfg.Balda.Provider == testBaldaProvider
		return nil
	}
	preflightBaldaRuntimeFn = func(_ context.Context, prepared preparedBaldaCommand) error {
		preflighted = prepared.baldaCfg.Balda.Provider == testBaldaProvider
		return nil
	}

	cmd, err := newRootCommand()
	if err != nil {
		t.Fatalf("newRootCommand: %v", err)
	}
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"preflight"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("Execute(preflight): %v", err)
	}
	if !validated {
		t.Fatal("preflight command did not validate the app first")
	}
	if !preflighted {
		t.Fatal("preflight command did not invoke runtime preflight hook")
	}
	if got := out.String(); !strings.Contains(got, "balda preflight: ok") {
		t.Fatalf("preflight output = %q, want success message", got)
	}
}

func TestDoctorCommandRunsValidationAndRuntimeCheck(t *testing.T) {
	workingDir := t.TempDir()
	statetest.SeedSQLite(t, filepath.Join(workingDir, baldaRuntimeStatePath, "state.db"))
	if err := writeFile(filepath.Join(workingDir, ".config", "balda", "config.yaml"), `runtime:
  providers:
    balda_agent:
      type: opencode_acp
      opencode_acp:
        model: opencode/big-pickle
balda:
  provider: balda_agent
  telegram:
    token: test-token
`); err != nil {
		t.Fatalf("write balda config: %v", err)
	}
	originalWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd: %v", err)
	}
	if err := os.Chdir(workingDir); err != nil {
		t.Fatalf("Chdir: %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(originalWD) })

	originalValidate := validateBaldaApplicationFn
	originalPreflight := preflightBaldaRuntimeFn
	t.Cleanup(func() {
		validateBaldaApplicationFn = originalValidate
		preflightBaldaRuntimeFn = originalPreflight
	})

	validated := false
	preflighted := false
	validateBaldaApplicationFn = func(prepared preparedBaldaCommand) error {
		validated = prepared.baldaCfg.Balda.Provider == testBaldaProvider
		return nil
	}
	preflightBaldaRuntimeFn = func(_ context.Context, prepared preparedBaldaCommand) error {
		preflighted = prepared.baldaCfg.Balda.Provider == testBaldaProvider
		return nil
	}

	cmd, err := newRootCommand()
	if err != nil {
		t.Fatalf("newRootCommand: %v", err)
	}
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"doctor"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("Execute(doctor): %v", err)
	}
	if !validated {
		t.Fatal("doctor command did not invoke validation hook")
	}
	if !preflighted {
		t.Fatal("doctor command did not invoke runtime preflight hook")
	}
	got := out.String()
	for _, want := range []string{"doctor: validate ok", "doctor: preflight ok", "balda doctor: ok"} {
		if !strings.Contains(got, want) {
			t.Fatalf("doctor output = %q, want marker %q", got, want)
		}
	}
}
