package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

// The Compose volume is mounted one level above the live state. A crash
// during migrations can only leave an unpublished staging directory.
func prepareSimpleVolume(ctx context.Context, prepared preparedBaldaCommand) error {
	pair := os.Getenv("BALDA_SIMPLE_IDENTITY_DIR")
	if pair == "" {
		return nil
	}
	dir := prepared.stateDir
	mode := os.Getenv("BALDA_QUICKSTART")
	if !filepath.IsAbs(pair) {
		return errors.New("invalid identity directory")
	}
	if mode != "advanced" && (mode != "simple" ||
		prepared.database.SQLite.Path != filepath.Join(dir, "state.db")) {
		return errors.New("invalid Quickstart volume configuration")
	}
	marker := filepath.Join(pair, "core")
	if _, err := os.Lstat(dir); errors.Is(err, os.ErrNotExist) {
		if _, err := os.Lstat(marker); !errors.Is(err, os.ErrNotExist) {
			return errors.New("missing Quickstart state, restore the original Core volume")
		}
		if err := stageSimple(ctx, prepared); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	key, _, err := installationKey(dir, false)
	if err != nil {
		return err
	}
	id := fmt.Sprintf("%x", sha256.Sum256([]byte(mode+":"+key)))
	data, err := os.ReadFile(marker)
	if errors.Is(err, os.ErrNotExist) {
		// The marker may be published only for a freshly staged installation.
		if _, err := os.Stat(filepath.Join(dir, "publishing")); err != nil {
			return errors.New("missing Quickstart identity, restore the original volume")
		}
		tmp, err := os.CreateTemp(pair, ".core-*")
		if err != nil {
			return err
		}
		defer func() { _ = os.Remove(tmp.Name()) }()
		_, err = tmp.WriteString(id)
		if err = errors.Join(err, tmp.Chmod(0o644), tmp.Close()); err != nil {
			return err
		}
		if err = os.Link(tmp.Name(), marker); err != nil {
			return err
		}
	} else if err != nil || string(data) != id {
		return errors.New("mismatched Quickstart installation")
	}
	if err := os.Remove(filepath.Join(dir, "publishing")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func stageSimple(ctx context.Context, prepared preparedBaldaCommand) error {
	dir := prepared.stateDir
	parent := filepath.Dir(dir)
	entries, err := os.ReadDir(parent)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), ".simple-") {
			return errors.New("expected an empty Quickstart volume")
		}
	}
	tmp, err := os.MkdirTemp(parent, ".simple-*")
	if err != nil {
		return err
	}
	prepared.stateDir = tmp
	if prepared.database.Type == "sqlite" {
		prepared.database.SQLite.Path = filepath.Join(tmp, "state.db")
	}
	store, err := openQuickstart(ctx, &prepared, true)
	if err != nil {
		return err
	}
	if err := store.Close(); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(tmp, "publishing"), nil, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, dir)
}

func simpleHealthCommand() *cobra.Command {
	return &cobra.Command{
		Use:    "simple-health",
		Hidden: true,
		Args:   cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			req, err := http.NewRequestWithContext(cmd.Context(), http.MethodGet,
				"http://127.0.0.1:8095/api/core/v1/setup/status", nil)
			if err != nil {
				return err
			}
			resp, err := (&http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{}}).Do(req)
			if err != nil {
				return err
			}
			defer func() { _ = resp.Body.Close() }()
			if resp.StatusCode != http.StatusOK {
				return errors.New("setup and login unavailable")
			}
			return nil
		},
	}
}
