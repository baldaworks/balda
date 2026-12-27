# Balda Architecture Map

Owner: Balda maintainers  
Status: active

Use this map to find the authoritative runtime contracts.

## Documents

- [Runtime contract](runtime-contract.md)
- [Command architecture and runtime internals](../reference/command-runtime.md) —
  canonical command ownership, source, transport, and execution flow.
- [Application sub-zones](application-zones.md)
- [Command runtime adapter](command-runtime-adapter.md)
- [Conversational turns and jobs](conversational-turns-and-jobs.md)
- [Background monitors](background-monitors.md)
- [Interactive questions](interactive-questions.md)
- Presentation:
  - [Routing mechanism and locator worked flow](presentation-routing.md) — choose typed messages, resolve renderers, and deliver explicit formats.
  - [Transport ownership boundary](transport-presentation-boundary.md) — decide which layer owns contracts, policy, markup, and registration.
- [Slackagent mode](slack-agent-mode.md)
- [Goal worker results](goal-worker-results.md)
- [Plugin marketplace repo format](plugin-marketplace-format.md)
- [Plugins and session capabilities](../reference/plugins.md)
- [Runtime contribution catalog](runtime-contribution-catalog.md)
- [Actor runtime](actor-runtime.md)
- [Local actorlayer contract boundary](actor-runtime.md#actorlayer-contract-boundaries)
- [Projections and read models](projections-and-read-models.md)
- [Reliability](reliability.md)
- [Application encryption](application-encryption.md)
- [Testing and evals](testing-and-evals.md)
- [Native session memory](session-memory-native.md)
- [Session-memory v2 acceptance and operations](session-memory-v2-acceptance.md)

## Accepted decisions

These records are active architecture contracts.

- [ADR 0001: Provider-neutral ADK agent tool hooks](adr/0001-adk-agent-tool-hooks.md)
- [ADR 0002: Backoffice-managed runtime providers](adr/0002-backoffice-managed-runtime-providers.md)
- [ADR 0003: YAML-first provider driver registry](adr/0003-yaml-first-provider-driver-registry.md)

## Proposed decisions

- [ADR 0004: Balda Unit — remote ACP provider](adr/0004-balda-unit.md) —
  proposed remote ACP execution contract where one Unit owns one ACP process
  serving multiple ACP sessions, with Backoffice-issued digest-only bearer
  authentication, exact profile descriptor checks, connection-generation
  fencing, and an initial single-process Balda scope; Approval: pending.
- [ADR 0005: Backoffice-managed chat transport integrations](adr/0005-managed-transport-integrations.md) —
  one integration per transport instance, with isolated routing and a one-time
  migration from YAML for Telegram, Slack Agent, Mattermost and Zulip.
  Approval: pending.
- [ADR 0006: Standalone Balda Gateway and NATS JetStream](adr/0006-standalone-gateway.md) —
  the proposal places all external transport adapters in a separate Gateway
  container in every installation. Gateway communicates with Core only through
  private NATS JetStream. Simple runs just Core, Backoffice and Gateway. Core
  stores SQLite and embedded JetStream data on a persistent volume. Advanced
  and MF use an external broker. Advanced uses PostgreSQL. MF can keep its
  current SQL database. Approval: pending.
- [ADR 0007: Balda Role](adr/0007-balda-role.md) proposes persistent role
  sessions and mailbox delivery. Approval: pending.

## Invariants

- Durable command/event transport is exposed to Balda runtime code through actorlayer abstractions.
- SQLite is product/read-model state, not a command queue.
- Ingress handlers dispatch actor envelopes through actorlayer transport dispatcher contracts; actors execute commands.
- Transport adapters own parsing and whitelists. Supported chat commands publish
  `commandcmd.Payload` to the independent CommandActor; its exact-name handlers
  live under scoped families in `actors/command`, and `commandfx` contains composition only.
- `runtimecatalog` compiles immutable application/workspace snapshots;
  `catalogapp` reconstructs durable plugin and managed standalone skill state before provider-backed work and
  binds one immutable capability snapshot to each session. Commands and skills
  resolve from that pin; MCP is supplied when the provider session is created
  or restored. Plugin aliases still execute only through the independent
  `CommandActor`.
- `actorcmd` is the canonical leaf package for Balda actor targets, namespaces, subjects, headers, and job scope metadata; `execution` re-exports that taxonomy as the runtime-facing compatibility facade.
- `deliverycmd` is the leaf package for transport-neutral delivery contracts: locator, opaque delivery capability, progress policy, delivery payloads, and adapter-facing delivery operations. `deliveryfmt` resolves that capability through one immutable registry shared by prompt and delivery paths.
- `state` owns storage, read models, and embedded Goose schema/data upgrades,
  including canonical user conversion. Backoffice owns credential bootstrap and
  administrator readiness after the provider has opened.
- `session` owns session lifecycle and restore semantics, but does not own transport delivery contracts.
- `channel/*` packages are concrete transport adapters only. They must not define shared cross-transport contracts and must not import Balda application/session internals for convenience.
- `chatapp` owns conversational ingress preconditions and durable session publication. `webhookapp` owns webhook admission and private job publication behind a port consumed by `channel/webhook`; `webhookfx` composes them. `commandfx` owns command publication; `handlersfx` binds conversational transport ports to concrete provider runtimes.
- `startupnotifyapp` owns provider-independent readiness delivery to confirmed
  primary-administrator bindings; `startupnotifyfx` adapts channel-owned DM
  resolution without moving transport rules into the application service.
- `internal/apps/balda/httpfx` owns only the checked shared HTTP listener and route registry. Backoffice, generic webhook, and chat transport packages keep their own handlers, authentication, and admission policy. `balda.http.base_path` places them in sibling `/backoffice`, `/webhooks`, and `/gateway` areas.
- `locatorref` owns the public `<channel_type>:<address_key>` reference form and must stay independent from concrete transport adapter packages.
- Use-case packages such as `sessionturn` and MCP surfaces own local ports and depend on small interfaces; composition/wiring code provides concrete adapters.
- `sessionturn` owns queued-turn restoration and delegates provider iteration through a narrow executor port.
- Session memory is split into public `sessionmemory` core/application, Badger,
  Bleve, and neutral MCP packages. Balda retains only host adapters for
  capture, locator/authentication, ingress outbox, JetStream delivery, Norma,
  and lifecycle wiring.
- `sessionmemory/store/badger` is canonical truth and
  `sessionmemory/index/bleve` is a rebuildable projection. Neither adapter
  owns Balda transport or global fact-memory policy.
- `internal/apps/balda/memory` remains the separate owner of global
  `balda.memory.read`, `balda.memory.remember` and explicit fact management;
  session-memory migration work must not move or delete that subsystem.
- The neutral bundled MCP names are `session_memory.search` and
  `session_memory.trace`. Scope is injected by Balda's authenticated context;
  locators are not tool arguments.
- One composition-root lifecycle coordinator starts durable infrastructure before every ingress and stops it in reverse order.
- Actor execution contract is split: core actor mechanics in Norma; Balda owns product actors, lazy construction of the selected provider runtime, command runtime adapter policy, and all queue/retry/dead-letter policy. Base startup and non-agent administration remain available without a usable provider.

## Runtime Flow

Telegram/Zulip/Slackagent/Mattermost/webhook/scheduler ingress -> actorlayer transport dispatcher -> NATS adapter -> actorlayer `Source`/`Delivery` -> local dispatch runtime -> Balda product actor -> event projection/read-model updates.

After enabled channel transports start, canonical primary-user bindings ->
`startupnotifyapp` -> channel DM resolver -> plain delivery. This path performs
no provider or conversational-session work.

Completed turns and session boundaries additionally flow through Balda redaction
and the SQLite ingress outbox, JetStream/PubAck, a bounded per-scope worker,
typed `sessionmemory/app` ingestion, canonical Badger mutation, and a
rebuildable Bleve sync. Recall then hydrates candidates canonically before the
neutral MCP adapter returns bounded untrusted references.

## Related tests

- `internal/apps/balda/eventbus/nats/connection_test.go`
- `internal/apps/balda/eventbus/nats/connection_integration_test.go`
- `internal/apps/balda/execution/host_test.go`
- `internal/apps/balda/application_lifecycle_test.go`
- `internal/apps/balda/application_lifecycle_integration_test.go`
- `internal/apps/balda/actors/turn_dispatcher_test.go`
- `internal/apps/balda/jobs/service_integration_test.go`

## Related packages

- `internal/apps/balda/eventbus/nats`
- `internal/apps/balda/actorcmd`
- `internal/apps/balda/execution`
- `internal/apps/balda/jobs`
- `internal/apps/balda/actors`
- `internal/apps/balda/actorsfx`
- `internal/apps/balda/actors/command`
- `internal/apps/balda/commandcmd`
- `internal/apps/balda/commandfx`
- `internal/apps/balda/runtimecatalog`
- `internal/apps/balda/catalogapp`
- `internal/apps/balda/mcpruntime`
- `internal/apps/balda/mcpfx`
- `internal/apps/balda/questions`
- `internal/apps/balda/sessionturn`
- `internal/apps/balda/internalmcp`
- `internal/apps/balda/chatapp`
- `internal/apps/balda/channel/webhook`
- `internal/apps/balda/webhookapp`
- `internal/apps/balda/webhookfx`
- `internal/apps/balda/httpfx`
- `internal/apps/balda/aliases`
- `internal/apps/balda/aliasfx`
- `internal/apps/balda/handlersfx`
- `internal/apps/balda/agent`
- `internal/apps/balda/session`
- `internal/apps/balda/state`
- `internal/apps/balda/sessionmemorycmd`
- `internal/apps/balda/sessionmemoryapp`
- `internal/apps/balda/sessionmemorymcp`
- `sessionmemory`
- `sessionmemory/app`
- `sessionmemory/store/badger`
- `sessionmemory/index/bleve`
- `sessionmemory/mcp`

## Update triggers

- New command/event subjects.
- Startup or transport lifecycle changes.
- Changes to retries, dedupe, or DLQ semantics.
- New ingress or actor execution paths.

Backoffice MCP pages consume local `MCPOperations` and `MCPAuthorizations` ports. The dedicated
`mcpbackofficeapp` composition adapter connects it to `mcpmanage` definition,
credential and durable authority policy and `catalogapp` current recovery and
readiness reads. HTML projections depend only on `mcpcmd` contracts; the
Backoffice application does not import either host policy owner. Runtime
failure evidence remains in `mcpruntime`, while recovery classification remains
in the catalog owner. Browser input does not supply configuration captures or
worker authorization evidence.

Backoffice Fact memory pages consume a local `FactMemoryOperations` port through
`memorybackofficeapp`. The `memory` owner uses the existing global Store shared
with MCP, the memory actor and runtime snapshot readers; its mutex serializes
accepted writes in this process. `memorycmd` carries neutral values, while
`state` guards UI changes against current administrator browser authority and
the persisted global version in the same app-KV/audit transaction. There is no
separate memory source or schema migration. Edit/delete preserve creation IDs
and require the loaded global version. The runtime consumes complete current
snapshots, including initialized empty records, without resetting sessions or
removing historical messages.

Backoffice Schedules pages consume a local `SchedulesOperations` port. The
`schedulebackofficeapp` composition adapter connects it to `scheduledjobs`,
which owns source reconciliation, UTC cron, optional report reference
validation, managed definition policy, durable run admission and dispatch.
`schedulecmd` holds the
transport-neutral management values used by Backoffice projections. `state`
owns the SQL source/version and administrator authority fences, run ledger,
and audit transaction. Configuration rows remain host-owned; Backoffice may
read or manually run them, while definition mutations require managed source.
Scheduler dispatch checks the selected definition before publication and
cannot overwrite a concurrent administrator edit, disable or delete.

Backoffice Aliases pages consume a local `AliasesOperations` port through
`aliasbackofficeapp`. The `aliases` application service owns managed name and
public locator policy; `state` owns guarded persistence. `aliasfx` composes
managed lookup with the existing role-alias resolver. Schedule and webhook
admission select a concrete report locator through that transport-neutral
boundary; durable run/admission snapshots, rather than later alias reads, own
retries and delivery. Webhook HTTP parsing stays in `channel/webhook`, admission
policy in `webhookapp`, and composition in `webhookfx`.

Backoffice Webhooks pages consume a local `WebhooksOperations` port through
`webhookbackofficeapp`. `webhookmanagement` owns route validation, generated
secret rotation, source reconciliation and versioned mutations;
`webhookroutecmd` carries transport-neutral definitions plus the shared slug
validation and canonical-path formatter; definitions contain no per-route path.
`state` owns route rows, secret verifiers, request-history queries and
administrator authority/audit transactions. For each new HTTP request,
`webhookapp` selects the current config definition or looks up an active managed
route by canonical slug through a small store port, then owns authentication,
template rendering, deduplication and durable admission. `channel/webhook` remains an
HTTP adapter; `webhookfx` binds it to policy and the shared state provider.

Native worker OAuth stays in the same owners: `mcpmanage.Authorizations` keeps
bounded transient attempts and composes grant installation with exact revision
binding outside protocol locks; `state` fences the initiating revision with
current authority and grant generation in its existing transaction. The
Backoffice adapter starts through trusted `Definitions.PrepareAuthorization` and
projects stored authorization separately from catalog readiness. The browser
handles native redirects and one-time device instructions, with no persistent
attempt recovery or Backoffice-owned completion policy.

`mcpbridge` owns private HTTP/SSE credential forwarding for header-bearing and
OAuth connections; hosted and ACP execution share the same captured catalog
binding. ACP projections expose only the local endpoint and capability.
Deployment-key validation includes retained revisions and grants before provider
startup. `state` owns native SQLite file URI normalization and durable reopen;
the existing native platform workflow exercises real files and MCP contracts.

Backoffice Plugins pages consume a local `PluginsOperations` port through
`pluginbackofficeapp`, bound to the same global `pluginapp.Service` used by chat.
`pluginapp` owns accepted discovery, locked origins, staged lifecycle and retained
contribution inspection; `state` owns browser authority, full-state comparisons,
generation tombstones and atomic audit/activation persistence. Browser reads do
not fetch sources or change discovery/cache state. Command and skill projections
contain only names/descriptions; MCP projections contain only names/transports.
Disabled plugins remain inspectable from their retained revision. Catalog-owner
status reaches the adapter through a narrow read port and remains separate from
Enabled and pending durable activation. Backoffice does not import plugin policy,
catalog implementations or command wiring. Publication failures retain the
accepted intent for ordinary recovery; operations never reset session pins or
remove retained packages.

Managed agent lifecycle policy lives in `hooks` behind `hookcmd` contracts.
`state` owns guarded KV/audit writes; `hookfx` supplies consuming ports in
`session` and `sessionturnapp`, and `hookbackofficeapp` adapts management to
Backoffice. See [Managed agent hooks](../reference/agent-hooks.md).

Provider-neutral native binding and process cleanup are owned by `hookprovider`;
registered packages under `hooknative/claude`, `hooknative/codex`, and
`hooknative/opencode` own provider adaptation behind the neutral `hooknative`
registry. `hooknativeapp` composes live policy, bindings, and adapters without
provider dispatch in `hookprovider`. Private binding/process
lifetimes are released with the session agent. `agent` and `catalogapp` connect
through consumer ports and immutable launch defaults. Architecture rules keep
these adapters independent of transport, session and storage implementations.

Conversational final archive policy remains in `chatarchiveapp` behind the
executor's `FinalArchive` port. `chatarchivefx` binds it to the selected SQL store.
`sessionturnapp` owns the final delivery/bookkeeping snapshot, and `sessionturn`
consults the executor replay seam before runtime restoration. SQL atomically
claims each steering constituent with its final message; replay filters committed
constituents before rebuilding the neutral `turncmd` steering prompt. Neither
storage nor archive readers invoke a provider or send messages.

Backoffice Chat sessions consumes the local `ChatArchiveOperations` read port.
`chatarchivebackofficeapp` binds `chatarchiveapp.Reader` to the selected SQL
archive capability. It has no runtime/session/provider-client accessor. The
reader fences current administrator authority around bounded queries; explicit
Backoffice view models exclude replay/source/runtime bookkeeping. Inventory
search covers stored location/session metadata, while transcript text remains
plain escaped content. Storage retains ownership of SQL summaries and keysets.
