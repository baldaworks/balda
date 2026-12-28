//go:build e2e

package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/backoffice"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"
)

func TestStartQuickstart(t *testing.T) {
	root := emptyCLIWorkspace(t)
	t.Setenv("BALDA_QUICKSTART", "simple")
	volume := filepath.Join(root, "volume")
	require.NoError(t, os.Mkdir(volume, 0o700))
	t.Setenv("BALDA_STATE_DIR", filepath.Join(volume, "state"))
	t.Setenv("BALDA_SIMPLE_IDENTITY_DIR", t.TempDir())
	// A stopped first migration left a key but never published the directory.
	interrupted := filepath.Join(volume, ".simple-interrupted")
	require.NoError(t, os.Mkdir(interrupted, 0o700))
	_, _, err := installationKey(interrupted, true)
	require.NoError(t, err)
	t.Setenv("BALDA_SECURITY_KEY", "")
	reserved, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := reserved.Addr().String()
	require.NoError(t, reserved.Close())
	t.Setenv("BALDA_HTTP_LISTEN_ADDR", addr)
	t.Setenv("BALDA_HTTP_BASE_PATH", "")
	cmd, err := newRootCommand()
	require.NoError(t, err)
	cmd.SetArgs([]string{"start"})
	ctx, stop := context.WithTimeout(t.Context(), 2*time.Minute)
	done := make(chan error, 1)
	go func() { done <- cmd.ExecuteContext(ctx) }()
	defer func() {
		stop()
		select {
		case err := <-done:
			if err != nil && !t.Failed() {
				t.Errorf("stop Core: %v", err)
			}
		case <-time.After(20 * time.Second):
			t.Error("startup did not stop")
		}
	}()
	client := http.Client{Timeout: 20 * time.Second}
	request := func(method, path, body string) (int, string) {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, method, "http://"+addr+"/api/core/v1"+path, strings.NewReader(body))
		require.NoError(t, err)
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			return 0, ""
		}
		defer func() { _ = resp.Body.Close() }()
		data, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		return resp.StatusCode, string(data)
	}
	wait := func(state string) {
		t.Helper()
		for {
			status, body := request(http.MethodGet, "/setup/status", "")
			if status == http.StatusOK && strings.Contains(body, state) {
				return
			}
			select {
			case err := <-done:
				done <- err
				t.Fatalf("Core exited before %s: %v", state, err)
			case <-ctx.Done():
				t.Fatalf("waiting for %s: last status %d", state, status)
			case <-time.After(100 * time.Millisecond):
			}
		}
	}
	wait("pending")
	status, _ := request(http.MethodGet, "/overview", "")
	require.Equal(t, http.StatusNotFound, status)
	for _, nonInteractive := range []*cobra.Command{setupCodeCommand(), setupLinkCommand()} {
		nonInteractive.SetOut(io.Discard)
		nonInteractive.SetArgs([]string{})
		require.ErrorContains(t, nonInteractive.ExecuteContext(ctx), "interactive terminal")
	}
	prepared, err := loadBaldaCommandConfig()
	require.NoError(t, err)
	store, err := openQuickstart(ctx, &prepared, false)
	require.NoError(t, err)
	code, err := backoffice.IssueSetupCode(ctx, store)
	require.NoError(t, err)
	require.NoError(t, store.Close())
	claim := fmt.Sprintf(`{"code":"%s","password":"test-only-password"}`, code)
	status, _ = request(http.MethodPost, "/setup/claim", claim)
	require.Equal(t, http.StatusCreated, status)
	wait("ready")
	for _, path := range []string{"/gateway/telegram/fixture", "/webhooks/fixture"} {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+addr+path, nil)
		require.NoError(t, err)
		resp, err := client.Do(req)
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
		require.Equal(t, http.StatusNotFound, resp.StatusCode)
	}
	status, _ = request(http.MethodPost, "/setup/claim", claim)
	require.Equal(t, http.StatusConflict, status)
	status, _ = request(http.MethodPost, "/auth/login", `{"username":"superuser","password":"test-only-password","browser":"fixture","csrf":"fixture"}`)
	require.Equal(t, http.StatusOK, status)
}
