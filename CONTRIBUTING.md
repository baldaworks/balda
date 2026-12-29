# Contributing

Thanks for contributing to `balda`.

## Development Setup

The root [go.work](go.work) joins four Go modules. Use Go 1.27.5 and Task
from the checkout root. Core owns the CLI and runtime. Gateway owns the
HTTP webhook handler. Backoffice owns the UI. The API module contains the
OpenAPI contract, generated client and server, and webhook admission types.
Backoffice also requires Node.js 22 and npm.

Run `task build` to build the workspace. For a single module, run
`task core:build`, `task backoffice:build`, `task gateway:build` or
`task api:build`. Run `task api:generate` after editing the contract.
The CLI is available as `core/bin/balda`.

## Test suites

Use `task test` for the unit suite. It runs without
a running database, a listener or a helper process. The Taskfile also enables
the race detector. From the workspace root, replace `test-layout` with your worktree.

```bash
task worktree:run PROJECT=balda WORK=test-layout TARGET=test
task worktree:run PROJECT=balda WORK=test-layout TARGET=test:integration
task worktree:run PROJECT=balda WORK=test-layout TARGET=test:e2e
task worktree:run PROJECT=balda WORK=test-layout TARGET=test:all
```

Keep tests beside the package they exercise. Split mixed files by dependency.
The three suites are independently selectable with Go build constraints.

| File | Build expression | Scope |
| --- | --- | --- |
| `*_test.go` | `unit \|\| (!integration && !e2e)` | Single behaviour with in-memory dependencies or fakes |
| `*_integration_test.go` | `integration` | Store, local socket, broker, subprocess, or other real adapter |
| `*_e2e_test.go` | `e2e` | Product flow through CLI, HTTP or a running application |
| `*_fixture_test.go` | Untagged or the union of its consumers | Shared setup without test entry points |

Put the expression after `//go:build` above the package line. Keep OS
constraints as well. Tag every entry point so it runs in just one suite.
`test:all` sets `-tags=unit,integration,e2e` in one invocation. The additional
SQLite and PostgreSQL backend contracts have their own jobs. Browser hosts and
external native CLIs still require their documented opt-in environment.

## Focused test feedback

From the Baldaworks workspace, use the affected package and an anchored test
name during development. This example exercises the shared Backoffice handler
with its SQLite provider. Set WORK to your Balda worktree name.

```bash
GOFLAGS='-count=1 -v' PACKAGES=./internal/apps/balda RUN='^TestBackofficeSharedHandlerContribution$' \
  task worktree:run PROJECT=balda WORK=test-layout TARGET=test:integration
```

Check for one `=== RUN` and a passing result for that name. The handler must
redirect `/balda/backoffice/login` and return 404 for the unrelated paths.
Run again after each edit. Omit `RUN` to check the package and include other
affected packages in `PACKAGES` (space-separated) for cross-package changes.
Before submitting, run the gates below with both filters unset.

In a standalone Balda checkout, use the same environment variables with
`task test:integration` or `GOFLAGS=-tags=integration task test:timing`.

### Measuring startup on Linux or WSL

The optional diagnostic target uses the same selection with the race detector,
`-count=1` and the CI timeout. It retains the shared Go build cache. The
timestamp immediately before the outer task includes Taskfile dispatch.
Without this timestamp the report only measures the inner command.

```bash
time BALDA_TIMING_ENTRY="$(date -u '+%Y-%m-%dT%H:%M:%S.%NZ')" \
  PACKAGES=./internal/apps/balda RUN='^TestBackofficeSharedHandlerContribution$' \
  GOFLAGS=-tags=integration task worktree:run PROJECT=balda WORK=test-layout TARGET=test:timing
```

Each invocation prints a new directory under `tmp/test-timing`. Use
`environment.txt` for the revision, Go version, processor count, filesystem
and wrapper timestamps. Check `inventory.txt` for the command and packages,
then `timeline.tsv` for actual starts, selected tests (run) and results.
Timestamps come from the wrapper and Go's JSON events on the same host.
`timing.md` separates the summary tool build, time to first package and test,
and time to the test command's exit. Shell `time` also includes report writing.
Package startup can include compilation, linking and waiting for a worker.
The Backoffice example records fixture setup through handler registration.
This duration is already part of the test's time. Avoid adding overlapping
packages or parent and child tests.

Repeat each selection at least three times with the same flags, host, cache
policy and parallelism, one command at a time. Compare the median and range
of `Task to first test` and `Task to result`. Exclude competing builds, failed,
incomplete, cached or empty runs. Verify matching `run` and `skip` events and
measure any changes to the test inventory separately. The report records the
test exit code even if Task wraps it. Keep raw logs private.

### Reusing SQLite fixtures

Use `statetest.TempSQLite(t)` for a private file with an empty current schema.
Use `statetest.SeedSQLite(t, path)` for an application-owned path. The first
use in each test binary builds the schema once.
Later tests get separate copies of a closed, checkpointed database. Exercise
initial creation, migration and recovery directly when testing those contracts.
If a fixture hides a failure or leaks state, restore the original setup and
rerun the affected cases in isolation and with `-race -shuffle=on -count=2`.
Revert added complexity if repeated measurements show no benefit.

## Required Quality Gates

Before opening or updating a PR, run the full race suite and both linters.
From the workspace root, with `WORK` set to your worktree name:

```bash
task worktree:run PROJECT=balda WORK="$WORK" TARGET=test
task worktree:run PROJECT=balda WORK="$WORK" TARGET=test:all
task worktree:run PROJECT=balda WORK="$WORK" TARGET=lint
task worktree:run PROJECT=balda WORK="$WORK" TARGET=arch-lint
```

In a standalone checkout:

```bash
task test
task test:all
task lint
task arch-lint
```

The CI race and coverage job uses a 20-minute per-package timeout. Backoffice
tests use a shared low-cost bcrypt hash for fixture users; the production
password hash still uses cost 12 and is checked in `userpassword` tests. Keep
real login and password-change assertions when changing those fixtures.

## Main Branch Checks

GitHub protects `main` with these required GitHub Actions job checks on every
pull request: `lint`, `test`, `sqlite-integration`, `postgres-integration`,
`architecture-lint`, `projection-replay`, `jetstream-integration`, and
`ingress-e2e`. All eight must finish successfully before a PR can merge. The
rule also applies to repository administrators. A PR is required, but no
approving review is required. Auto-merge is currently disabled for this
repository; enabling it later does not remove these required checks.

The `test` and `sqlite-integration` jobs run through
`core/scripts/ci/run-go-test-with-timing.sh`. The runner preserves the race,
coverage, timeout, and integration-tag scope while publishing a Markdown job
summary and an artifact containing the exact command, sorted package inventory,
raw `go test -json` stream, readable test log, and the 20 slowest packages and
tests. Use `TARGET=test:timing` locally. Set `GOFLAGS=-tags=unit,integration,e2e` for the combined inventory.

For before/after comparisons, use three successful pull-request runs with the
same workflow, runner class, cache policy, and test inventory. Compare the
median `test` and `sqlite-integration` job wall times, and retain the run URLs
and timing artifacts in the related Story.

The required `test` job runs the combined suites with one atomic coverage profile,
runs `govulncheck` and uploads `coverage.out`.

The `MCP native execution and persistence` workflow runs only for selected paths,
so its `native-launch` jobs are additional checks when triggered, not required
branch checks. Keep every required job enabled for all pull requests to `main`.

## Database Integration Checks

State database integration suites are explicitly tagged and run separately:

```bash
GOFLAGS=-tags=integration,sqlite PACKAGES=./internal/apps/balda/state task core:test
BALDA_TEST_POSTGRES_DSN='postgres://postgres:test-only@localhost:5432/postgres?sslmode=disable' \
  GOFLAGS=-tags=integration,postgres PACKAGES=./internal/apps/balda/state task core:test
```

Use a disposable PostgreSQL database with permission to create/drop test schemas.
An explicit PostgreSQL run fails if the DSN is missing. To run both state
backends in the workspace with an automatically removed PostgreSQL container,
use Docker and the following target. Set `RUN` to select a subset.

```bash
task worktree:run PROJECT=balda WORK="$WORK" TARGET=qa:db
```

Sequential PostgreSQL provider contract cases share a migrated test schema.
Cleanup empties its tables, restarts identities and restores the initial provider
state. Cases must remove any schema objects they install. Concurrent cases get
separate schemas when the shared one is busy. Migration tests use fresh schemas.
Both backends have separate required CI jobs.

## Database Migrations

Create sequential SQL migration files with the project-pinned Goose CLI:

```bash
go -C core tool goose -s -dir internal/apps/balda/state/migrations create <name> sql
go -C core tool goose -s -dir internal/apps/balda/state/postgres_migrations create <name> sql
```

Use the SQLite or PostgreSQL command for the backend being changed. Fill in
the generated `Up` section. Choose a version above both SQL files and registered
Go migrations for that backend; the CLI's sequential allocator sees only files
in the selected directory. SQLite Go registrations are in
`state/00020_runtime_session_tables.go`; PostgreSQL Go registrations are local
to the provider in `state/postgres_migrations.go`. Keep PostgreSQL's global
registry disabled so SQLite callbacks cannot enter its history.

Use a transactional Go migration for a data upgrade that needs Go normalization.
Read and write through the callback's `*sql.Tx`, including data-conversion
markers; the Goose version marker commits in the same transaction. Schema and
data conversion belong to `internal/apps/balda/state`. Credential bootstrap
belongs to Backoffice and runs separately from database upgrades.

Validate both embedded SQL migration directories:

```bash
go -C core tool goose -dir internal/apps/balda/state/migrations validate
go -C core tool goose -dir internal/apps/balda/state/postgres_migrations validate
```

Balda applies migrations through the embedded Goose providers when it opens
the selected database. Run the tagged integration suite against a disposable
database before shipping a migration.

## Code Standards

- Follow idiomatic Go and Google Go best practices.
- Prefer project-local tooling via `go tool ...` when available.
- Use Conventional Commits for commit messages.
- Sync shared branches with merge (`git pull --no-rebase`), not rebase.
- Keep Balda actor execution on generic `github.com/baldaworks/go-actorlayer`. Do not add extra adapter or runtime-provider selector packages around it.
- `balda.provider` is the single app-scoped provider runtime for Balda sessions; actor code must not choose providers.

## Logging Policy

- Allowed: `github.com/rs/zerolog`, `log/slog`.
- Disallowed: `logrus`, `zap`, direct standard `log` usage.
- Initialize logging through `internal/logging.Init()`.
- Prefer structured fields over formatted strings.

## Documentation Policy

- Keep `README.md` focused on installation and usage.
- Treat `README.md` as the public product landing page: explain the value,
  show a short first-run path, and link to focused guides. Feature changes
  should update that overview only when the user-facing story changes.
- Put operational procedures, migrations, recovery steps, and configuration
  details under `docs/reference/`, rather than appending them to the README.
- Use reserved example domains and synthetic identities in documentation and
  test fixtures. Do not publish private deployment addresses or topology.
- Keep `docs/balda.md` as the technical-reference entry point and put detailed
  contracts in the relevant page under `docs/reference/`.
- Keep `AGENTS.md` focused on agent workflow guardrails.
- If bot commands or config contracts change, update `README.md` and the
  relevant technical-reference page.
