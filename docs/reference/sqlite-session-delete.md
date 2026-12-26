# SQLite runtime session deletion

Investigation balda-ire0 covers the reset on 2026-10-20 at 13:44 UTC on e0edbe5.
The recorded connection acquisition took 0.005872 ms. Execution took
11311.596883 ms. The caller received a deadline error. A subsequent check
found the runtime row and events absent. Preserve the separate chat archive
and avoid replaying a production reset to diagnose latency.

In internal/apps/balda/state/sqlite_runtime_session_service.go, Delete
measures db.Conn separately from the entire ExecContext call. The latter
includes any time SQLite spends waiting for a writer and completing storage
work. Pool acquisition accounts for less than 0.001% of this sample.
Increasing the pool size has no support in this evidence.

## Missing evidence

Session and event indexes exist. No pre-delete event count, byte volume,
query plan for the incident database, overlapping writer transaction
timeline, busy-handler timing, checkpoint duration or device queue and
flush latency series survives for this interval. Later free-space readings
on another volume cannot identify the cause. The eventual absence of rows
does not establish the commit time relative to cancellation.

## Reproduction boundary

Use a disposable database at the incident schema version with synthetic
events. Compare identical keyed deletes at fixed event counts, first
without other writers and then with a writer held for a known interval.
Repeat with increasing event counts. Record aggregate query plans, elapsed
times, checkpoint and device latency, and post-cancellation row counts.
Keep message bodies and identifiers out of diagnostics. Any tuning or
storage change needs independent review and validation.
