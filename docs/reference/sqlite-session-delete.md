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

## Shared pool pressure

The Valera incident on 2026-11-11 is a separate observation (balda-c6z3).
The host HDD exhibited 92–98% utilization with 34–38% CPU I/O wait.
An unauthenticated request returned promptly while a request requiring
a session lookup exceeded five seconds. The node had free space. Other
workloads used the same disk. No statement trace identifies a single
initiating operation. Earlier ACP buffer warnings alone cannot establish
that they caused the stall.

The SQLite provider samples database/sql counters once per second without
taking a connection. Look for `sqlite pool pressure` when all connections
are in use across samples spanning three seconds or completed waits add
at least a second in one interval. Reports are limited to one per 30 seconds
per provider. Busy samples may represent multiple transactions. Completed
waits include cancellation. On Linux the optional host I/O fields report
the kernel's 10-second pressure averages. They cannot identify a specific
disk or a particular writer.

TestSQLiteWriterBlocksSharedPool holds a separate writer transaction in a
disposable database. A write on the shared connection delays even SELECT 1
until its acquisition deadline. Releasing the writer restores progress.
This reproduces blocking without ACP or transport ingress. Correlate a new
incident with device latency, queue depth and per-process I/O in the same
time window before attributing the cause. No pool or busy timeout tuning
is part of this change.
