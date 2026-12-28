package state

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/hookcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/plugincmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
)

// PackageHookStore persists revision approvals independently of package discovery.
type PackageHookStore interface {
	RevisionHooks(ctx context.Context, pluginID, revisionID string) ([]HookActivation, error)
	RecentHookOutcomes(ctx context.Context, key HookKey) ([]plugincmd.HookOutcome, error)
	HookActivation(ctx context.Context, key HookKey) (HookActivation, error)
	CommitHookActivation(ctx context.Context, mutation HookActivationMutation) error
	EligibleHooks(ctx context.Context) ([]HookActivation, error)
	hookcmd.ExecutionAudit
	RecoverHookExecutions(ctx context.Context) error
}

// HookKey identifies one immutable contribution.
type HookKey struct{ PluginID, RevisionID, Name string }

// HookActivation contains constraints only. Executable data comes from the retained package.
type HookActivation struct {
	HookKey
	Digest         string
	Version        int64
	Enabled        bool
	Providers      []string
	Matcher        string
	TimeoutSeconds int
}

// HookActivationMutation compares both the plugin generation and activation version.
type HookActivationMutation struct {
	Authority                      plugincmd.Authority
	ExpectedState, AuditID, Action string
	Activation                     HookActivation
}

const activationColumns = "a.plugin_id,a.revision_id,a.hook_name,a.descriptor_digest,a.enabled,a.provider_scope_json,a.matcher,a.timeout_seconds,a.version"

func scanActivation(row rowScanner) (HookActivation, error) {
	var a HookActivation
	var enabled int
	var scope string
	if err := row.Scan(&a.PluginID, &a.RevisionID, &a.Name, &a.Digest, &enabled, &scope, &a.Matcher, &a.TimeoutSeconds, &a.Version); err != nil {
		return a, err
	}
	a.Enabled = enabled == 1
	if err := json.Unmarshal([]byte(scope), &a.Providers); err != nil {
		return a, plugincmd.ErrUnavailable
	}
	return a, nil
}

func (s *sqlPluginManagementStore) HookActivation(ctx context.Context, k HookKey) (HookActivation, error) {
	row := s.users.db.QueryRowContext(ctx, s.users.bind("SELECT "+activationColumns+" FROM balda_plugin_hook_activations a WHERE a.plugin_id=? AND a.revision_id=? AND a.hook_name=?"), k.PluginID, k.RevisionID, k.Name)
	a, err := scanActivation(row)
	if errors.Is(err, sql.ErrNoRows) {
		return HookActivation{HookKey: k}, nil
	}
	if err != nil {
		return HookActivation{}, plugincmd.ErrUnavailable
	}
	return a, nil
}

const eligibleJoin = ` FROM balda_plugin_hook_activations a JOIN balda_plugin_installs i
 ON i.plugin_id=a.plugin_id AND i.active_revision_id=a.revision_id WHERE i.enabled=1 AND a.enabled=1`

func (s *sqlPluginManagementStore) EligibleHooks(ctx context.Context) ([]HookActivation, error) {
	return s.readHooks(ctx, eligibleJoin+" ORDER BY a.plugin_id,a.hook_name")
}

// RevisionHooks keeps the kill switch available without reading package files.
func (s *sqlPluginManagementStore) RevisionHooks(ctx context.Context, pluginID, revisionID string) ([]HookActivation, error) {
	return s.readHooks(ctx, " FROM balda_plugin_hook_activations a WHERE a.plugin_id=? AND a.revision_id=? ORDER BY a.hook_name", pluginID, revisionID)
}

func (s *sqlPluginManagementStore) readHooks(ctx context.Context, suffix string, args ...any) ([]HookActivation, error) {
	rows, err := s.users.db.QueryContext(ctx, s.users.bind("SELECT "+activationColumns+suffix), args...)
	if err != nil {
		return nil, plugincmd.ErrUnavailable
	}
	defer func() { _ = rows.Close() }()
	var out []HookActivation
	for rows.Next() {
		a, err := scanActivation(rows)
		if err != nil {
			return nil, plugincmd.ErrUnavailable
		}
		out = append(out, a)
	}
	if rows.Err() != nil {
		return nil, plugincmd.ErrUnavailable
	}
	return out, nil
}

func (s *sqlPluginManagementStore) CommitHookActivation(ctx context.Context, m HookActivationMutation) error {
	a := m.Activation
	if !normalizedID(a.PluginID) || !normalizedID(a.RevisionID) || !hookcmd.ValidName(a.Name) || len(a.Digest) != 64 || a.Version < 0 || a.TimeoutSeconds < 0 || !normalizedID(m.AuditID) {
		return plugincmd.ErrInvalid
	}
	now := m.Authority.At
	audit := pluginAudit(&m.Authority, m.AuditID, usercmd.AuditActionPackageHookChanged, usercmd.AuditTargetPlugin, a.PluginID, now)
	audit.Reason = m.Action + "/" + a.RevisionID + "/" + a.Name + "/" + a.Digest
	return s.transaction(ctx, &m.Authority, audit, func(tx *sql.Tx) error {
		key := pluginGenerationPrefix + a.PluginID
		if err := s.lockGeneration(ctx, tx, key, now); err != nil {
			return err
		}
		observed, err := s.observePlugin(ctx, tx, a.PluginID)
		if err != nil {
			return err
		}
		if observed.Token() != m.ExpectedState {
			return plugincmd.ErrConflict
		}
		if m.Action == "approve" && (observed.Install == nil || observed.Install.ActiveRevisionID != a.RevisionID) {
			return plugincmd.ErrConflict
		}
		if err := s.writeActivation(ctx, tx, m, now, observed.Generation); err != nil {
			return err
		}
		return s.advanceGeneration(ctx, tx, key, observed.Generation, now)
	})
}

func (s *sqlPluginManagementStore) writeActivation(ctx context.Context, tx *sql.Tx, m HookActivationMutation, now time.Time, generation uint64) error {
	a := m.Activation
	stamp := formatPluginTime(now)
	args := []any{a.PluginID, a.RevisionID, a.Name, a.Digest, a.Version}
	const match = " WHERE plugin_id=? AND revision_id=? AND hook_name=? AND descriptor_digest=? AND version=?"
	var query string
	switch m.Action {
	case "approve":
		scope, err := json.Marshal(a.Providers)
		if err != nil {
			return plugincmd.ErrInvalid
		}
		if a.Version == 0 {
			query = `INSERT INTO balda_plugin_hook_activations
 (plugin_id,revision_id,hook_name,descriptor_digest,enabled,provider_scope_json,matcher,timeout_seconds,version,approved_at,updated_at)
 VALUES(?,?,?,?,1,?,?,?,?,?,?) ON CONFLICT DO NOTHING`
			args = []any{a.PluginID, a.RevisionID, a.Name, a.Digest, string(scope), a.Matcher, a.TimeoutSeconds, generation + 1, stamp, stamp}
		} else {
			query = "UPDATE balda_plugin_hook_activations SET enabled=1,provider_scope_json=?,matcher=?,timeout_seconds=?,version=version+1,updated_at=?" + match
			args = append([]any{string(scope), a.Matcher, a.TimeoutSeconds, stamp}, args...)
		}
	case "disable":
		query = "UPDATE balda_plugin_hook_activations SET enabled=0,version=version+1,updated_at=?" + match
		args = append([]any{stamp}, args...)
	case "revoke":
		query = "DELETE FROM balda_plugin_hook_activations" + match
	default:
		return plugincmd.ErrInvalid
	}
	result, err := tx.ExecContext(ctx, s.users.bind(query), args...)
	if err != nil {
		return plugincmd.ErrUnavailable
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return plugincmd.ErrConflict
	}
	return nil
}
