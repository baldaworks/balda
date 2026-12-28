-- +goose Up
ALTER TABLE balda_runtime_operations
    ADD COLUMN expected_provider_binding_json TEXT NOT NULL DEFAULT ''
    CHECK (octet_length(expected_provider_binding_json) <= 65536);
ALTER TABLE balda_runtime_operations
    ADD COLUMN expected_effective_model TEXT NOT NULL DEFAULT ''
    CHECK (octet_length(expected_effective_model) <= 512);

-- +goose Down
SELECT * FROM balda_reset_predecessor_downgrade_requires_database_backup;
