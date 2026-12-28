-- +goose Up
CREATE TABLE balda_integrations (
    integration_id TEXT PRIMARY KEY NOT NULL CHECK (length(integration_id) = 36),
    channel_type TEXT NOT NULL CHECK (channel_type <> ''),
    -- An offline import has no confirmed external identity until activation.
    account_key TEXT CHECK (trim(account_key) <> ''),
    display_name TEXT NOT NULL CHECK (trim(display_name) <> ''),
    settings_json TEXT NOT NULL,
    enabled INTEGER NOT NULL CHECK (enabled IN (0, 1)),
    deleted INTEGER NOT NULL DEFAULT 0 CHECK (deleted IN (0, 1) AND (deleted = 0 OR enabled = 0)),
    version BIGINT NOT NULL CHECK (version > 0),
    UNIQUE (channel_type, integration_id)
);

-- Disabled connections still reserve the external account.
CREATE UNIQUE INDEX balda_integrations_account
    ON balda_integrations (channel_type, account_key) WHERE deleted = 0 AND account_key IS NOT NULL;
CREATE UNIQUE INDEX balda_integrations_pending_origin
    ON balda_integrations (channel_type) WHERE deleted = 0 AND account_key IS NULL;

CREATE TABLE balda_integration_secrets (
    integration_id TEXT NOT NULL REFERENCES balda_integrations (integration_id),
    purpose TEXT NOT NULL CHECK (purpose <> ''),
    ciphertext BYTEA NOT NULL CHECK (length(ciphertext) > 0),
    PRIMARY KEY (integration_id, purpose)
);

-- One previous connection per transport. Keep its ID even after deletion.
CREATE TABLE balda_integration_origins (
    channel_type TEXT PRIMARY KEY NOT NULL,
    integration_id TEXT NOT NULL UNIQUE,
    FOREIGN KEY (channel_type, integration_id)
        REFERENCES balda_integrations (channel_type, integration_id)
);

-- A successful import with no configured transports must also be remembered.
CREATE TABLE balda_integration_imports (
    version INTEGER PRIMARY KEY NOT NULL CHECK (version > 0),
    completed_at TEXT NOT NULL
);

-- +goose Down
DROP TABLE balda_integration_imports;
DROP TABLE balda_integration_origins;
DROP TABLE balda_integration_secrets;
DROP TABLE balda_integrations;
