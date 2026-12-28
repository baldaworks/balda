-- +goose Up
CREATE TABLE balda_ssh_connections (
    id TEXT PRIMARY KEY NOT NULL CHECK (id <> ''),
    name TEXT NOT NULL CHECK (name <> ''),
    host TEXT NOT NULL CHECK (host <> ''),
    port INTEGER NOT NULL CHECK (port BETWEEN 1 AND 65535),
    ssh_user TEXT NOT NULL CHECK (ssh_user <> ''),
    fingerprint TEXT NOT NULL CHECK (fingerprint <> ''),
    version INTEGER NOT NULL CHECK (version > 0),
    key_version INTEGER NOT NULL CHECK (key_version BETWEEN 1 AND version),
    encrypted_key BLOB,
    deleted INTEGER NOT NULL CHECK (deleted IN (0, 1)),
    CHECK ((deleted = 0 AND encrypted_key IS NOT NULL AND length(encrypted_key) > 0)
        OR (deleted = 1 AND encrypted_key IS NULL))
);

-- +goose Down
-- Do not lose retained identities or let older clients reuse a deleted ID.
CREATE TEMP TABLE ssh_down_guard (unsafe INTEGER CHECK (unsafe = 0));
INSERT INTO ssh_down_guard SELECT 1 WHERE EXISTS (SELECT 1 FROM balda_ssh_connections);
DROP TABLE ssh_down_guard;
DROP TABLE balda_ssh_connections;
