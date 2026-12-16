-- +goose Up
-- The empty scope retains the previous installation until its origin is assigned.
ALTER TABLE balda_session_metadata ADD COLUMN integration_id TEXT NOT NULL DEFAULT '';
ALTER TABLE balda_archive_sessions ADD COLUMN integration_id TEXT NOT NULL DEFAULT '';
ALTER TABLE balda_archive_lifecycle_intents ADD COLUMN integration_id TEXT NOT NULL DEFAULT '';

DROP INDEX idx_balda_session_metadata_channel_address;
CREATE UNIQUE INDEX idx_balda_session_metadata_channel_address
    ON balda_session_metadata(integration_id, channel_type, address_key);
DROP INDEX balda_archive_unresolved;
CREATE UNIQUE INDEX balda_archive_unresolved
    ON balda_archive_lifecycle_intents(integration_id, channel_type, address_key)
    WHERE outcome IN ('pending', 'uncertain');
DROP INDEX balda_archive_binding;
CREATE INDEX balda_archive_binding ON balda_archive_sessions(integration_id, channel_type, address_key);

-- +goose Down
-- Collapsing active addresses would mix different accounts. Restore the snapshot.
SELECT * FROM balda_integration_addresses_require_backup_restore;
