-- +goose Up
ALTER TABLE balda_binding_invitations
    ALTER COLUMN issued_by DROP NOT NULL,
    ADD COLUMN issued_by_service_account TEXT NOT NULL DEFAULT '',
    ADD CONSTRAINT balda_binding_invitations_one_issuer
        CHECK ((issued_by IS NOT NULL) = (issued_by_service_account = ''));
