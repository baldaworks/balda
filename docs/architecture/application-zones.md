# Balda application sub-zones

This document defines the semantic sub-zones inside Balda's `application`
layer. The goal is to keep `application` from becoming a generic holding area
 for everything that is not clearly ingress, domain, or infrastructure.

## Why this exists

Balda's top-level architecture lint groups several packages under one
`application` layer. That is useful for dependency control, but it is too broad
to explain ownership on its own.

Inside that layer, Balda currently has a small number of stable semantic zones.
New code should attach to one of these zones deliberately instead of landing in
`application` "because it fits there somewhere."

## Zones

| Zone | Owns | Primary packages | Must not absorb |
| --- | --- | --- | --- |
| Session runtime | runtime session lifecycle, restore/ensure/get session semantics, workspace/session binding, provider-backed runtime ownership for Balda sessions and goal runs | `session`, `sessionapp`, session-facing runtime support in `agent` | queued turn execution policy, durable job orchestration, feature actor behavior |
| Turn execution | queued turn restoration, provider turn execution, turn progress/final reply orchestration | `sessionturn`, `sessionturnapp` | general session lifecycle, generic job persistence |
| Job lifecycle | durable job records, job events, delivery persistence, projections, scheduled durable work execution | `jobs`, `jobexec`, `scheduledjobs` | transport adapters, ingress parsing, conversational session ownership |
| Transport integration management | desired connection state and revision checks | `integrations`, neutral commands in `integrationcmd` | SDK clients, SQL, HTTP DTOs, session and delivery policy |
| Destination management | administrator-managed locator names, canonical public locator policy, guarded alias mutation and lookup | `aliases`; contracts in `aliascmd`, wiring in `aliasfx` and `aliasbackofficeapp` | role authorization state, concrete transport adapters, job execution |
| Control and access | operator-driven cancel/clear/wait flows, owner/collaborator/channel auth state | `controlapp`, `auth` | feature actor behavior, transport-specific command handling |
| Command behavior | exact-name product command handlers and neutral command envelopes | `actors/command`, `commandcmd`; wiring in `commandfx` | transport parsing, provider markup, generic session ownership |
| Conversational ingress | provider-neutral authorization/session preconditions, one durable SessionActor publish attempt, accepted/retry/terminal settlement | `chatapp`, `chatfx`, `ingressapp`; concrete runtime bindings in `handlersfx` | channel delivery, provider turn execution |
| Interactive questions | session-scoped user questions, pending-question lifecycle, reply settlement, timeout orchestration, actor resume targeting | `questions`, transport-neutral question contracts in `questionfmt` | transport adapters, generic session lifecycle, hidden suspended runtime frames |
| Agent permissions | transport-neutral agent permission policy, interactive permission review, fail-closed settlement | `permissions`, ADK-facing adapter in `agent`, transport-neutral permission contracts in `permissionfmt` | provider protocol types, transport-specific reply parsing, general question lifecycle |
| Delivery presentation | prompt-format routing for model text, structured deterministic rendering for system-authored delivery messages, transport-neutral descriptors/registration surfaces | `deliveryfmt`, `deliveryfx`, service-message contracts in `permissionfmt`, `questionfmt`, `progressfmt` | transport adapters, provider SDK types, product workflow policy |
| Application support | small app-facing ports and support helpers used by the zones above | `appports`, `envelopetarget`, `memory` | broad workflow orchestration, feature-specific business logic |

## Zone details

### Transport integration management

The isolated `rollback_probe` under `scripts/qa/testdata` builds against the
previous release. It uses the actor and delivery contracts and the Zulip
locator constructor to publish one old command into a private JetStream.
Only the fixture needs its NATS server and test endpoint. Production code
has no dependency on the probe.

`integrationcmd` is a leaf. Its ID names one configured connection, independent
of the channel type and the public chat address. A revision identifies one
saved configuration of that connection. Commands carry the revision the
operator saw. They do not expose stored credentials.

`integrations` owns the ports for committing a change and applying a committed
revision. Storage checks the expected version atomically. The runtime owns live
clients and rejects stale activations. Keeping these calls separate lets an
operator retry activation without rewriting the configuration. Composition
binds the ports. SQL, HTTP, SDKs and YAML stay outside both packages.

The CLI separates infrastructure settings from the four previous transport
sections after applying profiles and environment overrides. Only the startup
importer can request their typed values. `integrations` checks the import
marker before requesting them and seals credentials using the existing
integration scope. `state` claims the unique marker inside the same transaction
as the origins, session and archive addresses, grants, aliases, scheduled
destinations and polling cursor. The transaction also records an empty
installation. Conflicting ownership rolls back the whole import.

Offline records have an unconfirmed account key. Activation verifies the
external account and commits its identity against the original UUID and
revision. Only that connection can resume its old user grants. Diagnostic
commands must never request this import or open receivers.

The composition root supplies factories to `integrationruntime` once. This
package owns the only live client set. It prepares desired revisions before
command recovery and starts clients after HTTP is listening. A factory opens
one connection and waits for readiness before admitting events. Operations
on one UUID drain before its replacement starts. Cancellation closes admission
immediately. A failed client stays isolated and a retry keeps the same ID.

The shared HTTP registry delegates the gateway prefix to a prepared handler.
The handler selects by transport, UUID and endpoint. Protocol validation
belongs to the selected adapter. The delivery router sends all managed
operations through the same owner. Connecting deliveries use the existing
outbox retry path. At startup the CLI imports the four previous
sections under the state lock before constructing the application. Recovery
can route an unscoped delivery only to its recorded original UUID, even if
a different connection is the sole active one. Topic operations and session
close use the same admission and drain as ordinary delivery.

The old gateway suffixes are available only for their imported connection.
The first authenticated 2xx response on that connection's UUID route retires
the old suffix in SQL. Slack events and commands are confirmed independently.
A failed confirmation write leaves the previous path available for a retry.
Neither an HTTP confirmation nor a restart changes the owner of queued work.

The Core API translates ogen requests into `integrationcmd` values and passes
the current administrator to `integrationbackofficeapp`. The `integrations`
service checks authority before probing the selected transport. Verification
uses the provider identity API only. The storage adapter locks the same
administrator or service account again before committing the version,
protected credentials and audit event together. The committed record goes
straight to the live manager. The request never waits for registration.
Inventory reads join safe settings with the matching live revision. Public
locators retain their original syntax and carry the selected UUID separately.

Telegram verifies the account with `getMe` before registering any receiver.
The gateway secret and the bot token stay outside the settings. Each UUID
has a durable polling cursor. Switching to polling first checks the registered
URL and removes only the connection's own webhook, retaining pending updates.
Direct and group filters apply before normalization of messages, commands,
callbacks and topic events. Topic IDs and existing mention rules still apply.

Slack Agent opens one adapter and one pair of signed handlers per UUID.
Both handlers check the workspace verified by `auth.test` and resolve session
identity before handing off commands, invitations, chat or cancellation.
With private channels disabled, the adapter checks `conversations.info` for
ambiguous channel IDs. Installations need `channels:read` for public channels
and `groups:read` to classify private channels. Direct messages bypass this
lookup. Unknown visibility prevents dispatch.

Mattermost verifies the configured bot against the server and opens its
first authenticated WebSocket before activation. Each receiver waits for
admission, reconnects independently, and drains accepted posts on shutdown.
Slash commands use a separate optional token and the same connection ID.

Zulip checks the active bot profile on the configured server. Incoming
webhooks must match both its email and token. Each connection uses its own
REST credentials for direct messages and stream topics, even if two servers
use identical numeric IDs.

For managed ingress the receiving UUID and the verified service principal
select a grant in `auth` before publishing a command or a chat turn. Binding
invitations are handled separately. The command ingress resolves its target
through the same session lookup used for conversation admission.

### Session runtime

A managed address consists of the integration UUID, channel type and exact
address key. The public locator reference still contains only the channel
type and address key. Pass the complete `deliverycmd.Locator` through chat,
command, execution and delivery boundaries. Rebuilding it from the public
reference loses the selected connection.

`session.Manager.ResolveLocator` looks up the persisted address before
publication. Existing records keep their session IDs. New managed addresses
use the integration UUID as the namespace for a deterministic session ID.
The dispatcher queues and cancels work by that resolved ID. Unresolved
archive operations use the full address, so two bots can open the same topic
independently. An empty integration ID identifies data awaiting the one-time
import and retains its original address and queue keys.

This zone owns the meaning of a live Balda session:

- locating a session;
- restoring a persisted session;
- ensuring a session exists when work starts;
- binding sessions to workspace/runtime dependencies.

Keep "what is a session?" here. Do not move queued turn execution policy or
durable job result handling into this zone.

`agent` belongs here as runtime support, not as a generic feature package. It
owns provider-backed runtime construction and runtime-adjacent workspace support
used by Balda sessions and isolated goal runs. It does not own session
lifecycle semantics itself; `session` remains that owner.

### Turn execution

This zone owns the orchestration for one queued session turn:

- restore-or-ensure session access before execution;
- provider run execution;
- turn progress emission;
- final reply delivery decisions for the turn path.

This zone may depend on session/runtime services and delivery contracts, but it
must not become a second session lifecycle owner.

`sessionturnapp` is expected to stay focused on turn execution. If it grows
substantially beyond that scope, split by responsibility inside the package
before introducing new top-level packages.

### Job lifecycle

This zone owns durable work state:

- durable job records;
- job event append/projection behavior;
- durable delivery reservation state;
- scheduled job reconciliation and due-job execution.

This is already close to a small subsystem. Keep the ownership narrow:

- `jobs` owns durable state and projection-oriented services;
- `jobexec` owns job-specific execution use-cases over that durable state;
- `scheduledjobs` owns startup-managed recurring and one-shot scheduled work.

`scheduledjobs` resolves optional report references when a cron or manual run
is admitted and stores the selected concrete locator with the run. It owns the
missing-alias failed-slot policy; delivery and retry use the frozen snapshot.
`jobexec` owns webhook JobActor replay and private-run finalization after final
delivery settlement. The transient session lifecycle stays in `session`.

Do not make `jobs` the default dependency for unrelated application logic just
because it already has a convenient store or service.

### Control and access

This zone owns operator-facing control semantics and access state:

- session/job cancellation;
- goal clearing;
- wait scheduling;
- owner/collaborator/channel authorization state.

`controlapp` owns control flows.
`auth` owns access-control state and access-control support services.
`authcmd` owns the transport-neutral collaborator data contract, ensuring persistence (`state`) and other layers can reference collaborator identity without importing the `auth` service package.

Managed destination names belong to `aliases`, not the control/access zone.
`auth` supplies existing role destination resolution and authority through
narrow ports; `aliasfx` composes those ports with managed alias lookup.
The public locator contains only the channel type and address. For a new
destination, aliases require an explicit integration when several match.
A saved unscoped destination requires its import mapping once the registry
is in use. The resolver binds the selected integration to a session.
Schedule runs and webhook receipts retain that binding for retries. A disabled
or deleted integration cannot transfer a pending delivery to another account.

### Session memory

The Balda scope resolver uses the permanent import mapping for each transport.
Only the original integration keeps the public address as its memory key.
New integrations use a reserved versioned key with independently encoded
channel, integration UUID and exact address. Capture and authenticated MCP
resolve the same partition. Replay and forget operate on the frozen scope.
Deleting an integration leaves the original mapping in place. The portable
memory packages have no dependency on transport registration or Balda state.

### Transport access

Roles belong to the canonical user. A verified principal belongs to a service
scope (global for Telegram, workspace for Slack, server for Mattermost and
Zulip). Each connection requires its own binding. Invitations carry the
connection UUID and verified account key. Issuance and consumption check
that identity under the same transaction as the invitation update. The
runtime registry supplies live choices. A channel name is sufficient only
when it identifies one connection.

During upgrade, a previously unscoped grant can apply only to its recorded
import owner. Managed commands use the capabilities established by ingress
for the receiving integration. They cannot gain owner rights from an
unrelated global transport ID.

Do not mix feature behavior into this zone. It should express "who may do what"
and "how operator actions settle", not product actor workflows.

### Conversational ingress

This zone owns the provider-neutral acceptance boundary for ordinary chat work:

- authorization through a small consuming-package port;
- session create/restore preconditions through a small consuming-package port;
- one shared `chatfx` session preparer bound to the existing conversational
  service ports, with lifecycle selection owned by `session.Manager`;
- transport-specific presentation of neutral activation and startup outcomes,
  without session runtime access in ordinary message preparation;
- exactly one durable SessionActor publish attempt per processing attempt;
- accepted, retry, and terminal settlement classification with stable identity.

Inbound provider parsing and normalization are owned by the respective transport adapters or `chatapp`/`webhook` packages.
`handlersfx` supplies composition-root bindings for provider runtime operations;
provider delivery remains in `channel/*`, and model execution remains outside
this zone. A rejected or ignored inbound item terminates before turn creation;
a transient failure before a dispatch receipt retains the same dedupe identity.

### Interactive questions

This zone owns interactive user-input orchestration that is scoped to a Balda
conversation but may be initiated by any product actor in that conversation's
activation chain.

It owns:

- pending question lifecycle;
- durable reply correlation;
- timeout orchestration via scheduled jobs;
- actor resume targeting after answer or timeout.

It does not own:

- transport-specific reply parsing;
- session lifecycle/create/restore semantics;
- provider runtime suspension across time.

Keep this zone small and explicit. If question contracts are shared across
layers, place those contracts in a dedicated contract package rather than in
`questions` itself.

Transport-specific reply parsing, presentation, and correlation remain below
this zone in the owning `channel/*` subtree.

### Agent permissions

This zone owns application policy for sensitive actions requested during an
active agent run:

- static `allow_all` and `deny_all` decisions by option semantics;
- interactive `ask` orchestration over the shared question lifecycle;
- bounded waiting and fail-closed behavior;
- mapping a settled option back to the active ADK-facing permission callback.
- recording a provider-independent semantic outcome so an empty terminal turn
  can distinguish timeout, delivery failure, and user denial.

`permissioncmd` contains the transport- and provider-neutral contracts. The
`agent` package adapts the ADK-facing permission callback into those contracts.
Provider protocol SDK types must not cross that adapter boundary. The
`permissions` package may reuse `questions`, but it does not own generic reply
correlation, durable question state, or concrete channel delivery behavior.
`permissionfmt` owns transport-neutral structured permission contracts and
registration surfaces. Concrete transport rendering belongs to the owning
`channel/*` package. Opaque provider input remains below the ADK-facing adapter
boundary and is never used as user-facing prompt text.

### Delivery presentation

This zone owns presentation routing contracts, not transport implementations.

It owns:

- prompt-format routing for model-authored text;
- structured message descriptors for system-authored service messages;
- transport-neutral registration surfaces for structured renderers and prompt
  formatters.

It does not own:

- provider SDK message shapes;
- transport-local rendering branches;
- transport-local prompt injection text;
- provider correlation rules.

Packages such as `questionfmt`, `permissionfmt`, and `progressfmt` should stay
transport-neutral. If a transport needs custom rendering, that renderer should
live in the owning `channel/*` subtree and register through DI.
`deliveryfmt` owns the transport-neutral prompt format and structured message
formatting registries; in architecture enforcement, it forms an isolated neutral
registry component so that format registration at composition time does not create
upward dependencies on concrete provider renderers.

### Application support

These packages exist to support the zones above without becoming workflow
owners:

- `appports`: narrow application-facing contracts shared across layers;
- `envelopetarget`: configured target resolution helpers;
- `memory`: durable Balda memory support used by application/runtime flows.

Support packages should stay small and specific. If a support package starts
collecting orchestration logic, it probably belongs in a real application zone
instead.

## Current hotspots

The current architecture does not need another large package split, but these
packages deserve monitoring:

- `jobs`: risk of turning into a god-package for every durable concern.
- `sessionturnapp`: risk of turning into a generic turn orchestration blob.

When either grows, prefer clarifying ownership inside the zone first. Only
introduce a new top-level package if a stable semantic boundary emerges.

## Placement rules

When adding new application code, ask:

1. Which zone owns this policy?
2. Is it about a session, a turn, a durable job, a control action, or support?
3. Would this package still make sense if transport/provider details changed?
4. Am I adding workflow ownership to a support package by accident?

If the answer is unclear, update this document before adding a new application
package.
