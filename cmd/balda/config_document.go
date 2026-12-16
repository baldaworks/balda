package main

import (
	"context"
	"fmt"
	"os"
	"reflect"
	"strings"

	"github.com/baldaworks/balda/internal/apps/balda"
	"github.com/baldaworks/balda/internal/apps/balda/state"
	"github.com/rs/zerolog/log"
	"gopkg.in/yaml.v3"

	"github.com/baldaworks/runtime/v2/appconfig"
)

// loadBaldaDocument preserves explicit empty overrides for the string settings
// where empty selects a distinct behavior. The runtime loader handles nonempty
// environment values, including overrides for null YAML leaves.
func loadBaldaDocument(runtime appconfig.RuntimeLoadOptions, opts appconfig.AppLoadOptions, doc *baldaConfigDocument) (string, error) {
	profile, previous, err := loadBaldaInfrastructure(runtime, opts, doc)
	if err != nil {
		return "", err
	}
	// Keep the existing startup path until all managed transports switch together.
	if err := previous.decode(doc); err != nil {
		return "", err
	}
	return profile, nil
}

// previousSections remains undecoded until the selected database reports
// that it needs an import. Environment and profile precedence are already
// resolved by the runtime loader, including overrides for YAML nulls.
type previousSections map[string]any

func (p previousSections) decode(doc *baldaConfigDocument) error {
	if err := appconfig.DecodeSettings(map[string]any{"balda": map[string]any(p)}, doc); err != nil {
		// mapstructure errors may include the input value.
		return fmt.Errorf("invalid previous transport configuration")
	}
	return nil
}

func loadBaldaInfrastructure(runtime appconfig.RuntimeLoadOptions, opts appconfig.AppLoadOptions, doc *baldaConfigDocument) (string, previousSections, error) {
	settings, profile, err := appconfig.LoadResolvedSettings(runtime, opts)
	if err != nil {
		return "", nil, err
	}
	runtimeSettings, ok := settings["runtime"].(map[string]any)
	if !ok {
		return "", nil, fmt.Errorf("runtime config is required")
	}
	if err := appconfig.ValidateSettings(runtimeSettings); err != nil {
		return "", nil, fmt.Errorf("validate runtime config: %w", err)
	}
	previous := previousSections{}
	if app, ok := settings["balda"].(map[string]any); ok {
		for _, channel := range []string{"telegram", "slack", "mattermost", "zulip"} {
			if value, found := app[channel]; found {
				previous[channel] = value
				delete(app, channel)
			}
		}
	}
	if err := appconfig.DecodeSettings(settings, doc); err != nil {
		return "", nil, fmt.Errorf("decode config: %w", err)
	}
	prefix := opts.EnvPrefix
	if prefix == "" {
		prefix = opts.AppName
	}
	emptyOverride := func(path string) bool {
		name := strings.ToUpper(prefix + "_" + strings.ReplaceAll(path, ".", "_"))
		value, set := os.LookupEnv(name)
		return set && value == ""
	}
	if emptyOverride("security.key") {
		doc.Balda.Security.Key = ""
	}
	if emptyOverride("http.base_path") {
		root := ""
		doc.Balda.HTTP.BasePath = &root
	}
	return profile, previous, nil
}

// importOnce is reserved for startup after schema migration. Validation,
// preflight and doctor never pass a writable store here.
func (p previousSections) importOnce(ctx context.Context, infra balda.BaldaConfig, store state.IntegrationStore) error {
	wrote, err := infra.ImportPreviousConnections(ctx, store, func() (balda.BaldaConfig, error) {
		var doc baldaConfigDocument
		if err := p.decode(&doc); err != nil {
			return balda.BaldaConfig{}, err
		}
		return doc.Balda, nil
	})
	if err != nil {
		return err
	}
	if !wrote && p.configured() {
		log.Warn().Msg("Transport settings in YAML and BALDA_* are ignored after import. Manage integrations in Backoffice.")
	}
	return nil
}

func (p previousSections) configured() bool {
	var defaults struct {
		Balda map[string]any `yaml:"balda"`
	}
	if yaml.Unmarshal(defaultBaldaConfig, &defaults) != nil {
		return true
	}
	for key, section := range p {
		if !reflect.DeepEqual(section, defaults.Balda[key]) {
			return true
		}
	}
	return false
}
