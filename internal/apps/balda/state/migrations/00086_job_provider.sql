-- +goose Up
ALTER TABLE balda_scheduled_jobs ADD COLUMN provider_id TEXT NOT NULL DEFAULT '';
ALTER TABLE balda_scheduled_jobs ADD COLUMN session_generation INTEGER NOT NULL DEFAULT 0
    CHECK (session_generation >= 0);
ALTER TABLE balda_webhook_routes ADD COLUMN provider_id TEXT NOT NULL DEFAULT '';
ALTER TABLE balda_webhook_admissions ADD COLUMN provider_id TEXT NOT NULL DEFAULT '';

CREATE TABLE balda_retired_schedule_sessions (
    schedule_id TEXT NOT NULL,
    session_generation INTEGER NOT NULL CHECK (session_generation >= 0),
    through_version INTEGER NOT NULL CHECK (through_version > 0),
    PRIMARY KEY (schedule_id, session_generation)
);

CREATE INDEX idx_balda_schedule_runs_unsettled
    ON balda_schedule_runs (schedule_id, definition_version)
    WHERE dispatch_state IN ('pending', 'retrying', 'publishing')
       OR (dispatch_state = 'dispatched' AND closed_at = '');

-- +goose Down
-- A binary rollback leaves the additive schema in place. Reject a destructive
-- downgrade once it could lose a provider selection or revive an old session.
CREATE TEMP TABLE job_provider_down_guard (unsafe INTEGER CHECK (unsafe = 0));
INSERT INTO job_provider_down_guard SELECT 1 WHERE
    EXISTS (SELECT 1 FROM balda_scheduled_jobs WHERE provider_id <> '' OR session_generation <> 0)
    OR EXISTS (SELECT 1 FROM balda_webhook_routes WHERE provider_id <> '')
    OR EXISTS (SELECT 1 FROM balda_webhook_admissions WHERE provider_id <> '')
    OR EXISTS (SELECT 1 FROM balda_retired_schedule_sessions);
DROP TABLE job_provider_down_guard;
DROP INDEX idx_balda_schedule_runs_unsettled;
DROP TABLE balda_retired_schedule_sessions;
ALTER TABLE balda_webhook_admissions DROP COLUMN provider_id;
ALTER TABLE balda_webhook_routes DROP COLUMN provider_id;
ALTER TABLE balda_scheduled_jobs DROP COLUMN session_generation;
ALTER TABLE balda_scheduled_jobs DROP COLUMN provider_id;
