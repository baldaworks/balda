-- +goose Up
ALTER TABLE balda_provider_state ADD COLUMN default_provider_id TEXT CHECK (length(trim(default_provider_id)) > 0);
ALTER TABLE balda_provider_state ADD COLUMN default_imported INTEGER NOT NULL DEFAULT 0 CHECK (default_imported IN (0, 1));

-- +goose Down
ALTER TABLE balda_provider_state DROP COLUMN default_imported;
ALTER TABLE balda_provider_state DROP COLUMN default_provider_id;
