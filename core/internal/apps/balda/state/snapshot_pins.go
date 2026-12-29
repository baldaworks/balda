package state

import "context"

// PinnedSnapshotIDs includes frozen targets which can still be published by recovery.
func (s *sqlRuntimeOperationStore) PinnedSnapshotIDs(ctx context.Context) ([]string, error) {
	rows, err := s.users.db.QueryContext(ctx, `SELECT runtime_snapshot_id FROM balda_session_metadata
		WHERE runtime_snapshot_id <> ''
		UNION SELECT target_snapshot_id FROM balda_runtime_operations
		WHERE state <> 'terminal' AND target_snapshot_id <> ''`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// MigrateSnapshotPins switches all live references together before ingress.
// Historical receipts, session generations and ADK history remain unchanged.
func (s *sqlRuntimeOperationStore) MigrateSnapshotPins(ctx context.Context, replacements map[string]string) error {
	if len(replacements) == 0 {
		return nil
	}
	tx, err := s.users.begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for old, next := range replacements {
		if old == "" || next == "" || replacements[next] != "" {
			return ErrRuntimeOperationInvalid
		}
		var exists int
		if err := tx.QueryRowContext(ctx, s.users.bind(`SELECT 1 FROM balda_app_kv
			WHERE namespace = 'balda.app' AND key = ?`), "runtime_catalog_snapshot:"+next).Scan(&exists); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.users.bind(`UPDATE balda_session_metadata
			SET runtime_snapshot_id = ? WHERE runtime_snapshot_id = ?`), next, old); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.users.bind(`UPDATE balda_runtime_operations
			SET target_snapshot_id = ? WHERE target_snapshot_id = ? AND state <> 'terminal'`), next, old); err != nil {
			return err
		}
	}
	return tx.Commit()
}
