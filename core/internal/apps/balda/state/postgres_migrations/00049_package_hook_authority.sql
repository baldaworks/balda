-- +goose Up
CREATE TABLE balda_plugin_hook_activations (
 plugin_id TEXT NOT NULL, revision_id TEXT NOT NULL, hook_name TEXT NOT NULL,
 descriptor_digest TEXT NOT NULL CHECK(length(descriptor_digest)=64),
 enabled INTEGER NOT NULL CHECK(enabled IN (0,1)),
 provider_scope_json TEXT NOT NULL, matcher TEXT NOT NULL,
 timeout_seconds INTEGER NOT NULL CHECK(timeout_seconds>=0),
 version BIGINT NOT NULL CHECK(version>0), approved_at TEXT NOT NULL, updated_at TEXT NOT NULL,
 PRIMARY KEY(plugin_id,revision_id,hook_name),
 FOREIGN KEY(plugin_id) REFERENCES balda_plugin_installs(plugin_id) ON DELETE CASCADE,
 FOREIGN KEY(plugin_id,revision_id) REFERENCES balda_plugin_revisions(plugin_id,revision_id) ON DELETE RESTRICT
);
CREATE TABLE balda_hook_execution_audit (
 id TEXT PRIMARY KEY, started_at TEXT NOT NULL, effective_id TEXT NOT NULL,
 revision_id TEXT NOT NULL, event_name TEXT NOT NULL, source_kind TEXT NOT NULL,
 correlation TEXT NOT NULL, outcome TEXT NOT NULL, duration_bucket TEXT NOT NULL
);
CREATE INDEX balda_hook_audit_recent ON balda_hook_execution_audit(started_at,id);
CREATE TABLE balda_plugin_hook_leases (
 execution_id TEXT PRIMARY KEY REFERENCES balda_hook_execution_audit(id) ON DELETE RESTRICT,
 plugin_id TEXT NOT NULL, revision_id TEXT NOT NULL,
 FOREIGN KEY(plugin_id,revision_id) REFERENCES balda_plugin_revisions(plugin_id,revision_id) ON DELETE RESTRICT
);
CREATE INDEX balda_hook_leased_revision ON balda_plugin_hook_leases(plugin_id,revision_id);

-- +goose Down
-- Fail before dropping anything if authority, audit or retained v2 hooks exist.
CREATE TEMP TABLE hook_down_guard (unsafe INTEGER CHECK (unsafe=0));
INSERT INTO hook_down_guard SELECT 1 WHERE
 EXISTS (SELECT 1 FROM balda_plugin_hook_activations) OR
 EXISTS (SELECT 1 FROM balda_hook_execution_audit) OR
 EXISTS (SELECT 1 FROM balda_plugin_hook_leases) OR
 EXISTS (SELECT 1 FROM balda_app_kv WHERE namespace='balda.app'
    AND substr(key,1,length('runtime_catalog_snapshot:'))='runtime_catalog_snapshot:'
    AND jsonb_array_length(COALESCE(value_json::jsonb->'hooks','[]'::jsonb)) > 0);
DROP TABLE hook_down_guard;
DROP TABLE balda_plugin_hook_leases;
DROP TABLE balda_hook_execution_audit;
DROP TABLE balda_plugin_hook_activations;
