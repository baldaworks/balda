//go:build unit || (!integration && !e2e)

package balda

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/channel/mattermost"
	"github.com/baldaworks/balda/core/internal/apps/balda/channel/slackagent"
	"github.com/baldaworks/balda/core/internal/apps/balda/channel/telegram"
	"github.com/baldaworks/balda/core/internal/apps/balda/channel/zulip"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliverycmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/sessionmemoryapp"
	runtimeconfig "github.com/baldaworks/runtime/v2/appconfig"
	"go.uber.org/fx"
)

func TestNativeEntrypointsRejectInvalidACPStartupBeforeSideEffects(t *testing.T) {
	for _, entrypoint := range []string{"app", "module", "preflight"} {
		t.Run(entrypoint, func(t *testing.T) {
			dir := t.TempDir()
			cfg := Config{Balda: BaldaConfig{ACPStartupTimeout: "0s", WorkingDir: dir, StateDir: "state"}}
			var err error
			switch entrypoint {
			case "app":
				err = App(cfg, runtimeconfig.RuntimeConfig{}, "", runtimeconfig.RuntimeLoadOptions{}, nil).Err()
			case "module":
				err = fx.New(Module(cfg, runtimeconfig.RuntimeConfig{}, "", runtimeconfig.RuntimeLoadOptions{}, nil), fx.NopLogger).Err()
			case "preflight":
				err = PreflightRuntime(t.Context(), cfg, runtimeconfig.RuntimeConfig{}, runtimeconfig.RuntimeLoadOptions{})
			}
			if err == nil || !strings.Contains(err.Error(), "balda.acp_startup_timeout") {
				t.Fatalf("%s error = %v; want startup timeout validation", entrypoint, err)
			}
			if _, err := os.Stat(filepath.Join(dir, "state")); !os.IsNotExist(err) {
				t.Fatalf("state directory created before validation: %v", err)
			}
		})
	}
}

func TestPreflightScopeClassifiers(t *testing.T) {
	var params struct {
		fx.In
		Contributions []sessionmemoryapp.ScopeClassifierContribution `group:"balda_session_memory_scope_classifier"`
	}
	app := fx.New(preflightScopeClassifiers(), fx.NopLogger, fx.Populate(&params))
	if err := app.Err(); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		locator deliverycmd.Locator
		want    deliverycmd.LocatorScopeKind
	}{
		{telegram.NewLocator(101, 0), deliverycmd.LocatorScopePersonal},
		{telegram.NewLocator(-1001, 77), deliverycmd.LocatorScopeGroup},
		{zulip.NewDMLocator(101), deliverycmd.LocatorScopePersonal},
		{zulip.NewStreamLocator(42, "ops"), deliverycmd.LocatorScopeGroup},
		{mattermost.NewDMLocator("dm-channel-1", "user-1"), deliverycmd.LocatorScopePersonal},
		{mattermost.NewChannelLocator("team-1", "channel-1", ""), deliverycmd.LocatorScopeGroup},
		{slackagent.NewConversationLocator("T123", "D456"), deliverycmd.LocatorScopePersonal},
		{slackagent.NewThreadLocator("T123", "C456", "thread-789"), deliverycmd.LocatorScopeGroup},
	} {
		found := false
		for _, contribution := range params.Contributions {
			if contribution.ChannelType != tt.locator.ChannelType {
				continue
			}
			found = true
			kind, err := contribution.Classifier(tt.locator)
			if err != nil || kind != tt.want {
				t.Fatalf("preflight %s classification = %s, %v; want %s", tt.locator.ChannelType, kind, err, tt.want)
			}
		}
		if !found {
			t.Errorf("preflight classifier missing for %s", tt.locator.ChannelType)
		}
	}
}
