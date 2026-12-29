-- +goose Up
ALTER TABLE balda_managed_aliases ADD COLUMN integration_id TEXT NOT NULL DEFAULT '';
ALTER TABLE balda_scheduled_jobs ADD COLUMN integration_id TEXT NOT NULL DEFAULT '';
ALTER TABLE balda_scheduled_jobs ADD COLUMN report_to_integration_id TEXT NOT NULL DEFAULT '';

-- +goose Down
-- Older code cannot safely disambiguate destinations after a second connection.
SELECT * FROM balda_integration_destinations_require_backup_restore;
