# Runtime Contract

Owner: Balda maintainers  
Status: active

## Invariants

- A session's generated channel declaration comes from its authenticated locator.
  A runtime without a bound channel must not guess a transport. State migrations
  repair the generated channel/session header in retained Codex ACP metadata
  using canonical session metadata, preserving provider session identity,
  capability pins, conversation events and all later user/provider instructions.
  SQLite repair inspects the runtime schema first and preserves older placeholder
  tables that have no persisted ACP state.
- ACP v3 uses the runtime agent name to select its own session state in
  `acp_session_v3`. Existing local provider names and pool member identities
  remain stable. The first turn after a [v2 upgrade](../reference/database.md#upgrading-acp-sessions-to-v3)
  creates a fresh ACP conversation while retaining ADK history and the
  original provider binding. Model inspection alone never sends a prompt.
- Managed [provider bindings](adr/0002-backoffice-managed-runtime-providers.md)
  pin a revision. Local revisions use formats 1, 3 and 5. Remote ACP presets
  use formats 2, 4, 6 and 7 and require a public
  `ssh_connection_id` in the revision definition. Sessions retain only the
  provider and revision identities. Changing a connection assignment creates
  a new revision. Existing sessions keep the original endpoint and become
  unavailable if that endpoint has been retired.
  Automatic recovery with current defaults stays local on both sides. Core
  checks the saved revision and the selected graph before a fresh start.
  A legacy session with no binding cannot inherit an SSH default.
- `providers.Compiled.SSH` requires the exact provider ID. A remote graph
  has one agent and no local launch recipe. It cannot join a pool or a
  fallback chain. Configured and local providers never infer SSH access from
  an ID or a driver name. Invalid transport data fails before agent launch.
  See [SSH key protection and retention](application-encryption.md#ssh-connection-keys).
- Core uses `sshtransport.Client` for SSH. Each login checks the pinned
  SHA256 host key before user authentication. An explicit connection check
  takes at most ten seconds and runs no command. It does not test ACP.
  [Core administration](../reference/backoffice.md#ssh-connections) checks
  `ManageProviders` before SSH access. One runtime-wide limit applies to
  all administrators and service accounts. The administration port exposes
  public connection data, versioned mutations and explicit login checks.
  It gives the HTTP layer no signer, agent dialer or raw stored record.
- To prepare remote ACP, discover the login directory with `pwd -P` and
  disconnect. Accept a single absolute UTF-8 POSIX path of at most 4096
  bytes followed by LF. Preserve spaces. On each dial, log in again and
  confirm the same physical path before requesting a second SSH channel for
  the [ACP preset](../reference/configuration.md#remote-acp-providers).
  Format 7 selects the runtime npx preset with optional session settings.
  Formats 2 and 4 retain their original PATH lookup. Format 6 pins an
  installed executable name or path. No existing revisions are rewritten.
  Discovery and chat use the same launch arguments. Validate the registry
  identifier and quote the absolute executable path as one shell argument.
  An equal path on another host does not establish project workspace access.
- The caller bounds preparation and dial with its opening context. After
  handoff the ACP owner must close the stream, including after EOF. Close
  interrupts both directions and waits for the SSH session. SSH stderr is
  drained separately and discarded. No automatic retry, forwarding, PTY,
  local SSH executable or file transfer is involved.
- Remote ACP is lazy. A catalog pin, a prepared agent, a restored session,
  an inactive status check and a local reset require no SSH login. The first
  turn or model operation verifies the exact provider revision, connection,
  workspace and local policy. Directory discovery and the ACP handshake
  share one startup deadline. A successful stream lives until disconnect or
  runtime close. Reconnection on the next explicit operation uses the last
  confirmed model. A failed prompt is never replayed by this adapter.
- The ADK owner name for SSH encodes the provider ID, revision ID and
  connection ID. Session control and turns read the remote directory through
  an ADK session view. The persisted local working directory remains unchanged.
  A new owner can recover its own parked ACP session ID. Foreign instructions
  and arbitrary ACP metadata never become remote session settings.
- Session preparation propagates project mode and any retained branch to
  both provider switch candidates and to cold admission and recovery.
  The SSH product also checks the ADK session branch before every operation.
  After workspace mode is disabled, a retained project may only open in
  its original directory when it matches the configured working directory.
  A different checkout requires restoring workspace mode. Balda preserves
  its history and files until then.
  A working directory alone does not imply a project. A product that cannot
  fast-forward can declare this without opening a connection for inspection.
- SSH model control treats a sequence of ADK archive activation receipts from
  the same epoch as zero turns. Each receipt is checked independently.
  The system event must have no content. Its invocation must match the ready
  token. The last receipt must match ADK state. Each delta must contain
  exactly the committed epoch, token and binding.
  The binding must match the user, stable session and epoch.
  Missing or inconsistent evidence leaves the history visible. This view
  never modifies stored events. Local model control keeps the full history.
- `catalogapp` uses the `hookcmd` event contract to recognize tool hooks
  in a retained snapshot. The native hook service also checks live policy
  before opening or reusing the remote client. The network adapter never
  receives a hook definition.
- The SSH factory keeps Balda permission review and receives only the chosen
  driver and its dialer. It has no local command, credential environment, MCP
  registry or tool plugin. Core rejects mandatory local policy and project
  worktrees before SSH access. See [remote tool and instruction policy](../reference/configuration.md#remote-acp-providers).
- Startup order stays strict: config -> bundled MCP -> runtime contribution catalog reconstruction -> session/mailbox and durable actor infrastructure -> scheduler -> checked shared HTTP listener -> enabled channel transports -> best-effort readiness notification. The selected agent provider is resolved and built only by the first provider-backed operation. Shutdown runs started lifecycle stages in reverse.
- Base startup is provider-independent. An empty selection or an unusable
  Backoffice-managed selection does not prevent Backoffice, channel delivery,
  bindings, provider repair, or other non-agent surfaces from becoming ready.
  Agent turns and GoalKeeper resolve provider availability before durable
  session/job mutation, return a bounded fixed unavailable result on failure,
  and never invent a fallback provider.
- After enabled transports start, `startupnotifyapp` selects confirmed bindings
  of the active primary administrator and asks each channel adapter for a DM
  locator. It sends one readiness message per eligible binding in deterministic
  order. Resolution and delivery are best-effort per binding, log only bounded
  identity/outcome metadata, and neither create an agent session nor resolve a
  provider.
- The shared HTTP listener binds `balda.http.listen_addr` once after Backoffice, generic webhook, and enabled gateway handlers are prepared. `httpfx` reserves `<base_path>/backoffice`, `<base_path>/webhooks`, and `<base_path>/gateway`, rejects conflicting handler registrations before binding, and forwards each request to its owning handler without replacing browser, webhook, or transport authorization. Transport callbacks use canonical `/gateway` paths. Every generic webhook, whether configured or managed, uses its immutable name as the slug at `<base_path>/webhooks/<name>`; route definitions store no path. `webhookapp` selects by canonical slug and rejects unknown, disabled or archived names before admission. Changing the shared prefix moves every generic callback address after restart without changing its durable identity, secret verifier or history.
- Scheduler startup reconciles only config-owned recurring definitions; managed definitions survive restart. A source ID collision fails startup. Due and manual runs have separate durable keys and preserve their exact definition snapshots; manual runs do not advance the cron cursor.
- Global explicit fact memory has one process-shared Store for UI, MCP and actor
  writers. The `memory` owner serializes ordered writes; `state` atomically
  fences administrator mutations with current browser authority, the global
  version and a body-free audit event in the existing app-KV record. Stable fact
  IDs retain their creation version across edits, and later IDs are not reused.
  Runtime snapshots preserve content, version and update timestamp through
  composition adapters. A changed timestamp refreshes the complete current
  facts on the next active/restored turn; an initialized empty record sends an
  explicit superseding empty boundary. Final deletion never triggers file
  reimport, session reset or conversation-history deletion. Historical prompts
  remain historical data. This contract does not extend to concurrent writers
  from multiple Balda processes sharing one database.
- Both hosted and ACP provider shells retain every selected exact MCP revision,
  independently of availability. `catalogapp` owns targeting and local current
  authorization recovery metadata; `mcpruntime` owns complete configuration
  leases, revision drain and supervised Balda stdio. `mcpfx` owns concrete SDK,
  registry and process adapters; `mcpbridge` owns private fixed-upstream credential
  transport. Runtime policy imports no SDK or credential implementation.
  HTTP/SSE startup/publication/inventory perform no upstream discovery and no
  idle retries. Native MCP discovery returns within 10 seconds and calls/reconnect
  within 120 seconds; each ACP `session/new` or `session/resume` attachment RPC
  remains bounded to 10 seconds, earlier caller deadlines winning. Owned SDK
  cleanup remains retained after caller return.
  Local structural/protection errors fail the exact operation; availability
  never filters acquisition. Normal invocation and equal-binding retry preserve
  snapshot, history, revision and provider identity without remote discovery.
  Failed ADK session restore follows the fresh-session fallback below.
- Balda owns the app-scoped ACP startup budget through
  `balda.acp_startup_timeout` / `BALDA_ACP_STARTUP_TIMEOUT`, default `60s`.
  Configuration validation precedes provider, bundled MCP, and ingress side
  effects; the resolved positive duration reaches direct, scoped, and goal
  runtime factories. This budget covers gate waiting, process launch, and
  ACP `initialize`, with earlier caller deadlines, cancellation, and shutdown
  winning. Launch remains invocation-lazy, including after metadata-only
  restore. A successfully initialized process survives the startup deadline
  and completed turn context until owner close; this is not a prompt or overall
  turn timeout. Restart adopts changed configuration without repinning saved
  capabilities, changing provider identity, or resetting conversation history.
  Startup failure cleanup allows 200ms graceful exit, then kills the owned
  immediate child and waits up to 5 seconds independently of the startup budget.
  A cleanup timeout preserves the startup cause and retains the sole reaper
  until process wait completes; it does not guarantee an unkillable kernel task
  can be reaped or supervise a wrapper's descendant process group. See
  [ACP setting validation and precedence](../reference/configuration.md#acp-startup-timeout).
- Owned stdio workers are scheduled before startup advances and never join
  handshake readiness. Discovery is bounded to 10 seconds; process exit/failure retries
  after 1/2/4/8/16/30 seconds with a 60-second stable reset. Final reference drain/shutdown cancel
  workers and timers, stop with a 5-second graceful budget, force and retain reaping.
  Catalog discovery and provider-owned execution children remain distinct.
  Private bridge routes follow config leases and deny unbound OAuth before
  upstream I/O. Remote catalog health remains unobserved rather than claiming
  tool readiness. Existing ACP internal MCP behavior is provider-specific;
  genuine missing-session recovery is preserved without outage-driven recreation.
- `mcpmanage` owns explicit OAuth selection and scopes for remote connections.
  Native authorization prepares an immutable current revision; ordinary
  connection edits and candidate probes retain trusted authorization settings.
  `mcpbackofficeapp` composes creation and protocol start, returning the saved
  identity even if subsequent authorization start fails. Backoffice owns form
  intake and presentation through its consuming ports; it never selects grant
  identity or replaces retained session pins.
- Historical revision and authorization-binding identities are immutable, while
  installation grants retain their shared mutable generation policy. Explicit
  reauthorization can narrow that grant's scopes; incompatible historical scope
  requirements fail closed. Restoring sufficient authorization permits retained
  pins to use their original identity again, without rewriting the revision.
- Shutdown follows the exact reverse lifecycle order.
- The durable command runtime must be available before ingress accepts work.
- No runtime path executes user work without durable actor dispatch acceptance.
- The single producer-local command outbox preserves durable admission order
  with a persisted sequence, independently of wall-clock adjustments. The
  existing admission mutex serializes watermark allocation and pending writes;
  the watermark commits before the pending row, so failed admissions may leave
  gaps but cannot reuse an accepted order value. Duplicates and publication
  retries retain the original sequence across restart. Older unsequenced
  pending rows drain first in their existing timestamp order. Actual creation,
  retry and expiry timestamps remain wall time. This does not support multiple
  active outbox owners sharing one database.

- `SessionActor` owns conversational enqueue. Bounded transport-neutral runtime-control application services may admit model changes and lifetime replacements to the same `TurnDispatcher`; `sessionturn` remains the only queued-turn restoration use case. `session.Manager` owns lifecycle state and never enqueues work.
- `TurnDispatcher` is the authoritative per-session mailbox and the sole owner of current-turn state. Its read-only current-turn lookup exposes a copied session/requester identity while the turn runs; bundled MCP progress combines that identity with the independently authenticated session binding and keeps no second active-turn registry. Canceling a session resolves every dropped completion (including constituent steering waiters) with `context.Canceled` and cancels the active turn.
- Coalesced steering messages retain individual constituent completion channels; constituent envelopes remain unacknowledged to durable transport until batch execution finishes, fails, or cancels.
- Pre-execution process restart safely replays unacknowledged envelopes. Pending and running batches deduplicate constituents by stable identity (`DedupeKey` / message ID), attaching duplicate arrivals as waiters without duplicate text fragments. Transport delivery interruptions remain retryable rather than falsely settled.
- SQLite does not own command selection, claim, retry, or wakeup semantics.
- Runtime boundaries are strict and explicit: ingress publishes through actorlayer transport dispatcher contracts, actor execution and delivery settlement flow through `github.com/baldaworks/go-actorlayer`, and concrete transport policy stays in Balda's NATS adapter.
- Balda owns queue, retry exhaustion, dead-letter side effects, projection writes, and command visibility telemetry.
- Conversational preparation and unhandled provider/executor failures retain the normal retry policy. On terminal failure, delivery-enabled human turns enqueue one bounded generic notice to the exact originating locator before settlement, even when provider execution or progress has already started. The delivery uses the persistent outbox and a stable inbound-envelope identity across retries and restarts, with causation/correlation metadata linking the notice to that inbound work; internal causes never become notice text. Cancellation and silent turns remain excluded, and private jobs retain their existing reporting policies. A normal final response counts as handled only after successful delivery-command publication, before later fallible bookkeeping; a subsequent conversational bookkeeping failure settles without another provider attempt or generic notice. A final event or failed final publication alone does not count as handled. Failure to publish the terminal notice follows the existing bounded runtime settlement policy and does not guarantee eventual notification acceptance after exhaustion. Accepted notices retain durable delivery replay; an ambiguous external send remains subject to the existing no-automatic-resend policy.
- Runtime diagnostics expose only structural settlement metadata. Retry/dead-letter reasons are bounded outcome and error-class codes; command DLQ records retain identity, routing, source metadata, payload size, and SHA-256, but never the original payload, provider error body, header values, credentials, or capability URLs.
- Balda keeps that ownership inside explicit app layers: `actorcmd` owns the canonical wire taxonomy; `execution` owns runtime policy and re-exports that taxonomy as the runtime-facing compatibility facade; `jobs` owns durable job state, event outbox, and projections; `actors` owns product behavior; `actorsfx` owns actor composition and Fx wiring; `runtimecatalog` owns immutable compilation and bounded reads; `catalogapp` owns catalog lifecycle and consumer adapters; `sessionturn` owns queued-turn restoration; `internalmcp` owns bundled MCP lifecycle; `handlers` owns ingress normalization and publication; and `handlersfx` binds ingress-owned ports to concrete provider runtimes.
- `agent` owns provider-backed runtime construction, root runtime prompt/session-state bootstrap, isolated goal runtime preparation, runtime-adjacent workspace support, and adaptation of ADK-facing permission callbacks into provider-neutral Balda contracts. It does not own session lifecycle semantics, queued-turn orchestration, or permission policy.
- `permissions` owns provider-neutral agent permission policy and interactive review orchestration; provider protocol types stay below the `agent` adapter boundary.
- `sessionturnapp` requires a provider `TurnComplete` event for successful turn
  completion. A closed stream without it returns an execution error, including
  after partial text; partial text is not published as a final reply or captured
  as a completed turn. The existing actor retry and terminal-failure delivery
  policy handles that error. If the request context was canceled or expired,
  its context error is preserved. This does not impose a timeout on active turns.
- An indeterminate ACP conversation attachment is a completed failed provider
  outcome. The provider retains its pending-creation fence and emits one bounded
  failed final with session-scoped metadata; the existing generic executor and
  actor settle it after final-delivery command acceptance, without provider
  retries or pool substitution. A later ordinary turn, including after restart,
  returns the same protected outcome without launching or attaching again.
  Publication failure still follows generic retry policy; the retained fence
  prevents another remote creation. Caller cancellation and shutdown remain
  context errors, and incomplete streams and genuinely transient failures keep
  their existing retry behavior. Explicit `/reset` or `/new` starts a fresh local
  lifetime through the existing FIFO boundary; it does not confirm deletion of
  remote provider history or guarantee later provider availability. The initial
  attachment timeout cause remains unknown.
- `sessionturnapp` records failed ADK tool responses with redacted error metadata and never logs raw tool arguments or complete tool responses.
- `github.com/baldaworks/go-actorlayer` owns generic envelopes, retry/error helpers, runtime primitives, and transport-facing contracts, but does not make Balda-specific product policy decisions.
- CommandActor is an independently registered Balda product actor on
  `balda.v1.cmd.command`. Its lane key is the canonical session ID. Transports
  parse and whitelist commands; ingress resolves access and publishes; the
  actor routes only by canonical command name. Built-in handlers cover
  onboarding, administration, session information, session lifecycle/control,
  and automation. Declarative plugin aliases use one generic adapter to publish
  a revision-pinned normal session turn; plugins cannot register native
  handlers. See [Command architecture and runtime internals](../reference/command-runtime.md).
- Delivery boundaries are explicit: `deliverycmd` owns transport-neutral delivery contracts, `deliveryfmt` owns the immutable format registry and transport-capability routing, `deliveryfx` supplies process-local formatter registrations, `locatorref` owns public locator parsing/formatting, and `channel/*` owns concrete provider delivery and transport-local presentation behavior behind DI boundaries.
- Channel transport boundaries are explicit: `internal/apps/balda/channel/*` packages (`telegram`, `zulip`, `slackagent`) own provider-specific transport carriers and presentation, exporting narrow ports (`InboundHandler`, `InboundProcessor`). Composition and DI wiring are isolated in composition roots (`telegramfx`, `zulipfx`, `slackagentfx`, `handlersfx`) which bind ingress, session, and application services without leaking application domain policy into transport packages.
- Presentation routing is explicit: model-authored text stays on the prompt-formatting path, while system-authored service messages use typed structured message contracts with deterministic per-transport renderers. Where those structured messages are durable/runtime-facing contracts, their schema identity belongs in AsyncAPI rather than in channel formatter registrations.
- Slackagent behavior lives in a dedicated `slackagent` path with its own ingress and response contracts. `internal/apps/balda/channel/slackagent` owns the channel boundary, and `internal/apps/balda/channel/slackagent/slackagentfx` is the composition/DI boundary exported to the rest of the app. See [Slackagent mode](slack-agent-mode.md).
- Session boundaries are explicit: `session` owns create/restore/reset/lifecycle semantics and may consume shared delivery contracts, but it must not become the home of transport delivery contract types.
- Ordinary conversational intake consumes one shared session preparation adapter
  through the consuming service's `SessionPreparer` port. Telegram, Zulip,
  Slack and Mattermost handlers do not choose create versus restore. `chatfx`
  projects the same preparation into the existing conversational ports;
  transport presentation receives neutral activation/identity/notice values,
  never an ADK session or runner. Authorization precedes preparation; the
  prepared snapshot is available before explicit skill pinning and durable
  publication. A preparation error retains its normal retry classification.
- `session.Manager.EnsureSession` returns an active session, otherwise restores
  saved metadata, otherwise creates only when metadata is absent. Saved locator,
  session ID, user, label and snapshot are authoritative. It serializes
  preparation and publication under the canonical session operation lock and
  shares the exact-restore/fresh-fallback path with restore-only
  `RestoreSession`. Explicit `CreateSession` remains the fresh-creation path for
  reset/topic commands; private runs retain their own lifecycle.

- Each session persists one runtime catalog snapshot before exposure. Command
  lookup and skill metadata/selection use that exact snapshot; MCP identities
  are supplied only when the ADK session runtime is created or restored. Every
  turn reuses `TopicSession`'s runner. Restore first validates the persisted
  metadata, active status, and locator identity; those validation failures
  remain errors. It then binds the exact persisted snapshot and opens and
  validates the existing ADK session. Failure to bind that snapshot or
  open/validate that session, except caller cancellation or shutdown,
  automatically attempts a fresh ADK session at the same validated locator with
  current eligible capabilities. The fallback uses the stable ADK session ID,
  applies the rotation boundary, replaces the old ADK session with
  Delete/Create, and therefore clears its prior ADK state and history. Balda
  persists the current snapshot before exposing the replacement; any fallback
  failure remains an error. `/reset` remains a separate explicit action that
  selects current eligible application/workspace catalog capabilities when the
  existing FIFO replacement callback runs after prior work. It freezes one target
  in the existing operation journal before candidate construction. Retry/restart
  reuses that target, and terminal duplicates read its existing receipt. Exact
  provider binding/configuration/reasoning, requested model preference and workspace
  remain unchanged. Source and target snapshots have independent epoch/readiness
  fences; preparation performs no provider RPC or MCP network discovery.
- Provider-open Goose migrations mark configured MCP descriptors from before
  provider targeting. Before ingress, catalog startup verifies marked pins against
  the host declaration (identity, transport, structural revision and binding key
  names). Historical secret values were never stored. Migration binds the values
  available at upgrade and freezes the configured provider selections.
  It writes new content-addressed snapshots and moves session references and
  nonterminal operation targets together in one database transaction. The original
  snapshots, terminal receipts, ADK history and generation numbers are preserved.
  A completion key is written only after commit. Retrying after interruption is
  safe. Normal launches resolve only exact revisions.
  Back up state and retain the matching host configuration before upgrading.
  When a marked definition is unavailable the entire affected snapshot stays
  pinned, and startup logs the deferred count. Unrelated snapshots migrate.
  Restore the matching server definition and restart to retry. Until then exact
  restore remains unavailable for that snapshot. Rollback requires the pre-upgrade database backup.
  An incomplete ADK session can still trigger the ordinary fresh-session fallback
  during a later restore.
- Adapter boundaries are explicit: transport/use-case integrations should prefer package-local ports with composition-root adapters instead of reaching directly into concrete runtime or transport implementations.
- Ingress construction is fail-fast: formatting/registry validation and all downstream runtime dependencies must resolve before any ingress lifecycle stage can accept work.
- Telegram polling settlement is explicit: the provider-owned offset boundary advances only after accepted or terminal event processing; retryable handler outcomes preserve the previous offset for stable-ID replay, while webhook settlement remains request-local.
- A new webhook request freezes any selected report locator in an admission row before durable JobActor publication. It executes in a new transient `wh-` session, never in the report recipient's session. JobActor replays interrupted SessionActor publication under the same identity. The SessionActor turn claims its durable job immediately before provider invocation; a later replay cannot repeat provider side effects even after broker deduplication expires. A crash after the claim without durable output has an indeterminate outcome and terminates with a bounded failure rather than restarting provider execution. Only final output is delivered, and terminal cleanup retains job input/output while removing the private session.
- A recurring schedule definition retains its optional report reference. Cron and manual admission freeze a concrete locator in the run snapshot before publication. A missing alias fails the run and advances only the selected cron slot; it does not pause the definition. Retries and final delivery do not reread the alias.

## Boundary contract

- Local actorlayer core:
  - Typed command envelopes and actor keys.
  - Per-key deterministic lanes.
  - Delivery lifecycle hooks (accept/running/in_progress/acked/retry/deadletter/noop).
  - Actor dispatch and state transition primitives, including the dispatch runtime that owns address resolution and lane execution.
  - Transport-facing interfaces for dispatch, event publication/consumption, and draining.
  - No Balda provider selection, queue runtime, Telegram, MCP, or job projection policy.

- Balda integration layer (policy owner):
  - Product actor implementations in `internal/apps/balda/actors` and wire contracts in leaf package `internal/apps/balda/actorcmd`.
  - Telegram, Slackagent, Zulip, webhook, and scheduler ingress publish commands and do not register product actors. Conversational intake lives in `internal/apps/balda/chatapp`, webhook ingress in `channel/webhook` and `webhookapp`, and command ingress in `commandfx`. Concrete provider bindings live in `internal/apps/balda/handlersfx`.
  - Concrete transport adapter semantics: command stream, ack/nak/term behavior, heartbeats, in-progress redelivery, exposed upward only as actorlayer source/delivery and small Balda-facing dispatch/event interfaces.
  - Retry strategy and classification, dead-letter promotion logic, and DLQ reporting.
  - Job state in `execution_jobs`, transactional event publication intent in `execution_job_event_outbox`, and idempotent history projections in `execution_job_events`.
  - Internal command visibility backed by logs and tooling.
  - Mapping between policy metadata (`chat_id`, `topic_id`, `goal_id`, `attempt`) and actor-level envelopes.
  - The single app-scoped provider runtime selected by `balda.provider`.

- Internal Balda runtime decomposition:
  - `host.go`: host loop and dispatch-runtime wiring.
  - `lane_policy.go`: Balda actor addressing and lane-key policy.
  - `heartbeat.go`: Balda heartbeat cadence and in-progress visibility publication.
  - `deadletter.go`: Balda retry-exhaustion and job dead-letter side effects.
  - `delivery_wrapper.go`: Balda delivery wrapping and envelope-context attachment.

- Boundary obligations:
  - Actor definitions and actor state must not select or branch on provider IDs.
  - Provider-specific types stay outside actorlayer-facing contracts.
  - Transport settlement is hidden behind actorlayer delivery methods and exposes the same lifecycle outcomes regardless of command kind.
  - Shared transport-neutral types must live in dedicated contract packages, not inside concrete adapter packages.
  - Concrete transport adapters must not import application lifecycle/use-case packages just to reuse locator/profile/progress types.
  - Transport-specific rendering, prompt injection, and provider correlation rules must stay inside the owning `channel/*` subtree rather than in shared application presentation packages.
  - Outer packages must not import `channel` implementation subpackages directly; composition should flow through root channel contracts and explicit DI modules such as `slackagentfx`.
  - Public locator parsing/formatting must not require importing concrete transport adapter packages.
  - Bundled session MCP tools reconstruct canonical provider address JSON from `channel_type` and `address_key`; callers do not need to supply compatibility `address_json`.

## Related tests

- `internal/apps/balda/execution/config_test.go`
- `internal/apps/balda/eventbus/config_test.go`
- `internal/apps/balda/application_lifecycle_test.go`
- `internal/apps/balda/application_lifecycle_integration_test.go`
- `internal/apps/balda/application_mcp_startup_e2e_test.go`
- `internal/apps/balda/actors/turn_dispatcher_test.go`
- `internal/apps/balda/jobs/service_integration_test.go`

## Related packages

- `internal/apps/balda`
- `internal/apps/balda/actors`
- `internal/apps/balda/actorcmd`
- `internal/apps/balda/chatapp`
- `internal/apps/balda/channel/webhook`
- `internal/apps/balda/webhookapp`
- `internal/apps/balda/commandfx`
- `internal/apps/balda/handlersfx`
- `internal/apps/balda/sessionturn`
- `internal/apps/balda/internalmcp`
- `internal/apps/balda/execution`
- `internal/apps/balda/jobs`
- `internal/apps/balda/eventbus`

## Update triggers

- Runtime startup wiring changes.
- Any command execution path change.
- New config keys that affect transport or execution mode.

A first explicit skill command can be pinned to the application catalog before
lazy session creation derives an effective application-plus-workspace catalog.
The turn loader accepts that direct parent selection only when the session
retains the identical skill descriptor and revision. It reads the original
retained content; unrelated snapshots, changed descriptors, missing archives,
and refreshed revisions fail closed. The session runtime itself stays pinned.
