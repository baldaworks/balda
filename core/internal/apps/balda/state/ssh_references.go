package state

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"slices"

	"github.com/baldaworks/balda/core/internal/apps/balda/providers"
	"github.com/baldaworks/balda/core/internal/apps/balda/sshconnections"
)

const hasSSHConnection = `SELECT EXISTS(SELECT 1 FROM balda_ssh_connections WHERE id = ? AND deleted = 0)`

// HasSSHConnection is the passive resolver check. Publication rechecks inside
// the same serialized transaction as the provider or session mutation.
func (s *sqlProviderManagementStore) HasSSHConnection(ctx context.Context, id string) (bool, error) {
	var found bool
	if err := s.db.QueryRowContext(ctx, s.bind(hasSSHConnection), id).Scan(&found); err != nil {
		return false, providers.ErrUnavailable
	}
	return found, nil
}

func requireSSHConnection(ctx context.Context, tx *sql.Tx, bind func(string) string, id string) error {
	var found bool
	if err := tx.QueryRowContext(ctx, bind(hasSSHConnection), id).Scan(&found); err != nil || !found {
		return providers.ErrUnavailable
	}
	return nil
}

func managedRefs(raw string) ([]providers.RevisionRef, error) {
	if raw == "" {
		return nil, nil
	}
	var binding providers.Binding
	if json.Unmarshal([]byte(raw), &binding) != nil {
		return nil, providers.ErrUnavailable
	}
	var refs []providers.RevisionRef
	for _, entry := range binding.Entries {
		if entry.Source == providers.SourceManaged {
			refs = append(refs, providers.RevisionRef{ProviderID: entry.ProviderID, RevisionID: entry.RevisionID})
		}
	}
	return refs, nil
}

// requireSSHBindings guards publication of an exact binding even if its
// provider has since been disabled, changed or deleted. Legacy bindings
// without an SSH revision retain their existing restore semantics.
func requireSSHBindings(ctx context.Context, tx *sql.Tx, bind func(string) string, bindings ...string) error {
	for _, raw := range bindings {
		refs, err := managedRefs(raw)
		if err != nil {
			return err
		}
		for _, ref := range refs {
			var definition string
			err := tx.QueryRowContext(ctx, bind(`SELECT definition_json FROM balda_provider_revisions
				WHERE provider_id=? AND revision_id=? AND format_version IN (?,?,?,?)`),
				ref.ProviderID, ref.RevisionID, providers.StorageFormatVersionSSH, providers.StorageFormatVersionSSHOptions, providers.StorageFormatVersionSSHBinary, providers.StorageFormatVersionSSHNPX).Scan(&definition)
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			var d providers.Definition
			if err != nil || json.Unmarshal([]byte(definition), &d) != nil || d.SSHConnectionID == "" {
				return providers.ErrUnavailable
			}
			if err := requireSSHConnection(ctx, tx, bind, d.SSHConnectionID); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *sqlSSHConnectionStore) Usage(ctx context.Context, ids []string) (map[string]sshconnections.Usage, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	tx, err := s.users.begin(ctx)
	if err != nil {
		return nil, sshconnections.ErrUnavailable
	}
	defer func() { _ = tx.Rollback() }()
	refs, err := s.usage(ctx, tx, ids)
	if err != nil || tx.Commit() != nil {
		return nil, sshconnections.ErrUnavailable
	}
	return refs, nil
}

// Current revisions (including disabled providers) and exact retained pins
// block deletion. An immutable historical revision alone does not.
func (s *sqlSSHConnectionStore) usage(ctx context.Context, tx *sql.Tx, ids []string) (map[string]sshconnections.Usage, error) {
	rows, err := tx.QueryContext(ctx, s.users.bind(`
		SELECT r.provider_id,r.revision_id,r.definition_json,
			(p.deleted = 0 AND p.current_revision_id = r.revision_id)
		FROM balda_provider_revisions r JOIN balda_provider_records p ON p.provider_id = r.provider_id
		WHERE r.format_version IN (?,?,?,?)`), providers.StorageFormatVersionSSH, providers.StorageFormatVersionSSHOptions, providers.StorageFormatVersionSSHBinary, providers.StorageFormatVersionSSHNPX)
	if err != nil {
		return nil, sshconnections.ErrUnavailable
	}
	defer func() { _ = rows.Close() }()
	active := make(map[string]map[string]struct{}, len(ids))
	for _, id := range ids {
		active[id] = make(map[string]struct{})
	}
	historical := make(map[providers.RevisionRef]string)
	for rows.Next() {
		var ref providers.RevisionRef
		var definition string
		var current bool
		var d providers.Definition
		if rows.Scan(&ref.ProviderID, &ref.RevisionID, &definition, &current) != nil ||
			json.Unmarshal([]byte(definition), &d) != nil || d.SSHConnectionID == "" {
			return nil, sshconnections.ErrUnavailable
		}
		owners, ok := active[d.SSHConnectionID]
		if !ok {
			continue
		}
		if current {
			owners[ref.ProviderID] = struct{}{}
		} else {
			historical[ref] = d.SSHConnectionID
		}
	}
	if rows.Err() != nil {
		return nil, sshconnections.ErrUnavailable
	}
	if len(historical) != 0 {
		if err := addPinnedSSHProviders(ctx, tx, historical, active); err != nil {
			return nil, err
		}
	}
	usage := make(map[string]sshconnections.Usage, len(ids))
	for id, owners := range active {
		usage[id] = sshconnections.Usage{ProviderIDs: slices.Sorted(maps.Keys(owners)), InUse: len(owners) != 0}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, item := range usage {
		if s.inUse[id] > 0 {
			item.InUse = true
			usage[id] = item
		}
	}
	return usage, nil
}

func addPinnedSSHProviders(ctx context.Context, tx *sql.Tx, historical map[providers.RevisionRef]string, active map[string]map[string]struct{}) error {
	rows, err := tx.QueryContext(ctx, `
		SELECT provider_binding_json FROM balda_session_metadata WHERE status='active' AND provider_binding_json <> ''
		UNION ALL SELECT target_provider_binding_json FROM balda_runtime_operations WHERE state IN ('prepared','applying')
		UNION ALL SELECT expected_provider_binding_json FROM balda_runtime_operations WHERE state IN ('prepared','applying')`)
	if err != nil {
		return sshconnections.ErrUnavailable
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var raw string
		if rows.Scan(&raw) != nil {
			return sshconnections.ErrUnavailable
		}
		refs, err := managedRefs(raw)
		if err != nil {
			return sshconnections.ErrUnavailable
		}
		for _, ref := range refs {
			if id, ok := historical[ref]; ok {
				active[id][ref.ProviderID] = struct{}{}
			}
		}
	}
	if rows.Err() != nil {
		return sshconnections.ErrUnavailable
	}
	return nil
}
