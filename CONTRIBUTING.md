# Contributing

Thanks for contributing to `balda`.

## Development Setup

1. Use Go `1.26.11` (see `go.mod`).
2. Clone the repository and fetch dependencies:

```bash
go mod tidy
```

3. Run balda locally when needed:

```bash
go run ./cmd/balda --help
```

## Focused test feedback

From the Baldaworks workspace, use the affected package and an anchored test
name during development. This example exercises the shared Backoffice handler
with its SQLite provider. Set WORK to your Balda worktree name.

```bash
GOFLAGS='-count=1 -v' PACKAGES=./internal/apps/balda RUN='^TestBackofficeSharedHandlerContribution$' \
  task worktree:run PROJECT=balda WORK=test-speed TARGET=test
```

Check for one `=== RUN` and a passing result for that name. The handler must
redirect `/balda/backoffice/login` and return 404 for the unrelated paths.
Run again after each edit. Omit `RUN` to check the package and include other
affected packages in `PACKAGES` (space-separated) for cross-package changes.
Before submitting, run the gates below with both filters unset.

In a standalone Balda checkout, use the same environment variables with
`task test` or `task test:timing` in place of the workspace command.

### Measuring startup on Linux or WSL

The optional diagnostic target uses the same selection with the race detector,
`-count=1` and the CI timeout. It retains the shared Go build cache. The
timestamp immediately before the outer task includes Taskfile dispatch.
Without this timestamp the report only measures the inner command.

```bash
time BALDA_TIMING_ENTRY="$(date -u '+%Y-%m-%dT%H:%M:%S.%NZ')" \
  PACKAGES=./internal/apps/balda RUN='^TestBackofficeSharedHandlerContribution$' \
  task worktree:run PROJECT=balda WORK=test-speed TARGET=test:timing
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

Use `statetest.TempSQLite(t)` for a private file when the test needs an empty
current schema. The first use in each test binary still builds that schema.
Later tests get separate copies of a closed, checkpointed database. Exercise
initial creation, migration and recovery directly when testing those contracts.
If a fixture hides a failure or leaks state, restore the original setup and
rerun the affected cases in isolation and with `-race -shuffle=on -count=2`.
Revert added complexity if repeated measurements show no benefit.

## Required Quality Gates

Before opening or updating a PR, run the full race suite and both linters.
From the workspace root, with `WORK` set to your worktree name:

```bash
task worktree:run PROJECT=balda WORK=test-speed TARGET=test
task worktree:run PROJECT=balda WORK=test-speed TARGET=lint
task worktree:run PROJECT=balda WORK=test-speed TARGET=arch-lint
```

In a standalone checkout:

```bash
go test -race ./...
go tool golangci-lint run
go tool go-arch-lint check --project-path .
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
`scripts/ci/run-go-test-with-timing.sh`. The runner preserves the race,
coverage, timeout, and integration-tag scope while publishing a Markdown job
summary and an artifact containing the exact command, sorted package inventory,
raw `go test -json` stream, readable test log, and the 20 slowest packages and
tests. Run the same instrumentation locally with:

```bash
./scripts/ci/run-go-test-with-timing.sh test
./scripts/ci/run-go-test-with-timing.sh sqlite
```

For before/after comparisons, use three successful pull-request runs with the
same workflow, runner class, cache policy, and test inventory. Compare the
median `test` and `sqlite-integration` job wall times, and retain the run URLs
and timing artifacts in the related Story.

CI divides the general package inventory into two deterministic shards. The
`test` job remains the required aggregation check: it fails unless both shards
pass, verifies that their union exactly matches `go list ./...` with no
duplicates, merges their atomic coverage profiles, runs `govulncheck`, and
uploads the same final `coverage.out`. Measure the optimized critical path from
the start of the slower shard through completion of this aggregation job, and
record the sum of both shard durations when comparing runner-minute cost.

The `MCP native execution and persistence` workflow runs only for selected paths,
so its `native-launch` jobs are additional checks when triggered, not required
branch checks. Keep every required job enabled for all pull requests to `main`.

## Database Integration Checks

State database integration suites are explicitly tagged and run separately:

```bash
go test -race -tags=integration,sqlite ./internal/apps/balda/state
BALDA_TEST_POSTGRES_DSN='postgres://postgres:test-only@localhost:5432/postgres?sslmode=disable' \
  go test -race -tags=integration,postgres ./internal/apps/balda/state
```

Use a disposable PostgreSQL database with permission to create/drop test schemas.
Each test gets an isolated schema and cleans it up. An explicit PostgreSQL run
fails if the DSN is missing. Both backends have separate required CI jobs;
configuration and dispatch unit tests remain untagged.

## Database Migrations

Create sequential SQL migration files with the project-pinned Goose CLI:

```bash
go tool goose -s -dir internal/apps/balda/state/migrations create <name> sql
go tool goose -s -dir internal/apps/balda/state/postgres_migrations create <name> sql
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
go tool goose -dir internal/apps/balda/state/migrations validate
go tool goose -dir internal/apps/balda/state/postgres_migrations validate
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
