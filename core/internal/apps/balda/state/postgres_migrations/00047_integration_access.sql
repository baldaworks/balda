-- +goose Up
ALTER TABLE balda_user_bindings
    DROP CONSTRAINT balda_user_bindings_channel_type_principal_key,
    ADD COLUMN integration_id TEXT COLLATE "C" NOT NULL DEFAULT '',
    ADD COLUMN subject_scope TEXT COLLATE "C" NOT NULL DEFAULT '',
    ADD UNIQUE (channel_type, integration_id, principal);

-- A verified external subject has one canonical user, but may receive
-- independent grants for several integrations on the same server.
CREATE TABLE balda_binding_subjects (
    channel_type TEXT COLLATE "C" NOT NULL,
    subject_scope TEXT COLLATE "C" NOT NULL,
    principal TEXT COLLATE "C" NOT NULL,
    user_id TEXT COLLATE "C" NOT NULL REFERENCES balda_users(user_id) ON DELETE CASCADE,
    PRIMARY KEY (channel_type, subject_scope, principal)
);
CREATE INDEX idx_balda_binding_subject_grants
    ON balda_user_bindings(channel_type, subject_scope, principal);

ALTER TABLE balda_binding_invitations ADD COLUMN integration_id TEXT COLLATE "C" NOT NULL DEFAULT '';
DROP INDEX idx_balda_binding_invitation_current;
CREATE UNIQUE INDEX idx_balda_binding_invitation_current
    ON balda_binding_invitations(user_id, channel_type, integration_id, integration_key)
    WHERE consumed_at = '' AND revoked_at = '';

-- +goose Down
-- Restoring the old uniqueness rule requires a coordinated backup restore.
SELECT * FROM balda_integration_access_requires_backup_restore;
