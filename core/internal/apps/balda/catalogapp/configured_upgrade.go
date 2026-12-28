package catalogapp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sort"

	"github.com/baldaworks/balda/core/internal/apps/balda/runtimecatalog"
	"github.com/baldaworks/balda/core/internal/apps/balda/runtimecatalogcmd"
	"github.com/baldaworks/runtime/v2/agentconfig"
)

const configuredUpgradeKeyPrefix = "runtime_catalog_configured_upgrade:"

// This is the exact descriptor representation selected by the SQL migration.
// Keeping its decoder separate rejects targeting/capture fields and unknown
// fields rather than treating an incomplete current descriptor as an old pin.
type configuredUpgradePin struct {
	ID        runtimecatalogcmd.ContributionID `json:"id"`
	Revision  runtimecatalogcmd.RevisionID     `json:"revision"`
	Name      string                           `json:"name"`
	Transport string                           `json:"transport"`
}

type configuredUpgradeMarker struct {
	Version    int                  `json:"version"`
	Descriptor configuredUpgradePin `json:"descriptor"`
}

// configuredUpgradeDescriptor consumes only SQL-migrated historical pins. It
// never writes migration state, rewrites a snapshot, or accepts an arbitrary
// revision alias. The old producer covered structure and binding keys only;
// values still come from the host file under that historical contract.
func (r *Runtime) configuredUpgradeDescriptor(ctx context.Context, descriptor runtimecatalogcmd.MCPServerDescriptor) (runtimecatalogcmd.MCPServerDescriptor, error) {
	if descriptor.TargetingKnown || len(descriptor.TargetProviderIDs) != 0 || descriptor.ConfigRef != "" || descriptor.ID.Source.Kind != runtimecatalogcmd.SourceKindConfiguredMCP || descriptor.ID.Kind != runtimecatalogcmd.ContributionKindMCPServer || descriptor.ID.Source.Name != descriptor.Name || descriptor.ID.Name != descriptor.Name || descriptor.Name == "" || len(descriptor.Revision) != 64 {
		return runtimecatalogcmd.MCPServerDescriptor{}, runtimecatalogcmd.ErrRevisionUnavailable
	}
	// Revision digests have a fixed length, so this key remains unambiguous
	// even when a configured name contains a colon.
	key := configuredUpgradeKeyPrefix + descriptor.Name + ":" + string(descriptor.Revision)
	raw, found, err := r.kv.GetJSON(ctx, key)
	if err != nil {
		return runtimecatalogcmd.MCPServerDescriptor{}, fmt.Errorf("read configured MCP upgrade marker: %w", err)
	}
	if !found {
		return runtimecatalogcmd.MCPServerDescriptor{}, runtimecatalogcmd.ErrRevisionUnavailable
	}
	data, err := json.Marshal(raw)
	if err != nil {
		return runtimecatalogcmd.MCPServerDescriptor{}, runtimecatalogcmd.ErrRevisionUnavailable
	}
	var marker configuredUpgradeMarker
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&marker); err != nil || marker.Version != 1 || marker.Descriptor != (configuredUpgradePin{ID: descriptor.ID, Revision: descriptor.Revision, Name: descriptor.Name, Transport: descriptor.Transport}) || r.configuredUpgradeRevisions[descriptor.ID] != descriptor.Revision {
		return runtimecatalogcmd.MCPServerDescriptor{}, runtimecatalogcmd.ErrRevisionUnavailable
	}
	for _, source := range r.configuredMCP {
		current := source.MCPServers[0]
		if current.ID == descriptor.ID && current.Name == descriptor.Name && current.Transport == descriptor.Transport {
			return current, nil
		}
	}
	return runtimecatalogcmd.MCPServerDescriptor{}, runtimecatalogcmd.ErrRevisionUnavailable
}

// migrateConfiguredPins runs before recovery. A crash during preparation can
// leave unreferenced content-addressed copies. Retrying produces the same IDs.
func (r *Runtime) migrateConfiguredPins(ctx context.Context) error {
	const completed = "runtime_catalog_migration:configured_pins_v1"
	if value, _, err := r.kv.Get(ctx, completed); err != nil || value == "done" {
		return err
	}
	markers, err := r.kv.List(ctx, configuredUpgradeKeyPrefix)
	if err != nil || len(markers) == 0 {
		return err
	}
	ids, err := r.pins.PinnedSnapshotIDs(ctx)
	if err != nil {
		return err
	}
	replacements := make(map[string]string)
	deferred := 0
snapshots:
	for _, id := range ids {
		// Missing unrelated snapshots retain their normal lazy recovery path.
		raw, found, err := r.kv.Get(ctx, snapshotKeyPrefix+id)
		if err != nil {
			return err
		}
		if !found {
			continue
		}
		var projection struct {
			Servers []runtimecatalogcmd.MCPServerDescriptor `json:"mcp_servers"`
		}
		if err := json.Unmarshal([]byte(raw), &projection); err != nil {
			return err
		}
		if !slices.ContainsFunc(projection.Servers, needsConfiguredMigration) {
			continue
		}
		snapshot, err := r.retainedSnapshot(ctx, runtimecatalogcmd.SnapshotID(id))
		if err != nil {
			return fmt.Errorf("load pinned catalog for MCP migration: %w", err)
		}
		for key, descriptor := range snapshot.MCPServers {
			if !needsConfiguredMigration(descriptor) {
				continue
			}
			source, ok := snapshot.Sources[key.Source]
			if !ok || source.Revision != descriptor.Revision {
				return runtimecatalogcmd.ErrRevisionUnavailable
			}
			current, err := r.configuredUpgradeDescriptor(ctx, descriptor)
			if errors.Is(err, runtimecatalogcmd.ErrRevisionUnavailable) {
				// A retired or changed host declaration must not block unrelated
				// sessions. Never publish a partially converted snapshot.
				deferred++
				continue snapshots
			}
			if err != nil {
				return fmt.Errorf("migrate configured MCP %q: %w", descriptor.Name, err)
			}
			source.Revision = current.Revision
			snapshot.Sources[key.Source] = source
			snapshot.MCPServers[key] = current
		}
		next, err := runtimecatalog.Reidentify(snapshot)
		if err != nil {
			return err
		}
		if err := r.persistSnapshot(ctx, next); err != nil {
			return err
		}
		replacements[id] = string(next.ID)
	}
	if err := r.pins.MigrateSnapshotPins(ctx, replacements); err != nil {
		return err
	}
	if deferred > 0 {
		slog.WarnContext(ctx, "configured MCP snapshot migration deferred", "unavailable_snapshots", deferred)
		return nil
	}
	return r.kv.Set(ctx, completed, "done")
}

func needsConfiguredMigration(d runtimecatalogcmd.MCPServerDescriptor) bool {
	return d.ID.Source.Kind == runtimecatalogcmd.SourceKindConfiguredMCP && !d.TargetingKnown
}

func configuredUpgradeRevisions(configs map[string]agentconfig.MCPServerConfig) map[runtimecatalogcmd.ContributionID]runtimecatalogcmd.RevisionID {
	revisions := make(map[runtimecatalogcmd.ContributionID]runtimecatalogcmd.RevisionID, len(configs))
	for name, config := range configs {
		envKeys := configuredBindingKeys(config.Env)
		headerKeys := configuredBindingKeys(config.Headers)
		// Field names/order are the persisted pre-upgrade producer's digest
		// contract. Do not use this projection for new configured revisions.
		projection := struct {
			Type       agentconfig.MCPServerType `json:"type"`
			Cmd        []string                  `json:"cmd,omitempty"`
			Args       []string                  `json:"args,omitempty"`
			WorkingDir string                    `json:"working_dir,omitempty"`
			URL        string                    `json:"url,omitempty"`
			EnvKeys    []string                  `json:"env_keys,omitempty"`
			HeaderKeys []string                  `json:"header_keys,omitempty"`
		}{config.Type, config.Cmd, config.Args, config.WorkingDir, config.URL, envKeys, headerKeys}
		data, _ := json.Marshal(projection)
		id := runtimecatalogcmd.ContributionID{Source: runtimecatalogcmd.SourceID{Kind: runtimecatalogcmd.SourceKindConfiguredMCP, Name: name}, Kind: runtimecatalogcmd.ContributionKindMCPServer, Name: name}
		revisions[id] = hashValue(string(data))
	}
	return revisions
}

func configuredBindingKeys(values map[string]string) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
