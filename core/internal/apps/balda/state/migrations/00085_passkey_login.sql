-- +goose Up
CREATE TABLE balda_passkey_logins (
    token_digest BLOB NOT NULL PRIMARY KEY CHECK (length(token_digest) = 32),
    browser_digest BLOB NOT NULL CHECK (length(browser_digest) = 32),
    csrf_digest BLOB NOT NULL CHECK (length(csrf_digest) = 32),
    ceremony_data BLOB NOT NULL CHECK (length(ceremony_data) BETWEEN 1 AND 32768),
    created_at TEXT NOT NULL CHECK (created_at <> ''),
    expires_at TEXT NOT NULL CHECK (expires_at > created_at)
);
CREATE INDEX idx_balda_passkey_login_expiry ON balda_passkey_logins(expires_at);

-- +goose Down
DROP TABLE balda_passkey_logins;
