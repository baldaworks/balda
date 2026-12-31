# Balda Backoffice

Balda Backoffice is a standalone Laravel Go application with Inertia, React and the AdminLTE theme. It uses the typed Balda Core client for sign-in, session refresh, sign-out, the schedule inventory and schedule details. Core applies the state filter, sort order and pagination. Browser sessions carry the signed-in user's permissions. API integrations and automated browser checks can use named administrator service accounts issued by Core.

## Provider setup

In **Administration → Providers**, choose **Add provider**, then select a type.
Choose a preset and a unique provider ID. ACP Registry needs a registry ID.

For an ACP agent, choose a target in **Run on**. The **Command** field fills in
automatically when you select a preset and updates when you switch hosts. Local means the Balda Core process
or its container. SSH runs the selected command as the remote login user.

- Keep the preset command or open **Launch settings**. For presets using
  npx, **Use installed binary** bypasses npx. Leave **Binary path** blank
  to use PATH, or specify the absolute path to the preset executable.
  Core supplies the ACP arguments. Only the selected host's path is saved.
- For a different agent, the operator can list trusted absolute paths
  in `BALDA_ACP_CUSTOM_BINARIES` on Core, separated by the OS path list
  separator. **Custom ACP** then offers these executables. Removing a path
  prevents future launches that reference it.

Install and sign in on the chosen host first. Select **Connect** to read
the agent's current settings without sending a message. This starts a
temporary session. The agent may retain its own record of that session.

- Choose a model and reasoning level if the agent offers them. Open **More
  agent settings** for other controls. Unsupported controls are read-only.
- **Agent default** inherits the current value. Choosing **Off** explicitly
  pins false. A choice named **Default** supplied by the agent is also an
  explicit selection. Choose **Use agent default** to remove a selection.
- Changing the model can change other choices. Resolve any conflicts before
  saving. If the connection expires, reconnect and review the available values.
- Choose **Use defaults** to create a provider offline. When editing, connect
  to review saved choices. Saving other settings without connecting preserves
  existing choices. Reconnect after changing the host or binary to
  review the new agent's options. Save advanced arguments before connecting.

Select **Check configuration**, review the choices and select **Save provider**.
Existing chats retain their pinned provider revision. Use `/model` to change
the model for a chat. If a new chat cannot apply a required setting, reconnect
in the provider editor and choose an available value or reset it.

For OpenAI, DeepSeek and Google AI Studio, enter an API key and click **Load
models**. Core queries the provider with this key without saving it. OpenAI
uses the configured `OPENAI_BASE_URL` when present. Catalog access does not
prove that a model supports chat. For offline setup or a private deployment,
choose **Enter model ID manually**. OpenAI and DeepSeek require a key to save.

**Check configuration** validates the draft. Only **Connect** or **Load models** contacts the provider during setup.

To group existing providers, open **Providers → Pools → Add pool**. Enter a
unique pool ID, choose an enabled provider and click **Add member**. SSH
providers cannot join a pool. Use the arrows to change the order, then click
**Save pool**. Open a pool from the Pools tab to update its members.

After saving, expand **Advanced settings** for driver options, arguments, MCP servers, and
system instructions. Collapsing this section keeps its values. Editing opens
the settings directly. Configuration-owned entries are read-only. Stored keys
and environment values never appear in the editor. Select replacement only
when rotating a key or supplying the full new environment. After an error,
re-enter any replacement secret. If another editor saved first, reopen the
provider and review the current settings.

## Run an ACP agent over SSH

Make the displayed command available and sign in on the remote host first.
Codex, Claude Code, Antigravity and ACP Registry use npx by default.
The first launch may fetch the package on the SSH host. To avoid npx,
select **Launch settings → Use installed binary**.
Use a dedicated account and confirm the SHA256 host key fingerprint with its
administrator independently. In **Administration → SSH connections**, enter
the endpoint, username, fingerprint and an unencrypted private key. Save,
then choose **Check saved login**. This checks authentication only. A mismatch
requires verifying the host again. For a new endpoint create a new connection.

In **Providers**, choose any ACP preset, enter a provider ID and select
the saved connection under **Run on**. Check the remote **Command**.
For ACP Registry, select an agent from the official catalog or enter
`name/agent` for a registry configured on the execution host. The browser
loads public suggestions without cookies or a referrer. Private IDs stay
in the form and manual entry also works when the catalog is unavailable.
For Custom ACP,
install the approved executable at the selected absolute path.
Multiple providers can share one
connection. Rename it or replace its key in one place. Leave the key blank
to keep it. Release provider references and active sessions before deletion.

Use `/model` in chat. The remote process starts in the login directory with
the SSH user's permissions. Use a chat without a local Git workspace.
Balda does not forward local MCP tools, credentials or files. Check Core's
[configuration guide](https://github.com/baldaworks/balda/blob/main/docs/reference/configuration.md#remote-acp-providers)
for incompatible tool policies. After a disconnect inspect the last result
before submitting another turn.

### Local SSH browser check

Follow the [integration browser setup](#integration-browser-suite). With
the disposable Core and preview running, execute the following command.

```sh
BACKOFFICE_QA_URL=http://localhost:8097 task worktree:run PROJECT=balda WORK=your-worktree TARGET=backoffice:browser:ssh
```

This writes disposable records on the QA host and checks both a closed port and
a temporary loopback SSH server. The server accepts only the generated public
key and rejects all channels. It does not sign in to an external host or submit agent prompts.

## Providers for schedules and webhooks

In **Operations → Schedules** or **Webhooks**, choose a **Provider** when
creating or editing a managed job. **Automatic** keeps the existing default
behavior. **Report to** controls where results go. A provider that becomes
unavailable remains visible in the editor. Select a replacement or choose
**Automatic**. A run with an unavailable explicit provider fails.

When **Keep session across runs** is enabled, saving a different provider
requires confirmation. Cancel to keep the current session or confirm to
start the next run with a clean context. Accepted work finishes with its
previous selection. Earlier results remain in history. Editing only the
schedule or instruction preserves the context. A webhook retry keeps the
original selection even after an edit or restart.

Upgrade Core and all workers to the matching revision before deploying this
UI. Older clients that omit the selection preserve existing assignments.
To roll back, revert Backoffice first and drain accepted work before
downgrading Core. Keep the additive database migrations in place.

## Run locally

From the Baldaworks workspace, build and run the application with a reachable Core instance.

```sh
task worktree:run PROJECT=balda WORK=mf-backoffice-mvp TARGET=backoffice:build
BALDA_CORE_URL=http://127.0.0.1:8095/api/core/v1 task worktree:run PROJECT=balda WORK=mf-backoffice-mvp TARGET=backoffice:preview
```

Open [the local inventory](http://127.0.0.1:8097/schedules). Building requires Go 1.27 and a Node version supported by package.json. The application stores Core credentials in the server-side Laravel session.

## Browser session storage

The Backoffice database is independent from the Core state database. Never point
`DATABASE_URL` at Core. Keep the same `APP_KEY` across deployments. The database
driver encrypts session payloads, including Core tokens, using that key. Session
expiry, token rotation and explicit sign-out still apply.

- Simple deployments use `SESSION_DRIVER=database`, `SESSION_ENCRYPT=true` and
  `DATABASE_URL=sqlite:///app/storage/backoffice.sqlite`. Mount a persistent
  writable volume at `/app/storage` for UID/GID 65532. Local preview uses
  `storage/backoffice.sqlite` and migrates it before serving.
- Advanced deployments use the same session settings with a PostgreSQL URL in
  `DATABASE_URL`. The [Advanced Compose bundle](../docs/reference/onboarding.md#advanced-with-docker-compose)
  provisions a dedicated Backoffice database and role. For a custom deployment
  supply the connection through a secret and grant migration rights on that
  database only.

For a local build, run `task simple:local` in the repository root and switch
to `dist/simple`. For the prebuilt pair, download [compose.yaml](../deploy/simple/compose.yaml)
into its own directory. Core is public. The Backoffice image currently
requires a Docker login to `ghcr.io` with read access to the
`baldaworks/backoffice` package. In that directory, run

```sh
docker compose up -d --wait && docker compose exec core /usr/local/bin/balda setup-link
```

Keep the one-time link private. Open it on the Docker host, save the generated
password for `superuser` and select **Get started**. See the
[Simple installation guide](../docs/reference/onboarding.md#simple-with-docker-compose)
for manual setup and recovery.

For a fresh Simple installation, use `/usr/local/bin/backoffice-simple` as
the image entrypoint with a dedicated volume at `/app/storage`. It creates
`simple/app.key` and `simple/backoffice.sqlite` together, runs pending migrations
on restart and serves the UI on port 8097. Keep both files private and back
them up together. Restore the pair if either file is missing. Keep the normal
entrypoint for deployments with an externally managed key and database.

For those deployments run the compiled image with arguments `migrate --force` before starting the
server. The MF chart runs that step in an init container. Use one active
Backoffice process because refresh locking is local to each process. Moving
from memory to a database requires signing in once. Changing the key or
switching databases without transferring sessions also ends existing logins.

The default Go test suite checks session restoration, token refresh and logout
with SQLite. To repeat it against a disposable PostgreSQL instance, run

```sh
task worktree:run PROJECT=balda WORK=your-worktree TARGET=backoffice:test:postgres-sessions
```

## Sign in with a passkey

An administrator can register a discoverable passkey under **Account → Two-factor
authentication**. Set Core's `balda.http.base_url` to the exact HTTPS origin of
the Backoffice, including the port if needed. A local browser may use
`http://localhost:8097`. An IP address cannot be used to register a passkey.

On **Sign in**, leave both fields empty and choose **Sign in with passkey**.
Confirm on the device. Cancel or retry without entering credentials. If an
older key is available only after entering a username and password, sign in
that way and choose **Replace passkey** in Account. Replacing a key signs out
other sessions. A temporary password still requires a password change.

Laravel limits passkey starts to 15 per minute per client. Core also limits
start and finish requests by the connection peer. A throttled client can retry
in a minute. The single-use handle stays in the server-side session.

### Local passkey browser check

Use only the disposable Core fixture. This check registers, replaces and
disables a test account's key. It uses a Chromium virtual authenticator at
1280 and 390 px. Follow the [integration browser setup](#integration-browser-suite)
for the build, synthetic password and printed `BALDA_CORE_URL`. Use the
following commands in three terminals and stop both servers after the check.

```sh
BACKOFFICE_QA_URL=http://localhost:8097 task worktree:run PROJECT=balda WORK=your-worktree TARGET=qa:integration-browser
APP_URL=http://localhost:8097 task worktree:run PROJECT=balda WORK=your-worktree TARGET=backoffice:preview
BACKOFFICE_QA_URL=http://localhost:8097 task worktree:run PROJECT=balda WORK=your-worktree TARGET=backoffice:browser:passkey
```

### Local provider and job browser check

Use the same disposable Core and preview as the passkey check. Run the
suites sequentially. The job check creates and reopens an OpenCode provider,
a retained schedule and a webhook at both widths. It checks cancellation,
confirmation and explicit reset with the fixture providers `alpha` and `beta`.
It does not invoke external providers or messengers.

```sh
BACKOFFICE_QA_URL=http://localhost:8097 task worktree:run PROJECT=balda WORK=your-worktree TARGET=backoffice:browser:job-providers
```

## Redis cache

Set `CACHE_STORE=redis` and supply `REDIS_URL` without a database suffix.
Laravel uses Redis database 1 for cache values and database 0 for locks.
Use a dedicated cache database. Sessions stay encrypted in SQL and queues
remain synchronous. The local default is the in-process memory cache.

Run `task worktree:run PROJECT=balda WORK=your-worktree TARGET=backoffice:test:redis`
to test cache writes and reads across application instances with a disposable Redis.

## Run regression tests

Backoffice CI runs on pull requests targeting `main` and pushes to `main`.
It checks Go formatting, vet, Laravel route registration and race detection,
then verifies session persistence and cache isolation in disposable PostgreSQL
and Redis containers. The browser step checks TypeScript and builds the
production assets and Go binary. No deployed Core or credentials are required.

Plain `go test ./...` selects unit tests only. The integration suite uses
a loopback Core fixture and a private SQLite file. The e2e suite runs
Chromium on desktop and mobile with both session and service account access.
`test:all` runs those three suites. The two Docker checks below are separate.

To reproduce CI from the Baldaworks workspace, use your Balda worktree name.

```sh
task worktree:run PROJECT=balda WORK=your-worktree TARGET=backoffice:laravel:check
task worktree:run PROJECT=balda WORK=your-worktree TARGET=backoffice:test
task worktree:run PROJECT=balda WORK=your-worktree TARGET=backoffice:test:integration
task worktree:run PROJECT=balda WORK=your-worktree TARGET=backoffice:test:postgres-sessions
task worktree:run PROJECT=balda WORK=your-worktree TARGET=backoffice:test:redis
task worktree:run PROJECT=balda WORK=your-worktree TARGET=backoffice:test:e2e
```

The browser task (`browser:test` aliases `test:e2e`) builds the application
and installs the Chromium headless shell. Each case gets its own Laravel
instance, synthetic Core and temporary data. Desktop exercises driver rules
and job error states. Both session widths check layout, forms and confirmations.
Mobile uses reduced motion and checks the navigation drawer. The mobile bearer
case checks account controls, an authenticated schedule change and its redirect.

When only browser tests change, reuse the existing build and Chromium.
Rerun `test:e2e` after changing frontend assets or dependencies.

```sh
task worktree:run PROJECT=balda WORK=your-worktree TARGET=backoffice:browser:run
RUN='^TestBackofficeListBrowser$/^mobile$' task worktree:run PROJECT=balda WORK=your-worktree TARGET=backoffice:browser:run
```

## Integration browser suite

Use one Balda worktree for both processes.
This suite writes and deletes integrations. Point it at the disposable
loopback fixture only. Its Core API, database and authorization are real.
The four messenger adapters are synthetic and never call a provider.

Run the Core fixture and keep it open. Copy its printed API URL into
`BALDA_CORE_URL` in the terminal running the preview.

```sh
task worktree:run PROJECT=balda WORK=your-worktree TARGET=qa:integration-browser
```

Build and start the preview with the fixture URL exported.

```sh
task worktree:run PROJECT=balda WORK=your-worktree TARGET=backoffice:browser:test
task worktree:run PROJECT=balda WORK=your-worktree TARGET=backoffice:preview
```

In a third terminal set `BACKOFFICE_QA_PASSWORD` to the synthetic
`validPassword` from Core's `internal/apps/backoffice/password_fixture_test.go`.
Run the wizard suite and then stop both servers.

```sh
BACKOFFICE_QA_URL=http://127.0.0.1:8097 task worktree:run PROJECT=balda WORK=your-worktree TARGET=backoffice:browser:integrations
```

The suite checks all four forms, saved registration errors and retry, mode
changes, independent switches, paging after deletion, and secret handling.
It also creates two Telegram destinations, schedules a report, retargets the
alias after admission, disables and re-enables one connection, checks the
invitation cards, and reopens a historical chat by its original URL.
Set `BACKOFFICE_QA_SHOTS=1` to capture the synthetic states under `/tmp`.

## Use the mf installation

Open [Balda Backoffice](https://balda.metalagman.dev/). Sign in with your Core account and its passkey when prompted. Backoffice uses the internal Core Service. External integrations use an administrator bearer credential with the [public Core API](https://balda.metalagman.dev/api/core/v1/schedules).

For headless browser checks, send the same `Authorization: Bearer …` header on
Backoffice page requests. Scope it to the UI origin and routes, excluding
Core, Gateway and inbound webhooks. Include Inertia requests. Recheck redirect
destinations before adding the header again. The usual
Backoffice CSRF cookie and request header still apply to forms. Core checks the
token on each protected request, so revoking the service account ends access.
Personal password, passkey and browser-session operations use a human account.
