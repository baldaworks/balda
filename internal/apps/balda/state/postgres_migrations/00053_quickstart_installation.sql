-- +goose Up
CREATE TABLE balda_installation (
    singleton INTEGER PRIMARY KEY CHECK (singleton = 1),
    fingerprint TEXT NOT NULL CHECK (fingerprint <> ''),
    phase TEXT NOT NULL CHECK (phase IN ('pending', 'claimed')),
    code_hash TEXT NOT NULL DEFAULT '',
    expires_at BIGINT NOT NULL DEFAULT 0,
    retry_at BIGINT NOT NULL DEFAULT 0,
    attempts INTEGER NOT NULL DEFAULT 0 CHECK (attempts >= 0)
);

-- +goose Down
DROP TABLE balda_installation;
