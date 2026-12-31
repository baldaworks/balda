-- +goose Up
ALTER TABLE balda_integrations ADD COLUMN provider_id TEXT CHECK (length(trim(provider_id)) > 0);
UPDATE balda_integrations
SET provider_id = (SELECT default_provider_id FROM balda_provider_state WHERE singleton = 1)
WHERE deleted = 0 AND provider_id IS NULL;

-- +goose Down
DELETE FROM balda_integration_imports WHERE version = 2;
ALTER TABLE balda_integrations DROP COLUMN provider_id;
