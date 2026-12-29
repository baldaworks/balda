package state

import (
	"context"
	"database/sql"
	"encoding/hex"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/hookcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/plugincmd"
)

func validAttempt(a hookcmd.Attempt) bool {
	if !hookcmd.ValidName(a.Name) || len(a.EffectiveID) > 256 || len(a.Revision) > 128 || len(a.Correlation) != 64 || len(a.ID) != 36 || !a.Event.Valid() {
		return false
	}
	if _, err := hex.DecodeString(a.Correlation); err != nil {
		return false
	}
	if _, err := hex.DecodeString(a.ID); err != nil {
		return false
	}
	if a.Source != "adk" && a.Source != "native" && a.Source != "lifecycle" {
		return false
	}
	if a.PluginID == "" {
		return a.EffectiveID == "managed/"+a.Name && a.Revision == ""
	}
	return a.EffectiveID == "plugin/"+a.PluginID+"/"+a.Name && a.Version > 0 && normalizedID(a.Revision)
}

// BeginHookExecution reserves a bounded slot before starting a process. A pending package attempt
// holds its revision until completion, even across removal of its approval.
func (s *sqlPluginManagementStore) BeginHookExecution(ctx context.Context, a hookcmd.Attempt) error {
	if !validAttempt(a) {
		return hookcmd.ErrInvalid
	}
	tx, err := s.users.begin(ctx)
	if err != nil {
		return hookcmd.ErrUnavailable
	}
	defer func() { _ = tx.Rollback() }()
	if err = s.reserveAuditSlot(ctx, tx); err != nil {
		return hookcmd.ErrUnavailable
	}
	_, err = tx.ExecContext(ctx, s.users.bind(`INSERT INTO balda_hook_execution_audit
 (id,started_at,effective_id,revision_id,event_name,source_kind,correlation,outcome,duration_bucket)
 VALUES(?,?,?,?,?,?,?,'pending','')`), a.ID, formatPluginTime(time.Now().UTC()), a.EffectiveID, a.Revision, a.Event, a.Source, a.Correlation)
	if err != nil {
		return hookcmd.ErrUnavailable
	}
	if a.PluginID != "" {
		result, err := tx.ExecContext(ctx, s.users.bind(`INSERT INTO balda_plugin_hook_leases(execution_id,plugin_id,revision_id)
 SELECT ?,a.plugin_id,a.revision_id`+eligibleJoin+` AND a.plugin_id=? AND a.revision_id=? AND a.hook_name=? AND a.version=? AND a.descriptor_digest=?`), a.ID, a.PluginID, a.Revision, a.Name, a.Version, a.Digest)
		if err != nil {
			return hookcmd.ErrUnavailable
		}
		if n, err := result.RowsAffected(); err != nil || n != 1 {
			return hookcmd.ErrUnavailable
		}
	}
	if tx.Commit() != nil {
		return hookcmd.ErrUnavailable
	}
	return nil
}

func (s *sqlPluginManagementStore) reserveAuditSlot(ctx context.Context, tx *sql.Tx) error {
	// Serialize capacity checks on PostgreSQL. SQLite already serializes writers.
	if s.users.forUpdate != "" {
		if _, err := tx.ExecContext(ctx, "LOCK TABLE balda_hook_execution_audit IN SHARE ROW EXCLUSIVE MODE"); err != nil {
			return err
		}
	}
	var count int
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM balda_hook_execution_audit").Scan(&count); err != nil {
		return err
	}
	if count < 4096 {
		return nil
	}
	result, err := tx.ExecContext(ctx, `DELETE FROM balda_hook_execution_audit WHERE id IN
 (SELECT id FROM balda_hook_execution_audit WHERE outcome<>'pending' ORDER BY started_at,id LIMIT 128)`)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n == 0 {
		return hookcmd.ErrUnavailable
	}
	return nil
}

func (s *sqlPluginManagementStore) FinishHookExecution(ctx context.Context, id, outcome, bucket string) error {
	switch outcome {
	case "allow", "deny", "rewrite", "replace", "failed", "timeout", "cancelled":
	default:
		return hookcmd.ErrInvalid
	}
	switch bucket {
	case "lt100ms", "lt1s", "lt10s", "gte10s":
	default:
		return hookcmd.ErrInvalid
	}
	tx, err := s.users.begin(ctx)
	if err != nil {
		return hookcmd.ErrUnavailable
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, s.users.bind("UPDATE balda_hook_execution_audit SET outcome=?,duration_bucket=? WHERE id=? AND outcome='pending'"), outcome, bucket, id)
	if err != nil {
		return hookcmd.ErrUnavailable
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return hookcmd.ErrUnavailable
	}
	if _, err = tx.ExecContext(ctx, s.users.bind("DELETE FROM balda_plugin_hook_leases WHERE execution_id=?"), id); err != nil {
		return hookcmd.ErrUnavailable
	}
	if tx.Commit() != nil {
		return hookcmd.ErrUnavailable
	}
	return nil
}

// RecoverHookExecutions is only for exclusive startup after the old executor
// has stopped. A timeout alone never proves that a hook process is gone.
func (s *sqlPluginManagementStore) RecoverHookExecutions(ctx context.Context) error {
	tx, err := s.users.begin(ctx)
	if err != nil {
		return hookcmd.ErrUnavailable
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `UPDATE balda_hook_execution_audit SET outcome='interrupted',duration_bucket='unknown' WHERE outcome='pending'`); err != nil {
		return hookcmd.ErrUnavailable
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM balda_plugin_hook_leases WHERE execution_id IN (SELECT id FROM balda_hook_execution_audit WHERE outcome='interrupted')`); err != nil {
		return hookcmd.ErrUnavailable
	}
	if tx.Commit() != nil {
		return hookcmd.ErrUnavailable
	}
	return nil
}

// RecentHookOutcomes excludes payloads, correlation hashes and process output.
func (s *sqlPluginManagementStore) RecentHookOutcomes(ctx context.Context, key HookKey) ([]plugincmd.HookOutcome, error) {
	rows, err := s.users.db.QueryContext(ctx, s.users.bind(`SELECT started_at,source_kind,outcome,duration_bucket
 FROM balda_hook_execution_audit WHERE effective_id=? AND revision_id=?
 ORDER BY started_at DESC,id DESC LIMIT 5`), "plugin/"+key.PluginID+"/"+key.Name, key.RevisionID)
	if err != nil {
		return nil, hookcmd.ErrUnavailable
	}
	defer func() { _ = rows.Close() }()
	var result []plugincmd.HookOutcome
	for rows.Next() {
		var item plugincmd.HookOutcome
		if err := rows.Scan(&item.StartedAt, &item.Source, &item.Outcome, &item.Duration); err != nil {
			return nil, hookcmd.ErrUnavailable
		}
		result = append(result, item)
	}
	if rows.Err() != nil {
		return nil, hookcmd.ErrUnavailable
	}
	return result, nil
}
