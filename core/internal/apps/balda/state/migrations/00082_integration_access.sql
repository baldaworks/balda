-- +goose Up
-- Rebuild the table because SQLite cannot drop the inline principal uniqueness.
CREATE TABLE balda_user_bindings_new (
    binding_id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL,
    channel_type TEXT NOT NULL
        CHECK (channel_type <> '' AND channel_type = lower(trim(channel_type))),
    principal TEXT NOT NULL CHECK (principal <> '' AND principal = trim(principal)),
    display_name TEXT NOT NULL DEFAULT '',
    provenance TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL CHECK (created_at <> ''),
    updated_at TEXT NOT NULL CHECK (updated_at <> ''),
    provider_username TEXT NOT NULL DEFAULT '',
    provider_first_name TEXT NOT NULL DEFAULT '',
    integration_id TEXT NOT NULL DEFAULT '',
    subject_scope TEXT NOT NULL DEFAULT '',
    UNIQUE (channel_type, integration_id, principal),
    FOREIGN KEY (user_id) REFERENCES balda_users(user_id) ON DELETE CASCADE
);

INSERT INTO balda_user_bindings_new
    (binding_id, user_id, channel_type, principal, display_name, provenance, created_at, updated_at, provider_username, provider_first_name)
SELECT binding_id, user_id, channel_type, principal, display_name, provenance, created_at, updated_at, provider_username, provider_first_name
FROM balda_user_bindings;

DROP TABLE balda_user_bindings;
ALTER TABLE balda_user_bindings_new RENAME TO balda_user_bindings;
CREATE INDEX idx_balda_user_bindings_user ON balda_user_bindings(user_id, channel_type, principal);

-- A verified external subject has one canonical user, but may receive
-- independent grants for several integrations on the same server.
CREATE TABLE balda_binding_subjects (
    channel_type TEXT NOT NULL,
    subject_scope TEXT NOT NULL,
    principal TEXT NOT NULL,
    user_id TEXT NOT NULL REFERENCES balda_users(user_id) ON DELETE CASCADE,
    PRIMARY KEY (channel_type, subject_scope, principal)
);
CREATE INDEX idx_balda_binding_subject_grants
    ON balda_user_bindings(channel_type, subject_scope, principal);

ALTER TABLE balda_binding_invitations ADD COLUMN integration_id TEXT NOT NULL DEFAULT '';
DROP INDEX idx_balda_binding_invitation_current;
CREATE UNIQUE INDEX idx_balda_binding_invitation_current
    ON balda_binding_invitations(user_id, channel_type, integration_id, integration_key)
    WHERE consumed_at = '' AND revoked_at = '';

-- +goose Down
-- Restoring the old uniqueness rule requires a coordinated backup restore.
SELECT * FROM balda_integration_access_requires_backup_restore;
