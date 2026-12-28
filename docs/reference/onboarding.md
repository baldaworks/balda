# User onboarding reference

For a chat integration upgrade, follow the [migration and rollback
procedure](integrations.md#upgrade-an-existing-installation) before opening
the database with new binaries. Restore SQL, session memory, JetStream and
the original security key together.

## Simple with Docker Compose

Start in an empty directory with the packaged `compose.yaml` for your image
pair. The repository's root `compose.yaml` is for development. The source
template `compose.simple.yaml` needs image references before distribution.
Use separate volumes for a fresh installation. Do not attach an existing CLI
installation or change the database by switching templates.

1. Run `docker compose up -d` and open [Backoffice](http://localhost:8097).
   Only the browser port is published, on the Docker host's loopback interface.
   Use the hostname `localhost` for the browser origin and passkeys.
2. In an interactive terminal in the same directory, run
   `docker compose exec core /usr/local/bin/balda setup-code`. Paste the
   single-use code into the form. It expires after ten minutes. Issuing a
   replacement invalidates the previous code. Keep the code private.
3. Choose and confirm a password for `superuser`. Once the administrator
   exists, use the normal login even if the browser lost the last response.
   You can stop here. Provider setup and integrations are optional.

Simple supports Telegram polling and Mattermost WebSocket. It runs without
a separate Gateway, public callbacks, slash commands or inbound webhooks.
Use `docker compose ps` to check startup and `docker compose logs --tail 50`
for diagnostics. Never publish logs containing credentials.

Use `docker compose down` to stop. Keep the same project name and all three
volumes. The Core volume contains SQLite, its key and embedded JetStream.
Backoffice stores its own encrypted sessions and application key. The identity
volume pairs these installations. If a volume or key is missing, stop and
restore the matching backup. Do not generate replacement keys.

Before upgrading, stop both containers and back up all three volumes together
and the matching Compose file. For rollback, restore the snapshot with its
original images. This discards writes made since the backup. Removing volumes
with `down -v` permanently deletes installation state.

## CLI onboarding

The primary onboarding path runs Balda as a single app with its built-in
command/event runtime and local SQLite state. The runtime is bundled inside the
Balda process by default, so first-time setup does not require operating an
external queue service.

SQLite remains product/read-model state (owner/collaborator, session metadata,
task views, memory state, scheduler metadata, delivery outbox), not a command
queue.

To install with npm:

```bash
npm install -g -y @baldaworks/balda
balda init
balda start
```

For repo-local development, run:

```bash
task dev
```

To exercise fake ingress scenarios (Telegram/webhook/scheduler paths), run:

```bash
task scenarios
```

To inspect the runtime streams and consumers, run:

```bash
task runtime-state
```

To replay projection events through the deterministic projector replay suite,
run:

```bash
task projection-replay
```

`balda init` requires a Telegram bot token, detects supported provider CLIs
(`codex`, `opencode`, `copilot`, `gemini`, `claude`), writes
`.config/balda/config.yaml`, initializes `.config/balda/state.db`, and prints
both an owner auth command and Telegram auth link, plus the generated
Backoffice administrator password. Its username is `superuser`; save the password securely. The default token storage is
CWD `.env` as `BALDA_TELEGRAM_TOKEN`.

On an existing installation, stop Balda, back up the selected database, and
deploy the new binary. Goose automatically converts owner/collaborator records
when the state provider opens. Conversion preserves roles and bot bindings;
a following SQL migration sets the primary administrator's (`superuser`) initial
browser password to `superusersuperuser`, requiring replacement at first login.
Restart directly without manual bootstrap. Existing usable passwords remain
unchanged. Run `balda backoffice reset-password` to generate and print a new
administrator password once and revoke that user's browser sessions. Optional
non-terminal stdin can provide an operator-chosen password.
`balda start` applies embedded schema and data migrations and refuses bot ingress
or Backoffice HTTP until canonical users and administrator credentials are ready.

An agent provider is optional for base startup. With no `balda.provider`, or
while a selected Backoffice-managed provider is disabled or unusable, Balda
still starts Backoffice and configured integrations so the administrator can
manage accounts, bindings, and providers. The first chat turn, GoalKeeper run,
or other agent-backed operation resolves the provider lazily. If none is
available, that operation receives a bounded unavailable response and creates
no partial agent session or job.

Owner onboarding is completed in a direct message with the bot by opening the
printed auth link or sending:

```text
/start owner=<owner_token>
```

For Backoffice-managed account binding, Telegram accepts a generated
`bind_<opaque_token>` invitation through `/start`, a bot deep link or an exact
direct message. The verified sender is attached to the invitation's selected
existing user, preserving its role and primary status; no owner bootstrap token
is required. A token is scoped to the configured bot, expires after 24 hours and
is consumed atomically with the binding and audit. Replace or cancel a pending
invitation in Backoffice instead of reusing a lost or already consumed token.

On every successful process start, Balda sends `Boss, I'm online and ready to
work.` once to each confirmed direct-message binding of the active `superuser`
across enabled Telegram, Zulip, Slack, and Mattermost integrations. Delivery is
best-effort per integration: one failed DM does not block the others or fail
startup. The notification does not create or restore an agent session and does
not require an agent provider. A binding completed after startup is eligible on
the next start; Balda does not replay the earlier notification.

After owner auth, users can send normal direct messages to the bot's main DM
session or create a named topic session:

```text
/topic <name>
```

The supported Docker Compose onboarding path uses the shipped root
`Dockerfile` and `compose.yaml`:

```bash
docker compose build balda
docker compose run --rm balda init
docker compose up -d balda
```

The Compose service bind-mounts the current directory as `/workspace`, so the
container uses the same `.env`, `.config/balda/config.yaml`,
`.config/balda/state.db`, and `.git` as host execution.
