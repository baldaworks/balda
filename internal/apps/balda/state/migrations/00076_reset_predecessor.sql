-- +goose Up
ALTER TABLE balda_runtime_operations
    ADD COLUMN expected_provider_binding_json TEXT NOT NULL DEFAULT ''
    CHECK (length(CAST(expected_provider_binding_json AS BLOB)) <= 65536);
ALTER TABLE balda_runtime_operations
    ADD COLUMN expected_effective_model TEXT NOT NULL DEFAULT ''
    CHECK (length(CAST(expected_effective_model AS BLOB)) <= 512);

-- +goose Down
SELECT * FROM balda_reset_predecessor_downgrade_requires_database_backup;
