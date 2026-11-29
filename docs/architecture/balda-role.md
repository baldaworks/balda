# Balda Role

Product specification · 2026-11-29 · Beads `balda-z30v`

This document defines the first version of Balda Role. Implementation is pending.

## What an operator can do

Create `author` and `reviewer` in Backoffice. Give each role its own instructions and choose a provider from Balda's provider inventory. Open the author's conversation and ask it to hand off a review. The author can call `send("reviewer", "check beads 123")` and continue its turn. The operator can open the reviewer, see who sent the request, follow its work and read the response. The roles can use different providers.

A role has a stable identity and a unique address in a single Balda-wide namespace. Its definition, session identity, history and accepted mail survive a browser disconnect or Balda restart. The runtime may release an idle provider process and restore the bound session on demand. Incoming mail is the sole trigger for a new role turn. Opening a card, creating a role and restarting an idle installation leave it idle.

The first version covers standalone roles. Project membership is deferred. A later migration can assign all existing roles to `Default` while preserving addresses, session identities and message history. Flow and the execution of Callee workflows belong to a separate feature.

## Mailbox contract

| Operation | Observable result |
| --- | --- |
| `send(to, text)` | Resolves the recipient and returns a stable message ID once Balda has durably accepted the letter. The sender may continue immediately. An unknown address produces an error. |
| `receive()` | Returns the ordered letters assigned to the calling role's current turn. Each has an `id`, a `from` and its original `text`. Repeated reads within that turn return the same batch, including after another letter arrives. |

These are logical MCP operations. Balda derives the sending role and the receiving role/turn from the authenticated execution context. A human message submitted in Backoffice carries the authenticated operator's identity. Both entry points use the same admission and wake-up path. Reading a batch has no acknowledgement side effect. A role can reply to a particular correspondent with `send`; finishing its turn records the outcome in its own history.

Durable admission precedes a successful send receipt. A retry of the same admission uses its original message identity, including when publication succeeded but the caller lost the receipt. Two intentional letters with identical text have distinct IDs. History and the actor command must be recoverable under that identity if publication or projection fails partway.

## Turn boundary

1. Mail arriving for an idle role wakes its session. At the start of the turn the dispatcher freezes all pending letters for that role in recipient arrival order. This order is assigned at the receiving mailbox, independently of sender clocks.
2. While the provider works, new letters accumulate behind the running turn. The current turn continues with its frozen input. For example, if two authors write during the review, both letters appear together at the start of the next turn, with their individual senders and IDs.
3. Only one turn runs per role. Other roles can continue independently. When the current turn settles, pending mail wakes the next turn. With an empty mailbox the session goes idle.

## Fit with Balda's actor model

| Boundary | Existing behavior to reuse | Role-specific work |
| --- | --- | --- |
| Ingress and transport | Balda publishes durable session commands through actorlayer. JetStream owns redelivery. | Resolve the role address, authenticate the sender and publish a session command with the stable letter identity. |
| Session execution | `SessionActor` passes work to `TurnDispatcher`. Per-envelope runtime lanes let messages reach that dispatcher while a session is busy. | Deliver to the role's stable session. Add coalescing for all pending Role mail across senders. Existing chat steering matches requester and reply anchors and remains scoped to chat. |
| Provider binding | The provider service compiles a selected root and restores the graph captured in its binding. Ordinary sessions use the configured application root. | Create the role session from its chosen provider. Restore that exact binding and surface any restore failure. Keep provider selection local to the role. |
| Mailbox MCP and Backoffice | Product ports expose execution capabilities and Backoffice consumes application read/write ports. | MCP reads the current turn's frozen input. Backoffice manages roles, submits human mail and reads durable history. Storage owns definitions and read models. The session dispatcher remains the sole turn queue. |

A letter follows the direct conversational session path. Background execution and an asynchronous sender alone do not require an `execution_jobs` record. Actorlayer retains ownership of generic dispatch, acknowledgement and retry mechanics. The grouping rule and sender-visible mail history belong to Balda.

Existing contracts and implementations: [actor runtime](actor-runtime.md), [conversational turns](conversational-turns-and-jobs.md), [turn dispatcher](../../internal/apps/balda/actors/turn_dispatcher.go), [provider bindings](adr/0002-backoffice-managed-runtime-providers.md) and [provider service](../../internal/apps/balda/providers/service.go).

## Failure and recovery

Each constituent envelope stays unsettled while its batch is pending or running. The actor's classified outcome determines acknowledgement, bounded retry or terminal handling under the existing runtime policy. Calling `receive()` and displaying a message in Backoffice both leave settlement to the actor.

If Balda restarts before execution, the transport can redeliver unsettled letters individually. Their IDs survive, duplicate arrivals attach to pending/running work, and a recovered turn can have different batch boundaries. A durable completed outcome must identify its constituent letters so replay can skip completed work. A crash during provider execution can leave external tool effects ambiguous. Replaying letters does not imply exactly-once execution of arbitrary provider tools. Role sends require deduplication at their own admission boundary. See [reliability](reliability.md).

## Backoffice and acceptance

The role list exposes the address, selected provider and whether work is waiting or running. A role card shows its instructions, a message composer and a chronological history. An operator can distinguish a queued letter from one included in a turn, see the author and inspect the resulting response or failure. Visual design follows the Balda Backoffice Stitch project.

| Scenario | Expected observation |
| --- | --- |
| Create two roles on different providers, then send one a letter from the web | Both are initially idle. Only the recipient starts a turn, using its selected provider and showing the human sender. |
| During that turn send two letters from different roles, then call `receive()` again | The current batch stays fixed. One subsequent turn sees both letters, in order, with distinct IDs and senders. |
| Send a reply from the reviewer and close the browser | The addressed role receives the reply. Reopening either card shows its history. Viewing a card starts no work. |
| Restart with queued mail and redeliver a constituent | The role identity and provider binding survive. Pending mail is recoverable by ID and appears once in a batch. Already completed letters are skipped on replay. |
| Inject a retryable delivery interruption, then a permanent failure in a separate run | Unsettled work follows actor retry policy. The terminal case is visible to the operator. Reading either batch never marks execution successful. |

Two product decisions remain open: which Backoffice users may manage or message roles, and how an explicit provider change should affect an existing role's session context. The first-version contract above covers provider selection at creation and exact restoration thereafter.
