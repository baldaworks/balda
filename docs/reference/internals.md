# Internal packages and startup architecture

## Key internal package dependencies

This is a high-level map of Balda-owned internal packages. It is intentionally
selective rather than a full `go list` import dump.

```mermaid
flowchart TB
    balda_root["github.com/baldaworks/balda/core/internal/apps/balda"]
    agent["github.com/baldaworks/balda/core/internal/apps/balda/agent"]
    actorcmd["github.com/baldaworks/balda/core/internal/apps/balda/actorcmd"]
    actors["github.com/baldaworks/balda/core/internal/apps/balda/actors"]
    commandcmd["github.com/baldaworks/balda/core/internal/apps/balda/commandcmd"]
    commandfx["github.com/baldaworks/balda/core/internal/apps/balda/commandfx"]
    auth["github.com/baldaworks/balda/core/internal/apps/balda/auth"]
    telegram["github.com/baldaworks/balda/core/internal/apps/balda/channel/telegram"]
    chatapp["github.com/baldaworks/balda/core/internal/apps/balda/chatapp"]
    webhook["github.com/baldaworks/balda/core/internal/apps/balda/channel/webhook"]
    internalmcp["github.com/baldaworks/balda/core/internal/apps/balda/internalmcp"]
    memory["github.com/baldaworks/balda/core/internal/apps/balda/memory"]
    session["github.com/baldaworks/balda/core/internal/apps/balda/session"]
    sessionturn["github.com/baldaworks/balda/core/internal/apps/balda/sessionturn"]
    state["github.com/baldaworks/balda/core/internal/apps/balda/state"]
    runtime["github.com/baldaworks/balda/core/internal/apps/balda/execution"]
    jobs["github.com/baldaworks/balda/core/internal/apps/balda/jobs"]
    tgbotkit["github.com/baldaworks/balda/core/internal/apps/balda/tgbotkit"]
    welcome["github.com/baldaworks/balda/core/internal/apps/balda/welcome"]

    balda_root --> agent
    balda_root --> actors
    balda_root --> commandfx
    balda_root --> actorcmd
    balda_root --> auth
    balda_root --> chatapp
    balda_root --> webhook
    balda_root --> internalmcp
    balda_root --> memory
    balda_root --> state
    balda_root --> runtime
    balda_root --> jobs
    balda_root --> tgbotkit

    actors --> agent
    actors --> telegram
    actors --> session
    actors --> state
    actors --> actorcmd
    actors --> jobs

    telegram --> session

    chatapp --> session
    chatapp --> turncmd

    runtime --> actorcmd

    jobs --> actorcmd
    jobs --> state

    sessionturn --> actors
    sessionturn --> memory
    sessionturn --> session

    session --> agent
    session --> state
```

### Dependency Summary

| Package | Import Path | Description | Depends On |
|---------|-------------|-------------|------------|
| `balda` | `internal/apps/balda` | Root application module | actors, agent, auth, chatapp, commandfx, jobs, memory, runtime, state, tgbotkit, webhook |
| `actorcmd` | `internal/apps/balda/actorcmd` | Leaf actor targets, namespaces, subjects, headers, and job-scope metadata | `github.com/baldaworks/go-actorlayer` |
| `agent` | `internal/apps/balda/agent` | Provider-backed runtime construction, root runtime prompt/session-state bootstrap, isolated goal runtime preparation, and runtime-adjacent workspace support | `internal/git`, runtime/agent factory packages |
| `actors` | `internal/apps/balda/actors` | Balda product actor behavior | actorcmd, agent, channel, jobs, session, state |
| `actors/command` | `internal/apps/balda/actors/command` | Independent CommandActor, exact-name router, and actor-owned command policy families | actorcmd, commandcmd, delivery contracts, local ports |
| `commandcmd` | `internal/apps/balda/commandcmd` | Neutral command envelope and transport advertisement contracts | actorcmd, deliverycmd, deliveryfmt |
| `commandfx` | `internal/apps/balda/commandfx` | CommandActor registration and port wiring | actors/command, session, runtime interfaces |
| `auth` | `internal/apps/balda/auth` | Owner authentication store | state (interface) |
| `channel/telegram` | `internal/apps/balda/channel/telegram` | Telegram transport package: adapter, delivery formatting, and message sending | session, `tgbotkit/client` |
| `channel/webhook` | `internal/apps/balda/channel/webhook` | HTTP webhook receiver, authentication, body parsing, deduplication, and HTTP responses | webhookcmd, local admission port |
| `chatapp` | `internal/apps/balda/chatapp` | Conversational ingress orchestration, question settlement, and SessionActor publication | actorcmd, session, turncmd |
| `webhookapp` | `internal/apps/balda/webhookapp` | Frozen webhook admission, report selection, and private JobActor publication policy | webhookcmd, destination resolver port, actorcmd |
| `webhookfx` | `internal/apps/balda/webhookfx` | Composition adapter between HTTP receiver, webhook admission policy and host services | channel/webhook, webhookapp |
| `aliases` | `internal/apps/balda/aliases` | Administrator-managed public locator names and guarded mutation policy | aliascmd, state port |
| `internalmcp` | `internal/apps/balda/internalmcp` | Bundled MCP server lifecycle | controlmcp, memory, session |
| `memory` | `internal/apps/balda/memory` | Global explicit-fact Store, management policy and `balda.memory.*` MCP tools | memorycmd, guarded persistence port |
| `memorycmd` | `internal/apps/balda/memorycmd` | Neutral fact, inventory, mutation and browser-authority values | usercmd |
| `memorybackofficeapp` | `internal/apps/balda/memorybackofficeapp` | Binding Backoffice's consuming port to the existing memory owner | memory, memorycmd |
| `session` | `internal/apps/balda/session` | Session management | agent, state |
| `sessionturn` | `internal/apps/balda/sessionturn` | Queued-turn restoration and execution orchestration | memory, session |
| `sessionturnapp` | `internal/apps/balda/sessionturnapp` | Queued turn execution wiring, provider-turn execution, progress dispatch, and turn-facing adapters | jobs, memory, session, sessionturn, `github.com/baldaworks/go-actorlayer` |
| `state` | `internal/apps/balda/state` | SQLite/PostgreSQL state persistence and read models | SQL drivers, Goose migrations |
| `sessionmemory` | `sessionmemory` | Portable session-memory semantic core and canonical contracts | standard library |
| `sessionmemory/app` | `sessionmemory/app` | Portable runtime, typed ingest, recall, trace, forget, and lifecycle ports | `sessionmemory` |
| `sessionmemory/store/badger` | `sessionmemory/store/badger` | Canonical Badger persistence and maintenance | `sessionmemory`, `sessionmemory/app`, Badger |
| `sessionmemory/index/bleve` | `sessionmemory/index/bleve` | Rebuildable lexical projection | `sessionmemory`, `sessionmemory/app`, Bleve |
| `sessionmemory/mcp` | `sessionmemory/mcp` | Neutral `session_memory.search` and `session_memory.trace` adapter | `sessionmemory`, MCP SDK |
| `sessionmemoryapp` | `internal/apps/balda/sessionmemoryapp` | Balda capture, redaction, ingress outbox, worker, and host adapters | public session-memory packages, Balda transport ports |
| `sessionmemorymcp` | `internal/apps/balda/sessionmemorymcp` | Authenticated broker/context bridge for neutral MCP | Balda session/locator contracts |
| `runtime` | `internal/apps/balda/execution` | Actor runtime host, lane policy, retry/dead-letter policy, and delivery wrapping | actorcmd, `github.com/baldaworks/go-actorlayer` |
| `jobs` | `internal/apps/balda/jobs` | Durable job service, transactional event outbox, and read-model projection | actorcmd, state, `github.com/baldaworks/go-actorlayer` |
| `tgbotkit` | `internal/apps/balda/tgbotkit` | Telegram bot runtime | `tgbotkit/*` |
| `welcome` | `internal/apps/balda/welcome` | Welcome message builder for explicit command flows | (standalone) |
| `sessioncmd` | `internal/apps/balda/sessioncmd` | Closed ordinary-session lifecycle outcomes, warnings, and public runtime receipts | (standalone) |
| `sessionfmt` | `internal/apps/balda/sessionfmt` | Transport-neutral activation notice and warning presentation contracts | sessioncmd, deliveryfmt |

## Actorlayer Boundary

Balda treats `actorlayer` as the reusable actor library boundary and never as product policy.

## Architecture Layers

- `github.com/baldaworks/go-actorlayer`: generic actor library only. It owns envelopes, addressing, lane execution primitives, retry/error helpers, and transport-facing contracts. It does not own Balda product policy.
- `internal/apps/balda/actorcmd`: stable leaf package for product wire taxonomy. It owns actor targets, namespaces, kinds, subjects, headers, and job-scope metadata.
- `internal/apps/balda/execution`: Balda runtime policy. It owns the host loop, lane policy, dead-letter handling, heartbeat policy, and runtime-facing transport wiring.
- `internal/apps/balda/agent`: provider-backed runtime support. It owns root runtime construction, prompt/session-state bootstrap, isolated goal runtime preparation, and runtime-adjacent workspace support. It does not own session lifecycle semantics.
- `internal/apps/balda/providers`: configured/managed provider reconciliation, immutable revision lifecycle, graph compilation, exact session bindings, and restore policy.
- `internal/apps/balda/secrets`: the sole Balda-owned at-rest encryption primitive and scope registry. It derives registered keys from `balda.security.key`, preserves domain-specific AAD and legacy-frame reads, and owns no Provider or MCP policy. New scopes must update the checked inventory and known-answer tests described in [Application encryption](../architecture/application-encryption.md).
- `internal/apps/balda/jobs`: durable job orchestration state and event projection. It owns job records, job events, and read-model updates, but it does not own transport execution.
- `internal/apps/balda/actors`: product actors. It owns session, job, goalkeeper, delivery, control, and memory behavior.
- `internal/apps/balda/sessioncmd`: lifecycle authority for ordinary activation
  kinds, warning codes, and immutable public runtime receipts.
- `internal/apps/balda/sessionfmt`: presentation-only activation contracts;
  concrete rendering remains under `channel/*/presentation`.
- `internal/apps/balda/sessionturn`: queued-turn restoration behind a narrow executor port.
- `internal/apps/balda/sessionturnapp`: queued turn execution wiring, provider execution, progress dispatch, and turn-specific adapters.
- `internal/apps/balda/internalmcp`: bundled MCP construction and lifecycle.
- `internal/apps/balda/chatapp` and `internal/apps/balda/chatfx`: conversational intake, question resolution, and SessionActor publication.
- `internal/apps/balda/channel/webhook`, `webhookapp`, and `webhookfx`: HTTP receiver, frozen report admission/private-job policy, and composition adapter, respectively. The concrete receiver consumes a local port and neutral webhook contracts.
- `internal/apps/balda/handlersfx`: composition-root adapters that bind transport-owned ports to concrete provider runtimes.
- `internal/apps/balda/channel/*`: concrete channel delivery semantics. They adapt provider-specific messaging APIs behind Balda delivery commands.
- `internal/apps/balda/startupnotifyapp`: transport-neutral startup readiness
  policy over canonical users, channel DM-resolver ports, and plain delivery.
  `startupnotifyfx` owns the channel-specific resolver adapters.
- `internal/apps/balda/state`: SQLite/PostgreSQL product state and read models. It owns sessions, scheduler state, job tables, delivery idempotency, and the session-memory ingress outbox/audit records. It does not own canonical session-memory domain state.
- `internal/apps/balda/aliases`, `aliascmd`, and `aliasfx`: managed destination policy, neutral values, and host resolution wiring. A schedule run or webhook admission stores its selected concrete report locator before actor publication; accepted work does not reread the alias.
- `internal/apps/balda/schedulecmd`, `scheduledjobs`, and `schedulebackofficeapp`: neutral Schedules management values, host-owned recurring policy/dispatch and optional-delivery-aware run finalization, and the narrow Backoffice port adapter, respectively. `state` persists source-owned definitions, selected report locators, frozen run input, execution job output, and delivery state. Private run sessions are removed through a small session port after execution and any requested delivery settle.
- `internal/apps/balda/memory`: separate global explicit-fact memory (`balda.memory.read`, `balda.memory.remember`, and `MEMORY.md` import). Backoffice management uses this same Store and its mutex for UI/MCP/actor writes. `memorycmd` carries neutral contracts and `memorybackofficeapp` binds the local Backoffice port; `state` atomically fences UI KV changes and body-free audit with existing administrator browser authority. No new table or migration is required. Final deletion retains an initialized empty boundary for next-turn refresh without resetting history. This is not the session-memory subsystem.
- `sessionmemory` and `sessionmemory/app`: portable semantic ownership and capability orchestration for exact-scope session memory.
- `sessionmemory/store/badger`: canonical session-memory state; `sessionmemory/index/bleve`: rebuildable lexical projection.
- `sessionmemory/mcp`: neutral search/trace tools; Balda's `sessionmemorymcp` supplies authenticated scope context and no transport locator is accepted from tool input.

- `balda.provider` selects one app-scoped provider runtime for Balda sessions and
  `/goalkeeper` worker-validator runs. Selection is optional for base startup;
  the runtime graph is resolved and built on first provider-backed use.
  `/goalkeeper` still creates isolated worker/validator ADK sessions and
  workspace state after that availability gate, reusing the same provider
  runtime/client ownership as normal session turns.
- Actorlayer owns generic actor mechanics: registration, addressing, envelopes, retry/error helpers, lane execution, lifecycle state, and transport-facing contracts.
- Balda owns product actors and product behavior implemented as actors: session turns, job routing, goal execution, delivery, control, and memory.
- Balda exposes its durable transport to product/runtime code only as actorlayer source, delivery, and dispatch abstractions; the concrete transport stays inside the NATS adapter.

The boundary is intentionally explicit:

- Balda owns retry, dead-letter, queue visibility, and job projection policy.
- Actor command contracts expose only actor-level contracts and metadata (`chat_id`, `topic_id`, `goal_id`, `attempt`).
- Runtime command flow and projectors are preserved by keeping queue/provider details outside actor definitions.

### Migration Checklist

- Keep Balda product actor definitions in `internal/apps/balda/actors`; keep command routing and publication in `actors/command` and `commandfx`.
- Keep actor definitions and state types independent from provider IDs.
- Ensure no provider or queue API types enter the actor layer contract.
- Keep retry/dead-letter policy, projection writes, and reporting in Balda-owned modules.
- Preserve command envelope metadata (`chat_id`, `topic_id`, `goal_id`) at the actorlayer boundary.
- Verify job/actor scenarios through the configured `balda.provider` runtime and actorlayer dispatch path.

### Implementation Map

Balda's actorlayer integration is intentionally direct:

- `internal/apps/balda/execution/host.go`: consumes an `actorlayer/engine.Source` and owns actor lane execution.
- `internal/apps/balda/actors`: defines Balda product actors for session, job, goal, delivery, control, and memory command contracts.
- `internal/apps/balda/chatapp`, `commandfx`, `webhookapp`: own conversational intake, command ingress publication, and webhook handling.
- `internal/apps/balda/handlersfx`: binds transport-owned ports to concrete provider runtimes at the composition root.
- `internal/apps/balda/sessionturn`: owns queued session restore/create and delegates the provider iteration to the executor adapter.
- `internal/apps/balda/actorcmd`: owns product command/event wire constants shared by actors, runtime, jobs, and ingress.
- `internal/apps/balda/eventbus/nats`: adapts transport publish, fetch, ack, retry, in-progress heartbeat, terminal dead-letter, and event-stream publishing into actorlayer source/delivery/dispatch contracts.
- `internal/apps/balda/agent`: owns the single app-scoped provider runtime selected by `balda.provider`, root runtime construction, isolated goal runtime preparation, and runtime-adjacent workspace support.
- `internal/apps/balda/session`: owns per-session lifecycle state, restore/ensure semantics, and runtime/session binding.
- `internal/apps/balda/state`: owns selected SQLite/PostgreSQL product/read-model state and embedded schema migrations for sessions, jobs, projections, global-memory KV, delivery outbox rows, and session-memory ingress/audit rows. Canonical session-memory records live in the public Badger adapter.
- `sessionmemory/app` and `internal/apps/balda/sessionmemoryapp`: own typed semantic processing versus Balda capture/redaction/outbox/worker wiring respectively.

Do not add extra Balda-local actor adapter packages or execution/delivery selector
layers around the runtime. The generic actor runtime lives in `github.com/baldaworks/go-actorlayer`,
and Balda keeps product policy in Balda.

## Startup Order (Required)

Balda startup order is strict:

1. Load one runtime + Balda config snapshot, resolve the selected database,
   open the shared state provider, and apply its embedded schema migrations.
2. Require completed legacy-user conversion and an active administrator before
   any listener or ingress becomes ready.
3. Start internal MCP, the runtime contribution catalog, and enabled portable
   session-memory infrastructure. Do not resolve or launch the selected chat
   provider.
4. Start session/mailbox and durable actor infrastructure: event projector,
   job-event outbox publisher, actor host, and scheduler.
5. Bind the shared Core API and callback listener over canonical state.
6. Start inbound webhooks and enabled channel ingress.
7. Send the readiness message best-effort to every confirmed direct-message
   binding of the active primary administrator through channel-owned resolvers.

The first agent-backed operation resolves and builds `balda.provider`. An empty
or unusable selection fails only that operation before session/job mutation;
Backoffice and channel control/delivery remain available for diagnosis and
repair.

One composition-root coordinator owns this order. Migration, readiness,
configuration, or registry errors fail before any ingress stage can become
ready. A readiness-recipient failure is isolated and cannot fail startup.
Shutdown runs stages in reverse, so ingress and Backoffice HTTP stop before the
actor/provider/MCP resources and shared state provider.

Internal MCP v1 scope is config + lifecycle plumbing; server implementations can be added incrementally.
