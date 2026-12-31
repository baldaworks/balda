# Chat integrations and upgrades

## Connect a bot

Open **Administration → Integrations** at `/integrations` in the standalone
Backoffice. A running Core can have zero chat connections. The guided CLI
setup still asks for Telegram. To start without it, supply the usual
[host configuration](configuration.md), including a persistent state directory
and `balda.security.key`, bootstrap the first administrator as described in
[Backoffice](backoffice.md#deployment-and-first-administrator), then start Core.
The shared listener belongs to Core. Point Backoffice at its `/api/core/v1`
API, including any configured deployment prefix.

1. Assign a default in **Providers**. Choose **Add integration**, select a transport and give this bot a recognizable
   name. Use a different external bot for each connection.
2. Enter the credentials below. **Check connection** verifies the bot identity.
   It does not prove that a remote service can reach a callback. Save the form,
   then use the URLs shown on the detail page.
3. Wait for **Connected**. During activation the status is **Connecting**.
   If activation fails after saving, the record remains in **Error**. Correct
   the cause and use **Retry** on the same record. **Disabled** stops the
   connection and retains its settings.
4. For your own Telegram account, follow [First Telegram reply](onboarding.md#first-telegram-reply). For another user open **Access**, select a user, find the matching name and ID and generate
   an invitation. Complete it in that bot's DM. Verify one real exchange and,
   where applicable, a mention in a group or thread. A grant on another bot
   does not authorize this one.

## Provider selection

A running installation can have no default provider. Creating a connection
requires one, even for a disabled bot. **Use default** resolves the current
default when a conversation starts. An explicit selection stays pinned to that
provider ID. Changing either setting leaves established conversations intact.
The chat command `/provider` changes only that conversation. A missing explicit
provider stops startup of the new conversation. Restore it or edit the
integration instead of routing messages to another model implicitly.

When upgrading SQLite or PostgreSQL, Balda pins all existing non-deleted
integrations (including disabled bots) to the current default ID once. This
also covers legacy configuration imports. With no default, the field remains
unset. A later change back to **Use default** survives restarts. The Core API
preserves the current selection when an update omits `provider_id`. Send an
empty string to inherit. The literal ID `default` names a specific provider.

## Transport settings

| Transport | Inputs and checks | Gateway path relative to the Core deployment prefix |
| --- | --- | --- |
| Telegram | Bot token. Check uses `getMe`. Polling needs no public callback. Webhook requires an HTTPS public origin and registers automatically. | `/gateway/telegram/{id}` in webhook mode |
| Slack Agent | Bot OAuth token and signing secret. Configure Events and the slash command separately. | `/gateway/slack/{id}/events` and `/gateway/slack/{id}/commands` |
| Mattermost | Server URL, bot user ID, username and access token. Normal messages use the outbound WebSocket. Supply a command token to receive slash commands. | `/gateway/mattermost/{id}/commands` when enabled |
| Zulip | Server URL, bot email, REST API key and outgoing webhook token. | `/gateway/zulip/{id}` |

Use the exact URL from Backoffice. `{id}` is the immutable connection UUID.
Preserve request bodies, headers and paths through the proxy. URLs identify
the receiver. Each provider still authenticates requests. Generic user
webhooks retain their existing `/webhooks/<name>` URLs and management flow.

Telegram direct messages and groups are independent, initially on. Both may
be off without losing the connection. Topics stay within their parent chat's
policy. Switching to polling removes a recognized webhook without dropping
pending updates. If another installation owns the current webhook, resolve
that conflict before retrying. For Slack, excluding private channels uses
[conversations.info](https://docs.slack.dev/reference/methods/conversations.info/).
Grant `channels:read` for public channels and `groups:read` where private
channel metadata is needed. If the channel cannot be classified, delivery of
that inbound event is deferred.

## Addressing and changes

- Filter the inventory by name, transport and state. The name may change.
  Compare IDs when names are similar. Editing with a blank credential keeps
  its current value. Changing the external bot requires a separate connection.
- For a public locator such as `telegram:9001:0`, choose the integration in
  **Aliases** or **Schedules**. API clients should send `integration_id`.
  Ambiguous unqualified destinations receive HTTP 422. For an alias, put
  just its name in **Report to**. To use a specific connection from a generic
  webhook, select a managed alias.
- An accepted run keeps its recipient. Retargeting affects future admissions.
  A disabled or deleted bot never silently hands work to a sibling. Before
  deletion, inspect pending work and retarget dependent aliases and schedules.
  Prefer disabling when a connection might be needed again. Recreating it
  creates a new ID. Historical chat links and their recorded ownership remain.

## Upgrade an existing installation

1. Record the exact Core and Backoffice versions, deployment prefix, proxy
   rules and every provider-side callback URL or polling mode. Secure the
   current config, selected profile, environment overrides and original
   security key. Resolve any incomplete transport credentials, including
   disabled configurations. Keep a protected copy for rollback.
2. Pause ingress and writers. Stop the old Core and its workers. Take a
   consistent recovery point across the [state database](database.md),
   complete state directory, [session memory](session-memory.md) including
   Badger and indexes, workspaces and the JetStream message store **with
   durable consumers and acknowledgements**. Include external locations
   even when the default paths are empty. For SQLite use a stopped copy
   including sidecars or a consistent SQLite backup. For PostgreSQL retain
   schema, data, sequences and Goose history. Include embedded NATS under
   the state directory or snapshot the external service at the same cut.
   Test restoration in isolation before admitting traffic.
3. Deploy compatible Core and Backoffice versions. Keep the previous
   effective YAML and `BALDA_*` inputs available on first Core start.
   Validation alone does not import. Opening the state provider applies
   forward schema migrations. The one-time import reads effective settings,
   encrypts credentials with the existing key and records origin mappings
   and a completion marker transactionally. It makes **no provider calls**
   and leaves read-only files untouched. Identity verification happens on
   activation. Disabled connections stay disabled.
   Before the original identity has been confirmed, an explicit check or save
   for that transport and server also verifies the imported credentials.
   If those are unavailable, restore access to the original account before
   rotating credentials or adding a bot in the same scope.
4. If import stops, check the key, transport fields and unique origin for
   historical records. Correct the inputs and restart with writers stopped.
   Never delete the marker or guess which new bot owns an old conversation.
   After success, transport settings from files and environment are ignored
   with a warning, including after a UI edit or deletion. Remove obsolete
   transport secrets from active configuration after verifying the migration.
   Keep the key and infrastructure settings.
5. Verify the inventory, access grants, archived conversations, polling
   progress, aliases and scheduled destinations. Test with isolated accounts.
   Legacy callbacks reach only their imported origin. For each URL, the first
   authenticated successful POST to its UUID route retires that legacy route
   durably. Slack Events and Commands switch independently. Telegram webhook
   activation can register its new URL automatically. Update other provider
   settings individually. Confirm the UUID still works after restart.
6. Resume traffic only after checking attribution and queue health. Watch
   outstanding reports and confirm each reaches the intended bot once.

## Roll back

Stop admission and all new processes. Preserve the failed state separately.
Reconcile work accepted since the snapshot and external messages already sent.
Restoration rewinds acknowledgements and cannot undo provider-side effects.
Restore **the whole recovery point**, old binaries, config, credentials, key
and callback registrations together. Do not run old binaries on upgraded SQL
or combine old SQL with current JetStream or Badger files. Start one old
instance, check the former callback or polling receiver, user access and a
queued delivery to the original account. Reopen ingress only after these
checks pass. If attribution or state is uncertain, keep the rollout stopped.

See the [rehearsal and verification matrix](transport-verification.md) for
the isolated test procedure and its limits.
