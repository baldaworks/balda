//go:build unit || (!integration && !e2e)

package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInitCommand_RejectsUnsupportedClaudecodeBinaryName(t *testing.T) {
	setDetectedBinaries(t, "claudecode")

	if _, _, err := buildBaldaInitDocument(t.TempDir()); err == nil {
		t.Fatal("buildBaldaInitDocument succeeded with only claudecode in PATH, want error")
	} else if !strings.Contains(err.Error(), "codex, opencode, copilot, gemini, claude") {
		t.Fatalf("buildBaldaInitDocument error = %v, want supported CLI list with claude", err)
	}
}

func TestInitCommand_FailsWhenNoSupportedAgentCLIFound(t *testing.T) {
	_ = setWorkingDir(t)
	setDetectedBinaries(t)
	setDetectedBaseBranch(t, "", fmt.Errorf("not a git repo"))

	prevInput := baldaInitInput
	prevOutput := baldaInitOutput
	prevInteractive := baldaInitIsInteractive
	t.Cleanup(func() {
		baldaInitInput = prevInput
		baldaInitOutput = prevOutput
		baldaInitIsInteractive = prevInteractive
	})

	baldaInitInput = strings.NewReader("")
	baldaInitOutput = &bytes.Buffer{}
	baldaInitIsInteractive = func() bool { return false }

	cmd := initCommand()
	cmd.SetArgs([]string{})
	err := cmd.Execute()
	if err == nil {
		t.Fatal("expected error when no supported agent CLI is detected")
	}
	if !strings.Contains(err.Error(), "no supported agent CLI detected") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestInitCommand_FailsWhenConfigAlreadyExists(t *testing.T) {
	workingDir := setWorkingDir(t)
	setDetectedBinaries(t, "codex")
	setDetectedBaseBranch(t, "", fmt.Errorf("not a git repo"))

	configPath := filepath.Join(workingDir, baldaConfigRelDir, baldaConfigFileName)
	if err := os.MkdirAll(filepath.Dir(configPath), 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(configPath, []byte("balda:\n  provider: existing\n"), 0o600); err != nil {
		t.Fatalf("write existing config: %v", err)
	}

	cmd := initCommand()
	cmd.SetArgs([]string{})
	err := cmd.Execute()
	if err == nil {
		t.Fatal("expected error when balda config already exists")
	}
	if !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("unexpected error: %v", err)
	}

	gitignorePath := filepath.Join(workingDir, baldaConfigRelDir, ".gitignore")
	content, readErr := os.ReadFile(gitignorePath)
	if readErr != nil {
		t.Fatalf("read %s: %v", gitignorePath, readErr)
	}
	if got, want := string(content), baldaConfigGitignoreContent; got != want {
		t.Fatalf("%s content = %q, want %q", gitignorePath, got, want)
	}
}

func TestChooseBaldaProvider_NonInteractivePicksTopPriority(t *testing.T) {
	got, err := chooseBaldaProvider([]string{"codex", "opencode"}, strings.NewReader(""), &bytes.Buffer{}, false)
	if err != nil {
		t.Fatalf("chooseBaldaProvider: %v", err)
	}
	if got != "codex" {
		t.Fatalf("selected = %q, want codex", got)
	}
}

func TestChooseBaldaProvider_InteractiveSelectionByNumber(t *testing.T) {
	var out bytes.Buffer
	got, err := chooseBaldaProvider([]string{"alpha", "beta"}, strings.NewReader("2\n"), &out, true)
	if err != nil {
		t.Fatalf("chooseBaldaProvider: %v", err)
	}
	if got != "beta" {
		t.Fatalf("selected = %q, want beta", got)
	}
}

func TestChooseBaldaTelegramTokenStorage_NonInteractiveDefaultsEnv(t *testing.T) {
	got, err := chooseBaldaTelegramTokenStorage(strings.NewReader(""), &bytes.Buffer{}, false)
	if err != nil {
		t.Fatalf("chooseBaldaTelegramTokenStorage: %v", err)
	}
	if got != baldaTokenStorageEnv {
		t.Fatalf("storage = %q, want %q", got, baldaTokenStorageEnv)
	}
}

func TestChooseBaldaTelegramTokenStorage_InteractiveSelection(t *testing.T) {
	var out bytes.Buffer
	got, err := chooseBaldaTelegramTokenStorage(strings.NewReader("2\n"), &out, true)
	if err != nil {
		t.Fatalf("chooseBaldaTelegramTokenStorage: %v", err)
	}
	if got != baldaTokenStorageConfig {
		t.Fatalf("storage = %q, want %q", got, baldaTokenStorageConfig)
	}
}

func TestInitCommand_FailsWhenTelegramTokenMissing(t *testing.T) {
	_ = setWorkingDir(t)
	setDetectedBinaries(t, "codex")
	setDetectedBaseBranch(t, "main", nil)
	setBaldaInitBotIdentityLoader(t, func(_ context.Context, _ string) (botIdentity, error) {
		return botIdentity{username: "BaldaBot"}, nil
	})

	prevInput := baldaInitInput
	prevOutput := baldaInitOutput
	prevInteractive := baldaInitIsInteractive
	t.Cleanup(func() {
		baldaInitInput = prevInput
		baldaInitOutput = prevOutput
		baldaInitIsInteractive = prevInteractive
	})

	baldaInitInput = strings.NewReader("")
	baldaInitOutput = &bytes.Buffer{}
	baldaInitIsInteractive = func() bool { return false }

	cmd := initCommand()
	cmd.SetArgs([]string{})
	err := cmd.Execute()
	if err == nil {
		t.Fatal("expected error when telegram token is missing")
	}
	if !strings.Contains(err.Error(), "balda.telegram.token is required") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestInitCommand_FailsWhenTelegramTokenValidationFails(t *testing.T) {
	_ = setWorkingDir(t)
	setDetectedBinaries(t, "codex")
	setDetectedBaseBranch(t, "main", nil)
	setBaldaInitBotIdentityLoader(t, func(_ context.Context, _ string) (botIdentity, error) {
		return botIdentity{}, fmt.Errorf("invalid bot token")
	})

	prevInput := baldaInitInput
	prevOutput := baldaInitOutput
	prevInteractive := baldaInitIsInteractive
	t.Cleanup(func() {
		baldaInitInput = prevInput
		baldaInitOutput = prevOutput
		baldaInitIsInteractive = prevInteractive
	})

	baldaInitInput = strings.NewReader("bad-token\n")
	baldaInitOutput = &bytes.Buffer{}
	baldaInitIsInteractive = func() bool { return false }

	cmd := initCommand()
	cmd.SetArgs([]string{})
	err := cmd.Execute()
	if err == nil {
		t.Fatal("expected validation error for invalid telegram token")
	}
	if !strings.Contains(err.Error(), "validate balda.telegram.token") {
		t.Fatalf("unexpected error: %v", err)
	}
}
