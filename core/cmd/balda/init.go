package main

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/baldaworks/balda/core/internal/apps/backoffice"
	"github.com/baldaworks/balda/core/internal/apps/balda/auth"
	"github.com/baldaworks/balda/core/internal/apps/balda/state"
	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

const (
	baldaConfigFileName   = "config.yaml"
	baldaConfigRelDir     = ".config/balda"
	baldaRuntimeStatePath = ".config/balda"
	baldaDotEnvFileName   = ".env"
)

const baldaConfigGitignoreContent = "*\n!.gitignore\n"

const (
	baldaInitCodexModel      = "gpt-5-codex"
	baldaInitClaudeCodeModel = "claude-sonnet-4-6"
)

const baldaInitGlobalInstructionExample = "You are my balda agent.\nPrefer concise, actionable answers.\nUse balda.providers.start without a locator when you want a subagent in the current chat context.\nUse balda.workspace import/export instead of manual branch landing when workspace mode is enabled."

type baldaTokenStorageMode string

const (
	baldaTokenStorageEnv    baldaTokenStorageMode = "env"
	baldaTokenStorageConfig baldaTokenStorageMode = "config"
)

type baldaInitAgentTemplate struct {
	ID           string
	Type         string
	Model        string
	DetectBinary []string
}

var baldaInitAgentTemplates = []baldaInitAgentTemplate{
	{ID: "codex", Type: "codex_acp", Model: baldaInitCodexModel, DetectBinary: []string{"codex"}},
	{ID: "opencode", Type: "opencode_acp", Model: "opencode/big-pickle", DetectBinary: []string{"opencode"}},
	{ID: "copilot", Type: "copilot_acp", Model: "gpt-5-codex", DetectBinary: []string{"copilot"}},
	{ID: "gemini", Type: "gemini_acp", Model: "gemini-3-flash-preview", DetectBinary: []string{"gemini"}},
	{ID: "claude_code", Type: "claude_code_acp", Model: baldaInitClaudeCodeModel, DetectBinary: []string{"claude"}},
}

func initCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "init",
		Short: "Initialize balda config in the current repository",
		Long:  "Create .config/balda/config.yaml with balda defaults and autodetected runtime agents.",
		RunE: func(_ *cobra.Command, _ []string) error {
			workingDir, err := os.Getwd()
			if err != nil {
				return fmt.Errorf("getting working directory: %w", err)
			}

			baldaConfigDir := filepath.Join(workingDir, baldaConfigRelDir)
			if err := os.MkdirAll(baldaConfigDir, 0o700); err != nil {
				return fmt.Errorf("create balda config directory: %w", err)
			}
			gitignorePath := filepath.Join(baldaConfigDir, ".gitignore")
			if _, err := os.Stat(gitignorePath); err != nil {
				if !os.IsNotExist(err) {
					return fmt.Errorf("stat %s: %w", gitignorePath, err)
				}
				if err := os.WriteFile(gitignorePath, []byte(baldaConfigGitignoreContent), 0o600); err != nil {
					return fmt.Errorf("write %s: %w", gitignorePath, err)
				}
			}

			configPath := filepath.Join(baldaConfigDir, baldaConfigFileName)
			if _, err := os.Stat(configPath); err == nil {
				return fmt.Errorf("%s already exists", configPath)
			} else if !os.IsNotExist(err) {
				return fmt.Errorf("stat %s: %w", configPath, err)
			}

			doc, agentIDs, err := buildBaldaInitDocument(workingDir)
			if err != nil {
				return err
			}

			interactive := baldaInitIsInteractive()
			inputReader := bufio.NewReader(baldaInitInput)
			selectedBaldaProvider, err := chooseBaldaProvider(agentIDs, inputReader, baldaInitOutput, interactive)
			if err != nil {
				return err
			}

			baldaSection, ok := toStringAnyMap(doc["balda"])
			if !ok {
				return fmt.Errorf("balda section is missing from generated config")
			}
			baldaSection["provider"] = selectedBaldaProvider
			if existing, exists := baldaSection["global_instruction"]; !exists || strings.TrimSpace(fmt.Sprintf("%v", existing)) == "" {
				baldaSection["global_instruction"] = baldaInitGlobalInstructionExample
			}
			doc["balda"] = baldaSection
			telegramToken, bot, promptErr := promptBaldaTelegramToken(inputReader, baldaInitOutput, interactive)
			if promptErr != nil {
				return promptErr
			}
			tokenStorageMode, err := chooseBaldaTelegramTokenStorage(inputReader, baldaInitOutput, interactive)
			if err != nil {
				return err
			}
			telegramSection, ok := toStringAnyMap(baldaSection["telegram"])
			if !ok {
				return fmt.Errorf("balda.telegram section is missing from generated config")
			}
			var storageTarget string
			switch tokenStorageMode {
			case baldaTokenStorageEnv:
				telegramSection["token"] = ""
				dotEnvPath := filepath.Join(workingDir, baldaDotEnvFileName)
				if err := upsertBaldaTelegramTokenEnv(dotEnvPath, telegramToken); err != nil {
					return err
				}
				storageTarget = dotEnvPath
			case baldaTokenStorageConfig:
				telegramSection["token"] = telegramToken
				storageTarget = filepath.Join(workingDir, baldaConfigRelDir, baldaConfigFileName)
			default:
				return fmt.Errorf("unsupported telegram token storage mode %q", tokenStorageMode)
			}
			baldaSection["telegram"] = telegramSection
			doc["balda"] = baldaSection

			stateDir, database, err := resolveBaldaInitDatabase(workingDir, doc)
			if err != nil {
				return fmt.Errorf("resolve balda state_dir: %w", err)
			}
			if err := os.MkdirAll(stateDir, 0o700); err != nil {
				return fmt.Errorf("create Balda runtime state directory: %w", err)
			}
			ownerToken, err := loadOrCreateBaldaOwnerToken(context.Background(), database)
			if err != nil {
				return fmt.Errorf("bootstrap balda owner token: %w", err)
			}

			content, err := yaml.Marshal(doc)
			if err != nil {
				return fmt.Errorf("marshal balda config: %w", err)
			}

			if err := os.WriteFile(configPath, content, 0o600); err != nil {
				return fmt.Errorf("write %s: %w", configPath, err)
			}
			adminPassword, err := bootstrapInitialAdmin(context.Background(), database)
			if err != nil {
				return fmt.Errorf("bootstrap initial Backoffice administrator: %w", err)
			}
			defer zeroPassword(adminPassword)

			_, _ = fmt.Fprintf(baldaInitOutput, "balda initialized successfully\n")
			_, _ = fmt.Fprintf(baldaInitOutput, "config: %s\n", configPath)
			if database.Type == databaseTypeSQLite {
				_, _ = fmt.Fprintf(baldaInitOutput, "state db: %s\n", database.SQLite.Path)
			} else {
				_, _ = fmt.Fprintf(baldaInitOutput, "state database: %s\n", database.Type)
			}
			_, _ = fmt.Fprintf(baldaInitOutput, "Balda provider: %s\n", selectedBaldaProvider)
			_, _ = fmt.Fprintf(baldaInitOutput, "telegram token stored in: %s\n", storageTarget)
			_, _ = fmt.Fprintf(baldaInitOutput, "start command: balda start\n")
			_, _ = fmt.Fprintf(baldaInitOutput, "auth command: %s\n", auth.BuildOwnerAuthCommand(ownerToken))
			_, _ = fmt.Fprintf(baldaInitOutput, "auth link: %s\n", auth.BuildOwnerAuthLink(bot.username, ownerToken))
			_, _ = fmt.Fprintf(baldaInitOutput, "Backoffice administrator: %s\n", usercmd.PrimaryUsername)
			_, _ = fmt.Fprintf(baldaInitOutput, "Backoffice password: %s\n", adminPassword)

			return nil
		},
	}

	return cmd
}

func bootstrapInitialAdmin(ctx context.Context, database state.DatabaseConfig) ([]byte, error) {
	password, err := baldaGenerateAdminPassword()
	if err != nil {
		return nil, err
	}
	server, err := (backoffice.ServerConfig{}).Resolve()
	if err != nil {
		zeroPassword(password)
		return nil, err
	}
	runtime, err := backoffice.OpenRuntime(ctx, backoffice.ResolvedConfig{Server: server, Database: database})
	if err != nil {
		zeroPassword(password)
		return nil, err
	}
	defer func() { _ = runtime.Close() }()
	if _, err := runtime.BootstrapAdmin(ctx, backoffice.BootstrapInput{Username: usercmd.PrimaryUsername, Password: password}); err != nil {
		zeroPassword(password)
		return nil, err
	}
	return password, nil
}
