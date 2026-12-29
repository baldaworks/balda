//go:build integration && (sqlite || postgres)

package state

import (
	"database/sql"
	"encoding/json"
	"testing"

	"github.com/pressly/goose/v3"
)

func checkJobProviderMigration(t *testing.T, db *sql.DB, migrations *goose.Provider, previous int64) {
	t.Helper()
	ctx := t.Context()
	if _, err := migrations.UpTo(ctx, previous); err != nil {
		t.Fatal(err)
	}
	for _, insert := range []string{
		`INSERT INTO balda_scheduled_jobs
			(job_id, session_id, channel_type, address_key, address_json, content, schedule_spec,
			 next_run_at, created_at, updated_at, source, keep_session)
			VALUES ('daily', '', '', '', '', 'original', '0 9 * * *',
			 '2026-10-08T09:00:00Z', '2026-10-07T00:00:00Z', '2026-10-07T00:00:00Z', 'managed', 1)`,
		`INSERT INTO balda_schedule_runs
			(run_id, schedule_id, trigger, trigger_key, definition_version, requested_at, payload_json, created_at, updated_at)
			VALUES ('run-1', 'daily', 'manual', 'manual:one', 1, '2026-10-07T00:00:00Z',
			  '{"JobID":"daily","KeepSession":true,"Content":"original"}', '2026-10-07T00:00:00Z', '2026-10-07T00:00:00Z')`,
		`INSERT INTO balda_webhook_routes (name, source, prompt_template, auth_type, auth_header, secret_verifier, created_at, updated_at)
			VALUES ('orders', 'managed', 'original', 'header', 'X-Key', 'verifier', '2026-10-07T00:00:00Z', '2026-10-07T00:00:00Z')`,
		`INSERT INTO balda_webhook_admissions (route_name, dedupe_key, request_id, prompt, job_id, session_id, created_at)
			VALUES ('orders', 'one', 'one', 'original', 'job-one', 'wh-one', '2026-10-07T00:00:00Z')`,
	} {
		if _, err := db.ExecContext(ctx, insert); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := migrations.Up(ctx); err != nil {
		t.Fatal(err)
	}
	var provider, route, admission, payload string
	var generation int64
	err := db.QueryRowContext(ctx, `SELECT j.provider_id, j.session_generation, r.payload_json, w.provider_id, a.provider_id
		FROM balda_scheduled_jobs j JOIN balda_schedule_runs r ON j.job_id = r.schedule_id
		CROSS JOIN balda_webhook_routes w JOIN balda_webhook_admissions a ON w.name = a.route_name
		WHERE j.job_id = 'daily' AND j.keep_session = 1 AND r.run_id = 'run-1' AND w.name = 'orders' AND a.dedupe_key = 'one'`).
		Scan(&provider, &generation, &payload, &route, &admission)
	if err != nil || provider != "" || generation != 0 || route != "" || admission != "" {
		t.Fatalf("upgraded selection = %q/%d, %q, %q, err=%v", provider, generation, route, admission, err)
	}
	var snapshot ScheduledJobRecord
	if err := json.Unmarshal([]byte(payload), &snapshot); err != nil || snapshot.ProviderID != "" ||
		snapshot.SessionGeneration != 0 || !snapshot.KeepSession || snapshot.JobID != "daily" || snapshot.Content != "original" {
		t.Fatalf("upgraded snapshot = %+v, err=%v", snapshot, err)
	}
}
