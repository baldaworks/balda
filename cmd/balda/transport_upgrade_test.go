//go:build unit || (!integration && !e2e)

package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/baldaworks/runtime/v2/appconfig"
)

func TestTransportUpgradeConfig(t *testing.T) {
	dir := t.TempDir()
	raw, err := os.ReadFile("testdata/transport_upgrade.yaml")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, ".config", "balda", "config.yaml")
	if err := writeFile(path, string(raw)); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o400); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BALDA_TELEGRAM_TOKEN", "fixture-environment")
	var doc baldaConfigDocument
	_, err = loadBaldaDocument(
		appconfig.RuntimeLoadOptions{WorkingDir: dir},
		appconfig.AppLoadOptions{AppName: "balda", DefaultsYAML: defaultBaldaConfig, UseDotConfigAppDir: true},
		&doc,
	)
	if err != nil {
		t.Fatal(err)
	}
	httpConfig, err := doc.Balda.ResolveHTTP()
	if err != nil {
		t.Fatal(err)
	}
	tg := doc.Balda.Telegram
	if tg.Token != "fixture-environment" || !tg.Webhook.Enabled || tg.Webhook.URL != httpConfig.PublicURL(httpConfig.GatewayPath("telegram", "webhook")) {
		t.Fatal("effective Telegram credentials or mounted callback changed")
	}
	slack := doc.Balda.Slack
	if slack.Enabled || slack.Agent.Enabled || slack.BotToken == "" || slack.SigningSecret == "" {
		t.Fatal("disabled Slack configuration was activated or discarded")
	}
}
