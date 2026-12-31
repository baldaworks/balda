# User onboarding reference

For a chat integration upgrade, follow the [migration and rollback
procedure](integrations.md#upgrade-an-existing-installation) before opening
the database with new binaries. Restore SQL, session memory, JetStream and
the original security key together.

## Simple with Docker Compose

Download the [Simple Compose file](https://raw.githubusercontent.com/baldaworks/balda/main/deploy/simple/compose.yaml)
as `compose.yaml` in an empty directory. Keep this file with your backup.
It pins both public images by digest for Linux amd64 and arm64.
For a local build instead, follow [Build Simple from a checkout](../../README.md#build-simple-from-a-checkout).
The repository's root `compose.yaml` is for development.
Use separate volumes for a fresh installation. Do not attach an existing CLI
installation or change the database by switching templates.

In that directory, run the following once in an interactive terminal.

```sh
docker compose up -d --wait && docker compose exec core /usr/local/bin/balda setup-link
```

1. Open the private link in the terminal on the Docker host. Only the browser
   port is published on loopback. Use `localhost:8097` for login and passkeys.
2. Save the generated password for `superuser` in your password manager or
   enter your own. Select **Get started** to sign in. Browsers may not offer
   to save the password automatically. Providers and integrations are optional.
3. For subsequent starts run `docker compose up -d --wait` and open
   [Backoffice](http://localhost:8097). A completed setup cannot be reused.

The link grants administrator setup for ten minutes. Keep the terminal output
and clipboard private. The page removes the token from the address bar. After
a reload, reopen the original link if still valid. To replace it, run
`docker compose exec core /usr/local/bin/balda setup-link` again.

For manual setup, forward the remote host's loopback port 8097 to the same
local port if needed. Open [Setup](http://localhost:8097/setup) and paste the
output of `docker compose exec core /usr/local/bin/balda setup-code`.
Either command invalidates the previous code or link. If the final response
was lost, check the regular login first. For a lost password, follow the
[administrator recovery procedure](backoffice.md) and keep the original volumes.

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

## Advanced with Docker Compose

Download the [Advanced Compose file](https://raw.githubusercontent.com/baldaworks/balda/main/deploy/advanced/compose.yaml)
as `compose.yaml` in an empty directory. Docker pulls Core, Backoffice and
Gateway by digest. PostgreSQL and NATS use their upstream Alpine tags.
No registry login or checkout is required. For a local build, run
`task advanced:local` at the repository root and use `dist/advanced`.
Start with a fresh Compose project and keep its name stable.
Simple and Advanced bind the same browser port. Stop one before running
the other. Switching templates does not migrate an installation.

```sh
docker compose up -d --wait && docker compose exec core /usr/local/bin/balda setup-link
```

Open the link locally within ten minutes. Save the password, then select
**Get started**. The manual code, link replacement and normal login work
as in Simple. No provider, integration or external account is required.

The one-shot initializer provisions random secrets in local volumes.
PostgreSQL creates separate Core and Backoffice roles and databases.
NATS stores JetStream on disk and grants Gateway access to the ingress
and reply subjects. Neither infrastructure service publishes a host port.
Backoffice uses database sessions and its own persistent application key.
Polling, WebSocket connections and outbound delivery run in Core.
An unavailable Gateway interrupts incoming HTTP requests. It does not
move those routes to Core. Keep one polling client per bot.
The browser address is [localhost:8097](http://localhost:8097).
[Gateway](../../gateway/README.md) binds to loopback on port 8098.
Its `/readyz` returns 204 after the administrator is created and the
regular Core consumer starts. The setup listener does not consume events.

For public callbacks, put a TLS proxy in front of port 8098 and set
`BALDA_HTTP_BASE_URL` in the Core service to the corresponding HTTPS origin
before registering integrations. Keep the private API and probes off the
public proxy. Use the same installation volumes on restart.

Stop with `docker compose down` before a cold backup. Copy **all** named
volumes, including PostgreSQL, JetStream, keys, identity, broker configuration
and role credentials, together with the Compose file and image references.
Restore the complete set into a stopped project. Treat backups as secrets.
On a clean host, start the saved Compose file with a copy of all volumes
under the original project name. Check login, the selected provider and
Gateway readiness before resuming traffic. If a rollback is necessary,
pause ingress and writes, reconcile pending deliveries and restore the
previous Compose file with its matching cold copy. Changes after the
snapshot will be lost. A missing PostgreSQL volume or mismatched credentials
requires recovery from backup.

Never use `down -v` for an upgrade or create replacement keys for an existing
database. If a component fails, restore the matching snapshot and images.

## First Telegram reply

Both Compose profiles support this flow without public ingress.

1. In **Providers**, add an enabled provider. For a hosted model, supply its
   API key and choose a model. For an installed and authorized ACP agent,
   select a saved SSH connection. Keep the existing workspace requirements.
   The release Core image does not bundle local agent executables. Saving
   settings does not send a prompt.
2. Confirm the **Default** badge. If needed, open the provider and select
   **Make default**. Follow **Add integration** and choose **Telegram**.
   You can stop after login and resume from **Integrations** at any time.
3. Name the integration, select **Use default** or a particular provider
   and enter the BotFather token. Choose **Polling**, keep direct messages
   and the integration enabled, and turn off groups for a private test.
   Use a bot with no other poller or webhook. **Check connection** verifies
   the bot identity. Save and wait for **Connected**.
4. In **Link my Telegram account**, generate an invitation. Open the bot
   and press **Start**, or send the displayed command in its private chat.
   Treat this single-use command like a password. To replace a lost invitation,
   confirm replacement first. No second user or owner token is required.
5. Select **Check linking status**. Wait for confirmation, then send a short
   message such as “Reply with hello 42” to the bot. Check the actual reply.
   An issued invitation and a successful identity check alone prove neither
   ownership of the chat nor a working model.

If connection fails, correct the bot credentials or delivery settings and
retry. If the bot is connected but cannot answer, check the selected provider,
its credentials and model access. Backoffice remains available. Correct the
settings and retry in Telegram. Start a new conversation to test a different
integration selection. See [provider routing and upgrades](integrations.md#provider-selection).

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

In Simple and Advanced, sign in and open **Providers → Add provider**.
Saving the first enabled provider makes it the default. To switch, open another
enabled provider or pool, select **Make default**, review the two IDs and
confirm. Existing conversations and explicit job targets keep their bindings.
Assigning the default does not test credentials or start the agent.

On upgrade the first regular start imports the effective legacy provider once.
With no previous selection and several enabled candidates, select one manually.
Restore an unavailable selection or choose a replacement in Providers.
Before rolling back, pause writes, take a consistent backup of the database
and encryption keys, copy the current default ID into the old configuration
and restore compatible Core and Backoffice versions together. Keep historical
revisions and session bindings.

An agent provider is optional for base startup. With no default, or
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
