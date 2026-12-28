package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/baldaworks/balda/internal/apps/backoffice"
	"github.com/baldaworks/balda/internal/apps/balda"
	"github.com/baldaworks/balda/internal/apps/balda/state"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

func setupCodeCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "setup-code",
		Short: "Issue a one-time code for a pending Quickstart installation",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			out, ok := cmd.OutOrStdout().(*os.File)
			if !ok || !term.IsTerminal(int(out.Fd())) {
				return errors.New("setup-code requires an interactive terminal")
			}
			prepared, err := loadBaldaCommandConfig()
			if err != nil {
				return err
			}
			store, err := openQuickstart(cmd.Context(), &prepared, false)
			if err != nil {
				return err
			}
			defer func() { _ = store.Close() }()
			code, err := backoffice.IssueSetupCode(cmd.Context(), store)
			if err != nil {
				return err
			}
			defer clear(code)
			_, err = fmt.Fprintf(out, "%s\n", code)
			return err
		},
	}
}

func prepareQuickstart(ctx context.Context, prepared *preparedBaldaCommand) error {
	if os.Getenv("BALDA_QUICKSTART") == "" {
		return nil
	}
	store, err := openQuickstart(ctx, prepared, true)
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()
	pending, err := store.Pending(ctx)
	if err != nil || !pending {
		return err
	}
	config, err := prepared.baldaCfg.Balda.ResolveHTTP()
	if err != nil {
		return err
	}
	return balda.ServeSetup(ctx, config.ListenAddr, config.BasePath, store)
}

func openQuickstart(ctx context.Context, prepared *preparedBaldaCommand, allowNew bool) (*state.Installation, error) {
	mode := os.Getenv("BALDA_QUICKSTART")
	cfg := &prepared.baldaCfg.Balda
	broker, err := cfg.NATS.Normalized()
	if err != nil {
		return nil, err
	}
	switch mode {
	case "simple":
		if prepared.database.Type != "sqlite" || !broker.Embedded || len(broker.URLs) != 0 {
			return nil, errors.New("simple requires SQLite and embedded JetStream")
		}
	case "advanced":
		if prepared.database.Type != "postgres" || broker.Embedded || len(broker.URLs) == 0 {
			return nil, errors.New("advanced requires PostgreSQL and external JetStream")
		}
	default:
		return nil, errors.New("BALDA_QUICKSTART must be simple or advanced")
	}
	if cfg.Security.Key != "" {
		return nil, errors.New("quickstart requires its own persistent security key")
	}
	key, fresh, err := installationKey(prepared.stateDir, allowNew)
	if err != nil {
		return nil, err
	}
	fingerprint := sha256.Sum256([]byte("balda-installation:" + mode + ":" + key))
	store, err := state.OpenInstallation(ctx, prepared.database, fmt.Sprintf("%x", fingerprint), fresh)
	if err != nil {
		return nil, err
	}
	cfg.Quickstart = mode
	cfg.Security.Key = key
	prepared.doc.Balda = *cfg
	return store, nil
}

func installationKey(dir string, allowNew bool) (string, bool, error) {
	path := filepath.Join(dir, "installation.key")
	info, err := os.Lstat(path)
	if err == nil {
		if !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 || info.Size() != 44 {
			return "", false, errors.New("invalid installation key file or permissions")
		}
		key, err := os.ReadFile(path)
		if err != nil {
			return "", false, err
		}
		raw, err := base64.StdEncoding.Strict().DecodeString(string(key))
		if err != nil || len(raw) != 32 {
			return "", false, errors.New("invalid installation key")
		}
		return string(key), false, nil
	}
	if !allowNew || !errors.Is(err, os.ErrNotExist) {
		return "", false, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", false, err
	}
	for _, entry := range entries {
		if entry.Name() != "balda.lock" {
			return "", false, errors.New("missing installation key on an existing volume")
		}
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", false, err
	}
	key := base64.StdEncoding.EncodeToString(raw)
	tmp, err := os.CreateTemp(dir, ".installation-*")
	if err != nil {
		return "", false, err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err = tmp.WriteString(key); err == nil {
		err = tmp.Sync()
	}
	if err = errors.Join(err, tmp.Close()); err != nil {
		return "", false, err
	}
	if err := os.Link(tmp.Name(), path); err != nil {
		return "", false, err
	}
	return key, true, nil
}
