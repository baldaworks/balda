# Balda command reference

This is the authoritative reference for Balda's current chat command surface.
Recurring work is configured through `balda.scheduler.jobs`; it is not a chat
command.

## Invocation and access

Telegram and Zulip use one slash command per action, such as `/locator`.
Slack registers one workspace slash command, `/balda`, and the first word of
its text selects the Balda command. The current Slack command surface contains
`/balda locator`, `/balda status`, `/balda model`, `/balda reset`, `/balda new`,
and `/balda skill`; `/balda` with no command or any other subcommand returns the
enabled-command usage.

`owner` means the account bootstrapped with the deployment owner token.
`collaborator` means an account connected through an owner-created invite.
Slack's locator command accepts a signed request from a workspace member and
does not use Telegram or Zulip owner records.

Mattermost accepts ordinary messages in direct messages and in channel threads
where the bot was mentioned. Public and private channel messages require an
explicit `@mention`; slash commands use the separately authenticated HTTP
receiver and do not require a mention. Mattermost bots cannot emit typing
indicators, so progress is delivered as plan updates only.

Mattermost does not publish slash commands as posts, so they arrive over HTTP
instead of the websocket event stream. Slash commands therefore need the
`balda.mattermost.commands_*` receiver to be enabled and a Mattermost slash
command whose Request URL points at it; see [Mattermost integration](mattermost.md).
A slash command may also be configured as a single root command (`/balda
locator`) instead of one command per action (`/locator`); both shapes are accepted.

| Command | Telegram | Zulip | Mattermost | Slack | Access | Context |
|---|---:|---:|---:|---:|---|---|
| `/start ...` | yes | yes | yes | no | onboarding | direct message |
| `/help` | yes | no | no | no | anyone | current chat |
| `/topic <name>` | yes | yes | yes | no | owner, collaborator | direct message or Zulip stream |
| `/goalkeeper ...` | yes | yes | yes | no | owner, collaborator | current session |
| `/auto [on\|off]` | yes | yes | yes | no | owner, collaborator | current session |
| `/usage` | yes | yes | yes | no | owner, collaborator | current session |
| `/reset` | yes | yes | yes | `/balda reset` | owner, collaborator; signed Slack workspace member | current session |
| `/new` | yes | yes | yes | `/balda new` | owner, collaborator; signed Slack workspace member | current session |
| `/skill <skill> [prompt...]` | yes | yes | yes | `/balda skill <skill> [prompt...]` | owner, collaborator; signed Slack workspace member | current session |
| `/locator` | yes | yes | yes | no | owner, collaborator | current session |
| `/balda locator` | no | no | no | yes | workspace member | current conversation |
| `/status` | yes | yes | yes | no | owner, collaborator | current session |
| `/balda status` | no | no | no | yes | workspace member | current conversation |
| `/model [model-id]` | yes | yes | yes | no | owner, collaborator | current session |
| `/balda model [model-id]` | no | no | no | yes | workspace member | current conversation |
| `/provider [provider-id]` | yes | yes | yes | no | owner, collaborator | current session |
| `/balda provider [provider-id]` | no | no | no | yes | workspace member | current conversation |
| `/close` | yes | yes | yes | no | owner, collaborator | direct message |
| `/cancel` | yes | yes | yes | no | owner, collaborator | current session |
| `/user ...` | yes | yes | yes | no | owner | direct message recommended |
| `/plugin ...` | yes | no | no | no | owner | current chat |

Arguments shown in angle brackets are required. Arguments in square brackets
are optional. Commands that accept no arguments return a usage response when
extra text is supplied.

## Onboarding and help

### `/start owner=<owner_token>`

Registers the first owner and bootstraps the owner's direct-message session.
It is valid only in a direct message. A bad or already-consumed token does not
change ownership. Telegram deep links may encode the same argument as
`owner_<owner_token>`.

### `/start invite=<invite_token>`

Consumes an active collaborator invitation and connects the current transport
account to the owner. It is valid only in a direct message. Telegram deep links
may use `invite_<invite_token>`. Invalid, expired, and already-consumed tokens
do not grant access.

### `/start <balda_token>`

Connects the current Telegram or Zulip account to an existing owner with a
generated channel token. It is valid only in a direct message. This does not
replace the owner or create a second owner.

### `/help`

Shows the commands available to the current Telegram user. The owner view also
includes administration and plugin commands. `/help` does not create, restore,
reset, or cancel a session.

## Sessions and automation

### `/topic <name>`

Creates a new session labeled `<name>` with the configured Balda provider.
On Telegram it creates a topic from a direct-message context. On Zulip it
creates or selects the named topic in the current stream; Zulip rejects this
command in a direct message. The name is a session label, not a provider name.
An empty name returns `Usage: /topic <name>`.

### `/goalkeeper <objective>`

Starts durable goal work from the current session context. GoalKeeper uses its
own worker/validator state and, when workspace mode is enabled, an isolated
workspace. It emits started, validation, and final updates. A second active run
for the same session is rejected. The command does not reset ordinary session
history. See [Goal workflow](goal-workflow.md) for execution and export rules.

### `/goalkeeper clear`

Stops active GoalKeeper work for the current session. It does not cancel the
ordinary conversational turn queue and does not affect goal runs in other
sessions. Only the exact single argument `clear` is control syntax; for
example, `clear old deployment` is treated as a new objective.

### `/auto`, `/auto on`, `/auto off`

Reads, enables, or disables automatic continuation for the current session.
The state is session-scoped. Unsupported arguments return the three valid
forms. Toggling auto mode does not reset history or start GoalKeeper.

### `/usage`

Shows the most recently recorded provider usage for the current session. If no
snapshot exists, Balda says so. It does not query a provider or start a turn.

### `/reset` and `/new`

These aliases queue one fresh-lifetime boundary behind active and already queued
session work. On success Balda keeps the stable session and locator, retains the workspace, and
publishes a new empty local conversation/archive identity. When that FIFO boundary
runs, it selects the current eligible catalog of MCP, skills, commands and enabled
plugin contributions for the same workspace. Balda selects the active provider graph with its model and reasoning
settings and clears any previous manual model selection. The operation
freezes its selected runtime and catalog for retry/restart, and terminal replay returns the
existing result without selecting again. The prior local
context is no longer addressable through that session. The active model is
unknown until a later provider attachment or execution supplies valid evidence.
The structured receipt still includes committed provider, configured or requested
model, reasoning, and public MCP names. Configured and requested models are labeled
as such and are not active-runtime evidence.

Both commands are bare: selectors and every other argument are rejected. A
successful result uses the transport-owned structured session notice for the
newly published lifetime, including its exact public runtime receipt. Conflict,
unavailable, interrupted, and recovery-required results remain bounded plain
responses. A successful result proves durable local logical isolation; it does not promise
that the provider is currently available and does not physically delete remote
provider history. Provider-native state is created lazily if a later turn needs
it. Conflict and definitive unavailability leave the existing lifetime
unchanged. An interrupted response means the outcome is unconfirmed; check
`/status` before retrying. Recovery-required results fail closed. None of these
responses expose internal runtime identifiers.

### `/skill <skill> [prompt...]`

Runs an installed skill as one ordinary turn in the current session. Telegram
and Zulip use `/skill`; Slack uses `/balda skill`. The first whitespace-delimited
argument is the selector and the trimmed remainder is the optional turn prompt,
so both `/skill review` and `/skill review inspect this package` are valid.
Admitted callers in the same topic share its existing session, conversation
history, and pinned capabilities; changing the caller does not start a session.

Standalone skills are discovered from direct children of the runtime account's
`$HOME/.agents/skills`, `$CODEX_HOME/skills` (defaulting to
`$HOME/.codex/skills`), `<state_dir>/skills`, and the current workspace's
`.agents/skills`. Enabled plugins contribute their packaged skills. These are
separate sources: an unqualified name present in more than one source is
ambiguous rather than ordered by precedence.

An unqualified selector such as `review` must identify exactly one skill in the
session's immutable capability snapshot. If more than one source contributes
that name, Balda reports ambiguity instead of choosing by load order. A
qualified selector such as `prism:story` addresses exactly the `story` skill
from the `prism` plugin and never falls back to another source. Empty plugin or
skill names and selectors with multiple colons are rejected.

The selected skill revision is pinned before the turn is published, but its
body and resources stay lazy until the session turn executes. Skill content is
user-level context: it cannot override Balda system policy, permissions, or
approval boundaries. Installing, upgrading, enabling, disabling, or removing a
skill does not alter a live session snapshot. Explicit `/reset` or `/new` starts
a new local lifetime with current eligible skills and other catalog contributions
selected at its FIFO boundary, while retaining provider/model/workspace identity.

### `/close`

Resets the current direct-message session. When the direct-message transport
supports a topic session, it closes that topic after resetting its history.
It does not export workspace changes. Stream or public-chat invocation is
rejected, and arguments are not accepted.

### `/cancel`

Requests cancellation of the current conversational turn and drops queued
turns for the current session. It does not reset history and does not stop an
active GoalKeeper run. It accepts no arguments.

## Locator

### `/locator` and `/balda locator`

Returns the current transport and the canonical public locator in
`<channel_type>:<address_key>` form, followed by paste-ready scheduler/webhook
configuration. Telegram and Zulip require owner or collaborator access. Slack
uses the conversation identified by the signed slash-command payload; Slack
slash commands have no thread timestamp, so the result is conversation-scoped.

The public value is derived from the CommandActor's transport-neutral
`deliverycmd.Locator`. `actorlayer.ActorAddress`
is internal envelope-routing metadata and is never used as the displayed
public locator.

Slack renders `/balda locator` as `mrkdwn`:

````text
📍 *Balda Locator* • *Transport:* `slackagent` • *Locator:* `slackagent:c:T0123456789:C0123456789`

*Scheduler / webhook configuration*
```
target: locator
key: slackagent:c:T0123456789:C0123456789
```
````

The two configuration lines can be pasted directly into a scheduler job or
webhook route envelope. Telegram selects `rich_markdown`; Zulip selects
`markdown`; both render the same semantic fields with their transport-owned
Markdown syntax.

Successful locator rendering is deterministic and does not create or restore
an agent turn, change session history, or update session status. Invalid
arguments return `Usage: /locator` or `Usage: /balda locator`. If the structured
renderer is absent or fails, Balda sends no partial or plain fallback locator
response. Operators should use the checks in
[Balda operations](reference/topic-sessions.md#locator-response-delivery).

## Status

### `/status` and `/balda status`

Returns a structured operational snapshot led by the conversation state:
working, waiting for a response, no active conversation turn, or temporarily
unavailable. Active turns include elapsed time, last activity, start time,
queued-turn count, and up to 240 Unicode characters of the in-memory request.
Completed turns include their outcome and duration. Request text is never
persisted and is therefore absent after a restart.

Provider diagnostics distinguish the durable requested preference from an
already-valid active observation. No preference is shown as
`none (no explicit preference)`; absent attachment evidence is shown as
`unknown (not attached)`. A hosted active value means the model Balda locally executed,
not a provider-reported actual model.

Each transport renders the same `balda.status.response.v3` contract with its
own Markdown rules; the v1 and v2 renderer registrations remain available for
compatibility. The command does not create or restore a runtime, start a turn,
or modify question, permission, or auto-mode state. If the transport renderer
is absent or fails, Balda fails closed and sends no plain-text status fallback.

## Provider

### `/provider [provider-id]` and `/balda provider [provider-id]`

With no argument, reads committed persisted provider/model metadata without
constructing a runtime (including on cold sessions after restart). With a single
positional `<provider-id>`, queues a transport-neutral provider switch through
the session's existing FIFO using the target provider's configured default model
(clearing any prior manual model override). Balda first attempts capability-gated
context fast-forward in the current archive epoch (`context_preserved`); only on
a definitive unsupported result does it automatically fall back to a fresh empty
archive epoch while preserving the predecessor capability snapshot, explicitly
reporting that conversation context was reset (`context_reset`).

SSH ACP targets declare context transfer unsupported locally. Switching an
ordinary chat to such a target opens a fresh epoch and reports the reset.
A timeout, cancellation or ambiguous transfer never authorizes a reset.
Project chats cannot move to SSH, even if both hosts use the same directory
name. A saved worktree branch still protects the chat when workspace mode
is disabled. The switch never copies files or mounts a remote directory.

## Model

### `/model [model-id]` and `/balda model [model-id]`

With no argument, performs a read-only exact-session model-control snapshot
read and returns a structured response listing available models together with
requested/active state. On a provider-cold session, Balda lazily opens the
exact retained runtime (binding, snapshot, archive, and identity) before
querying its provider-neutral model-control snapshot; on a warm session it
queries the existing runtime without resetting or replacing it. Bare `/model`
does not start a turn, enqueue FIFO work, mutate durable metadata, journal
state, or history, or issue model validation/mutation RPCs. It never resets the
session and provider interaction remains provider-neutral. `/status` continues
to read durable status metadata without opening a runtime or querying the
model-control snapshot, and no-argument `/provider` continues to read committed
metadata without constructing a runtime.

Available models are listed in snapshot order with both label and ID (a blank
label still shows the ID), up to 64 entries; a snapshot reporting more than 64
models fails closed without a partial listing. Entries are visibly marked when
their exact trimmed ID matches the active model and/or the requested model.
Requested state is `none (no explicit preference)`, `<model> (pending)`, or
`<model> (active)`; active state is `unknown (not attached)`,
`<model> (provider observed)`, or `<model> (locally executed)`. Active state is
never inferred from the requested preference or configured/recipe defaults.

With one model ID, queues a same-provider model change through the session's
existing FIFO, behind work that was accepted earlier. Slack uses
`/balda model`; Telegram, Zulip, and Mattermost use `/model` (Mattermost may
also use the configured `/balda model` root form). Successful `/model` and
`/model <model-id>` responses are structured command responses rendered per
transport; authorization denial, usage or malformed-selector errors, and all
non-success model results remain bounded plain-text fail-closed responses with
no raw provider errors, session IDs, config option IDs, or secrets. A
missing/failing structured renderer fails closed without a plain-text success
fallback.

Successful live change, same-session runtime replacement, and idempotent
terminal replay preserve the effective model and the live versus replacement
distinction; replacement notes that session/context preserved. Replay of a
terminal successful operation does not repeat model validation or mutation.
Unsupported or incompatible models, provider rejection, and a busy session
leave the incumbent model and context unchanged. The command never falls back
to an implicit reset. A conflict, temporary unavailability, or
recovery-required result is reported explicitly without exposing provider
errors or internal runtime data.

When the lifetime is provider-cold, `/model` is the first provider-backed
operation: Balda opens the exact retained binding, snapshot, and archive, then
uses the same authoritative model controller as a warm session for both
listing and model change. Supported alternates can therefore be selected
before any ordinary message. Validation or provider rejection leaves the
model metadata unchanged; opening the exact runtime does not reset the session
or its history.

In an empty SSH chat the ACP client can open a remote session to list models
without sending a prompt. Archive readiness records are retained
in ADK and do not count as chat turns. In an existing conversation ACP
needs a matching v3 session identity. For example, after upgrading a v2 chat,
model control can be unavailable until the first ordinary message.

After a model change crosses the provider boundary, an unresolved `applying`
operation fences new runtime admission. Restart recovery inspects the existing
session control state; it does not repeat model validation or mutation. Recovery
finishes only when that inspection and the committed archive, provider binding,
runtime snapshot, and generation prove one authoritative result. Otherwise the
session remains `recovery_required`, and `/status` continues to report only the
durable requested preference, valid active observation, and bounded session state.

Operators should restore the unavailable store or provider control plane and
forward-complete recovery with the same compatible binary. Do not delete the
runtime-operation journal or reset the session to clear uncertainty. Before a
rollback, stop admission and take a consistent backup; do not downgrade across
an unresolved `applying` operation. Use a compatible forward version, or restore
a validated pre-change backup while Balda is stopped. See
[Runtime operation state](reference/database.md#runtime-operation-state).
Once preference-aware or unresolved model-operation evidence exists, an
operational downgrade is prohibited. Recovery is roll-forward; a later upgrade
must not infer requested preference from the compatibility-only
`effective_model` value.

## Command execution architecture

Each transport owns its command syntax and explicit whitelist. All supported
chat commands follow this path:

```text
transport parser + whitelist
  -> ingress parse/auth + snapshot-pinned durable publish
  -> CommandActor
  -> built-in exact-name handler OR declarative plugin-command adapter
  -> normal turn with the pinned inline command instruction
  -> session/delivery/auth/app ports
```

`commandcmd` owns the neutral envelope. `actors/command` owns exact-name
routing and command policy across scoped handler packages (`start`, `help`,
`usage`, `locator`, `status`, `topic`, `reset`, `skill`, `closecmd`, `cancel`, `auto`,
`goalkeeper`, `user`, and `plugin`). `commandfx` wires actor ports. Transport
packages do not import actor or application packages. Ingress handlers parse,
perform auth/session checks, and publish `commandcmd.Request` envelopes.

`CommandActor` is the only product command executor. Plugins cannot register
native handlers: a catalog-advertised plugin command is declarative metadata
that creates one normal authenticated turn from the exact inline instruction
stored in the session's catalog snapshot. Such plugin commands do not select
skills or change MCP configuration. The built-in `/skill` handler is the
explicit exception: it resolves and pins one skill from that same snapshot,
then publishes an ordinary session turn with the optional trailing prompt.
Skills and the MCP list are fixed when the provider session is created or
restored, and every turn uses that existing session runtime. Built-in names
always remain reserved.

See [Command architecture and runtime internals](reference/command-runtime.md)
for command sources, per-transport admission, registry projection, durable
identity, retry, and session snapshot pinning. See also
[Plugins and session capabilities](reference/plugins.md).

## User administration

### `/user add`

Creates a collaborator invite link. `/user invite` is retained as an alias.
Only the owner can use it.

### `/user list`

Lists collaborators and active invites. It does not include expired or
consumed invitations as active. Only the owner can use it.

### `/user remove <user_id>`

Removes the collaborator with the exact transport user ID. It does not remove
the owner or reset existing session history. Only the owner can use it.

## Plugin administration

Plugin commands are currently available through Telegram to the owner:

| Command | Effect |
|---|---|
| `/plugin list` | List installed plugins. |
| `/plugin list --available` | List plugins available from configured marketplaces. |
| `/plugin show <plugin[@marketplace]>` | Show resolved plugin details. |
| `/plugin install <plugin[@marketplace]>` | Install a plugin. |
| `/plugin upgrade <plugin[@marketplace]>` | Validate and activate a newer revision while preserving enablement and plugin data. |
| `/plugin origin <plugin@marketplace>` | Explicitly adopt a marketplace origin for a migrated `origin-unknown` install before its first managed upgrade. |
| `/plugin enable <plugin>` | Publish the installed revision's contributions. |
| `/plugin disable <plugin>` | Remove contributions without deleting the package or plugin data. |
| `/plugin rollback <plugin> <revision>` | Activate an explicitly retained immutable revision. |
| `/plugin remove <plugin>` | Remove the active install record while retaining revision bytes and plugin data. |
| `/plugin purge <plugin> <revision> [--data]` | Permanently purge an eligible retired revision; `--data` is rejected while the plugin remains installed. |
| `/plugin status <plugin>` | Show bounded origin/revision, enablement, drift, capability, catalog, advertisement, skill, MCP health, snapshot, diagnostic-code, omission, and projection-lag status. |
| `/plugin marketplace add <source>` | Add a marketplace source. |
| `/plugin marketplace list` | List configured marketplaces. |
| `/plugin marketplace show <name>` | Show marketplace details. |
| `/plugin marketplace upgrade [name]` | Refresh one or all marketplace snapshots. |
| `/plugin marketplace remove <name>` | Remove a marketplace source. |

An unavailable plugin backend returns an explicit unavailable/not-implemented
response and makes no plugin change. Invalid subcommands or argument counts
return the complete `/plugin` usage.

All plugin administration commands are owner-only and execute in
`CommandActor`. Purge fails closed if the revision is active, retained by a
snapshot/turn, or otherwise not proven safe. Status and audit/metric events are
redacted: they never include credentials, environment or header values, host
absolute paths, complete skill bodies, or raw tool data.

## Common failures

- A caller outside the command's role receives the existing access-denied
  response; Balda does not run the command action.
- A command used in the wrong chat context receives the command's direct-message
  or stream-only response.
- Missing required arguments and disallowed extra arguments return usage text.
- Runtime, storage, provider, or delivery failures return a concise failure
  message where the transport can reply; detailed context is written to
  structured logs.
- An unknown Zulip command returns `Unknown command: /<name>`. Slack reports
  only the currently enabled `/balda` forms.
