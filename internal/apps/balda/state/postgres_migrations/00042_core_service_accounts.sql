-- +goose Up
CREATE TABLE balda_core_service_accounts (
    name TEXT PRIMARY KEY,
    role TEXT NOT NULL CHECK (role IN ('operator', 'administrator')),
    token_digest TEXT NOT NULL UNIQUE
);

-- +goose Down
DROP TABLE balda_core_service_accounts;
