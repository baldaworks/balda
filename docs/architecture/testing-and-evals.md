# Testing and Evals

Owner: Balda maintainers  
Status: active

## Invariants

- Architecture contracts are enforced by `go-arch-lint`.
- Built-in runtime integration coverage remains first-class.
- Reliability scenarios cover redelivery, retry, and terminal failure flows.
- Projection and runtime behavior are testable without external infra.

## Running tests

Run these targets from the Baldaworks workspace root. Set `WORK` to your
Balda worktree name. Each target runs Go tests with the race detector.

| Target | Go build tags | Scope |
| --- | --- | --- |
| `test` | none | Unit tests for local behavior such as validation and event mapping |
| `test:integration` | `integration` | Integrations with real dependencies such as SQLite, embedded JetStream and network listeners |
| `test:e2e` | `e2e` | End-to-end scenarios such as HTTP ingress through the actor runtime |
| `test:all` | `unit,integration,e2e` | All three suites in one run |

The general CI job uses the same three tags as `test:all`. Backend contracts
run separately with `integration,sqlite` or `integration,postgres`. See
[Contributing](../../CONTRIBUTING.md) for the database setup and required checks.

Set `PACKAGES` to space-separated Go package paths and `RUN` to a Go test
name pattern. Both are optional. Check that the selected test ran, since a
pattern that matches nothing can still exit successfully.

```sh
PACKAGES=./internal/apps/balda/jobs RUN='^TestNewEventProjectorRequiresConsumer$' \
  task worktree:run PROJECT=balda WORK="$WORK" TARGET=test
PACKAGES=./internal/apps/balda/jobs RUN='^TestEventProjectorReplayAfterRestartRemainsIdempotent$' \
  task worktree:run PROJECT=balda WORK="$WORK" TARGET=test:integration
PACKAGES=./internal/apps/balda RUN='^TestWebhookActorRuntimeFromHTTP$' \
  task worktree:run PROJECT=balda WORK="$WORK" TARGET=test:e2e
task worktree:run PROJECT=balda WORK="$WORK" TARGET=test:all
```

For timing on Linux or WSL, pass the suite tags through `GOFLAGS`. The timing
runner also accepts `PACKAGES` and `RUN`.

```sh
GOFLAGS=-tags=integration PACKAGES=./internal/apps/balda/jobs \
  RUN='^TestEventProjectorProjectsJobEventIdempotently$' \
  task worktree:run PROJECT=balda WORK="$WORK" TARGET=test:timing
```

## Placing a test

Choose the suite by the behavior under test. For example, the
[projector unit tests](../../core/internal/apps/balda/jobs/projector_test.go)
record the event passed to the store. The
[replay tests](../../core/internal/apps/balda/jobs/projector_integration_test.go)
need real persistence to detect duplicate records after a restart.

- Unit files use `*_test.go` and `//go:build unit || (!integration && !e2e)`.
  This includes them by default and when `unit` is explicitly requested.
- Integration files use `*_integration_test.go` and `//go:build integration`.
- End-to-end files use `*_e2e_test.go` and `//go:build e2e`.
- Put helpers shared across suites in separate test files that compile in
  every suite that needs them. Keep backend and platform constraints on
  the files that require them.

## Database fixtures

Each test binary builds its SQLite schema on first use. Tests copy the closed
database into a private temporary directory. Inside `state`, upgrade tests can
start from a cached empty predecessor, insert their old data and run the actual
upgrade. Reopening a database preserves all writes from the same case.

PostgreSQL provider contract cases can reuse an exclusively held schema between
cases. Cleanup resets rows and identities after connections close. Concurrent
cases can use independent schemas. Run the state contracts with a disposable
PostgreSQL instance via `task worktree:run PROJECT=balda WORK="$WORK" TARGET=qa:db`.

## Related tests

- `internal/apps/balda/eventbus/nats/connection_integration_test.go`
- `internal/apps/balda/execution/host_test.go`
- `internal/apps/balda/application_lifecycle_test.go`
- `internal/apps/balda/actors/turn_dispatcher_test.go`
- `internal/apps/balda/jobs/service_integration_test.go`
- `internal/apps/balda/channel/webhook/receiver_test.go`
- `internal/apps/balda/handlersfx/telegram_command_test.go`

## Related packages

- `internal/apps/balda/eventbus/nats`
- `internal/apps/balda/execution`
- `internal/apps/balda/jobs`
- `internal/apps/balda/channel/webhook`
- `internal/apps/balda/handlersfx`
- `internal/apps/balda`

## Update triggers

- New ingress channels.
- New actor types or lifecycle stages.
- Changes to command/event subjects, settlement, or projection rules.

## Chat session archive evidence

[The Backoffice UI review guide](../reference/backoffice-ui-review.md)
covers browser and authenticated application checks. The end-to-end test
[`TestChatArchiveSharedProviderLifecycleAndTurns`](../../core/internal/apps/balda/chat_archive_e2e_test.go)
exercises the selected SQLite provider, ADK session storage, deterministic
provider, session manager, original-input admission and committed-final
execution/replay. It covers durable
reopen, memory boot replacement, reset/close/fallback identity and late committed
replay without another model invocation. Tagged shared backend contracts run
against both SQLite and disposable PostgreSQL for storage/authority behavior.
The SQL-only archive reader has no provider or session accessor; production
ports remain enforced by `.go-arch-lint.yml`. All durable requirement/evidence
mapping and independent acceptance live in Beads Story `balda-x22c`.
