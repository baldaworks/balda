package main

import (
	"os"
	"path/filepath"

	baldaapp "github.com/baldaworks/balda/core/internal/apps/balda"
	"github.com/baldaworks/runtime/v2/appconfig"
)

type baldaTestConfigDocument struct {
	Runtime appconfig.RuntimeConfig `mapstructure:"runtime"`
	Balda   baldaapp.BaldaConfig    `mapstructure:"balda"`
}

const testBaldaProvider = "balda_agent"

func writeFile(path, content string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(content), 0o600)
}
