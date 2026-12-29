package main

import (
	"context"
	_ "embed"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/backoffice"
	"github.com/baldaworks/balda/core/internal/apps/balda"
	"github.com/baldaworks/balda/core/internal/apps/balda/paths"
	"github.com/baldaworks/balda/core/internal/apps/balda/shutdown"
	"github.com/baldaworks/balda/core/internal/apps/balda/state"
	"github.com/baldaworks/balda/core/internal/apps/balda/stateowner"
	"github.com/baldaworks/runtime/v2/appconfig"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"go.uber.org/fx"
)

//go:embed balda.yaml
var defaultBaldaConfig []byte

const shutdownTimeout = 10 * time.Second

type baldaConfigDocument struct {
	Runtime appconfig.RuntimeConfig `mapstructure:"runtime"`
	Balda   balda.BaldaConfig       `mapstructure:"balda"`
}

type preparedBaldaCommand struct {
	previous        previousSections
	workingDir      string
	stateDir        string
	doc             baldaConfigDocument
	baldaCfg        balda.Config
	runtimeLoadOpts appconfig.RuntimeLoadOptions
	ownerToken      string
	database        state.DatabaseConfig
}

var (
	validateBaldaApplicationFn = validateBaldaApplication
	preflightBaldaRuntimeFn    = preflightBaldaRuntime
)

func startCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:           "start",
		Short:         "Start Balda, Backoffice, and enabled integrations",
		Long:          "Apply embedded schema and data migrations, check user readiness, then start Balda, Backoffice, and enabled integrations.",
		SilenceErrors: true,
		SilenceUsage:  true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			prepared, err := loadBaldaCommandConfig()
			if err != nil {
				return err
			}
			if err := prepareSimpleVolume(cmd.Context(), prepared); err != nil {
				return fmt.Errorf("prepare Simple volume: %w", err)
			}
			owner, err := stateowner.Acquire(prepared.stateDir)
			if err != nil {
				return fmt.Errorf("acquire Balda state ownership: %w", err)
			}
			defer func() { _ = owner.Close() }()
			ctx, cancel := signal.NotifyContext(cmd.Context(), syscall.SIGINT, syscall.SIGTERM)
			defer cancel()
			if err := prepareQuickstart(ctx, &prepared); err != nil {
				return fmt.Errorf("prepare quickstart: %w", err)
			}
			prepared, err = prepareOwnedBaldaCommand(ctx, prepared, true, owner)
			if err != nil {
				return err
			}

			app := balda.App(
				prepared.baldaCfg,
				prepared.doc.Runtime,
				prepared.ownerToken,
				prepared.runtimeLoadOpts,
				defaultBaldaConfig,
			)

			if err := app.Start(ctx); err != nil {
				return fmt.Errorf("starting Balda app: %w", err)
			}

			logBaldaStartup()

			var runtimeErr error
			select {
			case <-ctx.Done():
			case signal := <-app.Wait():
				if signal.ExitCode != 0 {
					runtimeErr = fmt.Errorf("balda runtime requested shutdown with exit code %d", signal.ExitCode)
				}
			}
			shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), shutdownTimeout)
			defer shutdownCancel()
			if err := app.Stop(shutdownCtx); err != nil {
				if shutdown.IsExpected(err) {
					return runtimeErr
				}
				return fmt.Errorf("stopping Balda app: %w", err)
			}

			return runtimeErr
		},
	}

	return cmd
}

func validateCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:           "validate",
		Short:         "Validate Balda configuration",
		Long:          "Load and validate Balda configuration without starting the provider runtime.",
		SilenceErrors: true,
		SilenceUsage:  true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			prepared, err := loadBaldaCommandConfig()
			if err != nil {
				return err
			}
			if err := validateBaldaApplicationFn(prepared); err != nil {
				return err
			}
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), "balda validate: ok")
			return nil
		},
	}
	return cmd
}

func preflightCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:           "preflight",
		Short:         "Validate Balda configuration and base runtime readiness",
		Long:          "Load Balda configuration, validate app wiring, and start and stop the base runtime without launching an agent provider.",
		SilenceErrors: true,
		SilenceUsage:  true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			prepared, err := prepareBaldaCommand(cmd.Context(), false)
			if err != nil {
				return err
			}
			if err := validateBaldaApplicationFn(prepared); err != nil {
				return err
			}
			if err := preflightBaldaRuntimeFn(cmd.Context(), prepared); err != nil {
				return err
			}
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), "balda preflight: ok")
			return nil
		},
	}
	return cmd
}

func doctorCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:           "doctor",
		Short:         "Check Balda base-service readiness",
		Long:          "Load Balda configuration, validate app wiring, and preflight the base runtime without resolving or launching the selected agent provider.",
		SilenceErrors: true,
		SilenceUsage:  true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			prepared, err := prepareBaldaCommand(cmd.Context(), false)
			if err != nil {
				return err
			}
			if err := validateBaldaApplicationFn(prepared); err != nil {
				return err
			}
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), "doctor: validate ok")
			if err := preflightBaldaRuntimeFn(cmd.Context(), prepared); err != nil {
				return err
			}
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), "doctor: preflight ok")
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), "balda doctor: ok")
			return nil
		},
	}
	return cmd
}

func prepareBaldaCommand(ctx context.Context, requireUserReady bool) (preparedBaldaCommand, error) {
	prepared, err := loadBaldaCommandConfig()
	if err != nil {
		return preparedBaldaCommand{}, err
	}
	return prepareLoadedBaldaCommand(ctx, prepared, requireUserReady)
}

func prepareLoadedBaldaCommand(ctx context.Context, prepared preparedBaldaCommand, requireUserReady bool) (preparedBaldaCommand, error) {
	return prepareOwnedBaldaCommand(ctx, prepared, requireUserReady, nil)
}

func prepareOwnedBaldaCommand(ctx context.Context, prepared preparedBaldaCommand, requireUserReady bool, owner *stateowner.Owner) (preparedBaldaCommand, error) {
	if err := os.MkdirAll(prepared.stateDir, 0o700); err != nil {
		return preparedBaldaCommand{}, fmt.Errorf("create balda state dir: %w", err)
	}
	provider, err := state.Open(ctx, prepared.database)
	if err != nil {
		return preparedBaldaCommand{}, fmt.Errorf("open balda state provider: %w", err)
	}
	defer func() { _ = provider.Close() }()
	ownerToken, err := loadOrCreateBaldaOwnerTokenFromProvider(ctx, provider)
	if err != nil {
		return preparedBaldaCommand{}, fmt.Errorf("bootstrap balda owner token: %w", err)
	}
	if requireUserReady {
		server, err := prepared.baldaCfg.Balda.ResolveBackofficeServer()
		if err != nil {
			return preparedBaldaCommand{}, err
		}
		runtime, err := backoffice.NewRuntime(backoffice.ResolvedConfig{Server: server, Database: prepared.database}, provider)
		if err != nil {
			return preparedBaldaCommand{}, err
		}
		if err := runtime.ValidateReady(ctx); err != nil {
			return preparedBaldaCommand{}, fmt.Errorf("backoffice user readiness: %w; run balda backoffice bootstrap-admin", err)
		}
		if err := prepared.previous.importOnce(ctx, prepared.baldaCfg.Balda, provider.Integrations()); err != nil {
			return preparedBaldaCommand{}, fmt.Errorf("import previous transport configuration: %w", err)
		}
		prepared.previous = previousSections{}
	}
	// Only the server holds the state directory lock across recovery and
	// execution. Administrative commands can open the same live database.
	if owner != nil {
		if err := provider.PluginManagement().RecoverHookExecutions(ctx); err != nil {
			return preparedBaldaCommand{}, fmt.Errorf("recover interrupted hook executions: %w", err)
		}
	}
	prepared.ownerToken = ownerToken
	return prepared, nil
}

func loadBaldaCommandConfig() (preparedBaldaCommand, error) {
	workingDir, err := os.Getwd()
	if err != nil {
		return preparedBaldaCommand{}, fmt.Errorf("getting working directory: %w", err)
	}

	runtimeLoadOpts := appconfig.RuntimeLoadOptions{
		WorkingDir: workingDir,
		ConfigDir:  viper.GetString("config_dir"),
		Profile:    viper.GetString("profile"),
	}

	var doc baldaConfigDocument
	selectedProfile, previous, err := loadBaldaInfrastructure(
		runtimeLoadOpts,
		appconfig.AppLoadOptions{
			AppName:            "balda",
			DefaultsYAML:       defaultBaldaConfig,
			UseDotConfigAppDir: true,
		},
		&doc,
	)
	if err != nil {
		return preparedBaldaCommand{}, err
	}
	runtimeLoadOpts.Profile = selectedProfile
	baldaCfg := balda.Config{Balda: doc.Balda}
	if err := baldaCfg.Validate(); err != nil {
		return preparedBaldaCommand{}, err
	}

	if _, err := doc.Balda.ResolveACPStartupTimeout(); err != nil {
		return preparedBaldaCommand{}, err
	}
	if err := applyBaldaLogging(doc.Balda.Logger); err != nil {
		return preparedBaldaCommand{}, fmt.Errorf("configure balda logging: %w", err)
	}

	stateWorkingDir, err := paths.ResolveWorkingDir(baldaCfg.Balda.WorkingDir)
	if err != nil {
		return preparedBaldaCommand{}, err
	}
	stateDir, err := paths.ResolveStateDir(stateWorkingDir, baldaCfg.Balda.StateDir)
	if err != nil {
		return preparedBaldaCommand{}, fmt.Errorf("resolve balda state_dir: %w", err)
	}
	database, err := baldaCfg.Balda.Database.Resolve(stateWorkingDir, stateDir)
	if err != nil {
		return preparedBaldaCommand{}, err
	}
	if _, err := baldaCfg.Balda.ResolveHTTP(); err != nil {
		return preparedBaldaCommand{}, err
	}
	if _, err := baldaCfg.Balda.ResolveSharedBackofficeServer(); err != nil {
		return preparedBaldaCommand{}, err
	}
	return preparedBaldaCommand{
		previous:        previous,
		workingDir:      workingDir,
		stateDir:        stateDir,
		doc:             doc,
		baldaCfg:        baldaCfg,
		runtimeLoadOpts: runtimeLoadOpts,
		database:        database,
	}, nil
}

func validateBaldaApplication(prepared preparedBaldaCommand) error {
	if err := fx.ValidateApp(
		balda.Module(
			prepared.baldaCfg,
			prepared.doc.Runtime,
			prepared.ownerToken,
			prepared.runtimeLoadOpts,
			defaultBaldaConfig,
		),
	); err != nil {
		return fmt.Errorf("validate Balda app: %w", err)
	}
	return nil
}

func preflightBaldaRuntime(ctx context.Context, prepared preparedBaldaCommand) error {
	if err := balda.PreflightRuntime(ctx, prepared.baldaCfg, prepared.doc.Runtime, prepared.runtimeLoadOpts); err != nil {
		return fmt.Errorf("preflight Balda runtime: %w", err)
	}
	return nil
}
