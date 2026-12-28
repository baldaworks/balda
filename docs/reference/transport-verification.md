# Chat integration verification

The rehearsal used Core `0034e7d6` (previous), Core `b24fcb09` (candidate)
and Backoffice `ea5b04a` with the published ogen client from `79a954aa`.
The candidate includes the test host and the pre-activation account check.
The typed API is unchanged from the client revision.

## Repeat from the workspace

Use Linux, Bash, Go, Docker, Python 3 with SQLite, GNU tar, a local CA bundle
and a checkout containing the previous commit. The image task builds the
committed Core HEAD and the fixed previous revision. It uses the local Go
toolchain with static release flags and the scratch stage of each release
Dockerfile. The images use local `balda-transport-qa` tags. Run one rehearsal
at a time. The scripts use disposable data, a private Docker network and a
separate PostgreSQL 17.6 container. No provider credentials are needed.
Set `work` to the worktree name shared by the two projects.

```sh
work=transport-integrations-adr
task worktree:run PROJECT=balda WORK="$work" TARGET=qa:transport-db
task worktree:run PROJECT=balda WORK="$work" TARGET=qa:transport-images
task worktree:run PROJECT=balda WORK="$work" TARGET=qa:transport-rollback
task worktree:run PROJECT=balda WORK="$work" TARGET=test:all
task worktree:run PROJECT=balda WORK="$work" TARGET=lint
task worktree:run PROJECT=balda WORK="$work" TARGET=arch-lint
task worktree:run PROJECT=balda WORK="$work" TARGET=core-api-generate
task worktree:git PROJECT=balda WORK="$work" -- diff --exit-code -- api/core/gen
task worktree:run PROJECT=backoffice WORK="$work" TARGET=test
task worktree:run PROJECT=backoffice WORK="$work" TARGET=browser:test
task worktree:run PROJECT=backoffice WORK="$work" TARGET=laravel:check
```

For the cross-application Playwright run follow the
[Backoffice integration browser suite](https://github.com/baldaworks/backoffice/blob/ea5b04a/README.md#integration-browser-suite).
It uses `qa:integration-browser`, `preview` and `browser:integrations`. Never
point this write and delete test at a shared server.

## Results

| Requirement | Passing evidence |
| --- | --- |
| BASE-001 | Candidate validated and started on empty SQLite with a bootstrapped administrator and zero bots. `TestPreviousEmptyInstallation` and the first browser inventory cover the empty state. |
| CRUD-001 | `TestCoreIntegrationManagement` created two bots of each type. Playwright exercised create, edit, enable, disable and deletion, including stable IDs on edit. |
| LIST-001 | Search, transport and status filters, sort reversal, second page and recovery after last-row deletion passed. |
| FORM-001 | All four forms passed in Chromium at 1280 and 390 px. A rejected check retained ordinary inputs and cleared secrets. |
| LIFE-001 | Identity rejection, failed registration, retry, duplicate identity and stale revisions were checked through the API. `TestManagedPipeline` exercised failure of one peer per pair. |
| TG-001 | `TestManagedTelegramReceiversAndModeChange` and `TestManagedTelegramIdentityAndRegistrationAreDistinct` cover the two modes and split identity and registration failures. |
| FILTER-001 | `TestManagedFiltersPreserveTopicsAndPublicRules` and Playwright cover independent direct and group switches, both off, topics and re-enabling. |
| ROUTE-001 | Managed transport tests cover Slack signatures and workspaces, Mattermost reconnects and slash commands, Telegram and Zulip callbacks. `TestPreviousCallbacksRetireSeparatelyAndOnlyForOrigin` checks endpoint ownership. |
| SCOPE-001 | The eight-peer pipeline checked grants, cancellation, equal local addresses, restart, Badger and delayed destinations. Browser checks covered alias retarget after run admission and an orphaned archive link. |
| IMPORT-001 | Both provider contracts, frozen SQLite 78 and PostgreSQL 43 fixtures, read-only YAML and environment overrides passed. |
| RETRY-001 | Both transport import tests exercised missing protection, conflicts, injected failure, concurrent attempts and restart. `TestUnconfirmedImportRetainsItsAccount` covered a disabled origin, token rotation and attempted reassignment. `TestPreviousTransportSettings` covers the configuration boundary. |
| ROLL-001 | Both stopped snapshots restored the old callback and exactly one queued report for the original bot and user 42. |
| SEC-001 | Core rejected anonymous and operator writes. Administrator sessions and a service account used the typed API. SQL and browser tests checked credential protection and redaction. |
| SCOPE-002 | `TestLateOpenCannotOverrideDisable`, `TestSerialReplacementDrainsOldClient` and ambiguous destination checks passed. |

The Docker rehearsal uses a synthetic Zulip HTTP peer and real JetStream.
The sender is compiled against the old sources. It queues an unscoped
delivery in `BALDA_COMMANDS` with Core stopped. The snapshot includes SQL,
Badger and the stopped JetStream store. The candidate accepts the legacy
callback, sends the report using the environment override and switches to
the UUID path. Restart preserves the UUID and the old path returns 404.
Restoring the original snapshot reverses the route checks and replays the
pending command to the original account. This uses separate, isolated timelines.

The other three protocols use local fixtures. The rehearsal does not exercise
public TLS, a production proxy, hosted service accounts at the messengers,
release registry artifacts or live external delivery. Verify those on the
target installation before reopening ingress.
