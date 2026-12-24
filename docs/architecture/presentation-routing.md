# Presentation routing for model text and structured service messages

Owner: Balda maintainers  
Status: active

## Context

Balda has two different classes of outgoing messages.

First, there is model-authored conversational text. This includes ordinary answers, explanations, summaries, and other text whose final form depends heavily on the destination channel. For this class, prompt injection is necessary because the model must adapt its output to channel-specific formatting constraints.

Second, there are system-authored service messages such as permission requests, permission results, progress updates, questions, job results, and other control/status messages. These messages already have exact semantics before rendering. Their meaning should not depend on model phrasing, and they need deterministic presentation.

At the same time, Balda already has a formatter registry per integration, and it also has structured I/O for some service messages. The missing piece is a single routing model that explains how these two mechanisms coexist without collapsing into either a universal message AST or an all-prompt design.

## Decision

Balda will use two presentation paths under one registry model.

### 1. Model-authored text uses formatter prompt injection

For model-authored text, integrations may contribute formatting instructions through formatter prompt injection. These instructions are channel-specific writing constraints, not semantic contracts.

Examples:

- preferred markdown mode
- paragraph style
- formatting limitations
- channel-specific output conventions

This path is used for conversational and free-form model output.

### 2. System-authored service messages use typed structured rendering

For system-authored service/control messages, Balda will use typed structured messages with deterministic renderers. These messages must not be routed through model formatting.

Examples:

- permission request
- permission result
- progress update
- question prompt
- job result
- error/status message

This path is used when the system already owns the exact message semantics.

### 3. Structured service messages are defined as contract message types

Structured service messages must be identified by stable contract message types and versioned schemas. These contracts belong in AsyncAPI when they are part of an inter-component or runtime message contract.

Examples:

- `balda.permission.request.v1`
- `balda.permission.result.v1`
- `balda.progress.update.v1`
- `balda.question.request.v1`
- `balda.job.result.v1`
- `balda.locator.response.v1`

Channel-specific rendering details do not belong in AsyncAPI.

### 4. Presentation registry resolves by integration and message type

The formatter/renderer registry will resolve presentation handlers by:

- integration
- message type

Not just by integration alone.

This allows one integration to register:

- a prompt formatter for model text
- structured renderers for specific service message types

### 5. The registry supports both prompt and structured handlers

Each integration may register handlers per message type for one or both of:

- prompt contribution
- structured rendering

Prompt contribution is primarily for model-authored text.
Structured rendering is for system-authored messages.

### 6. Message type must be tied to typed payload descriptors

Structured message payloads in Go should use typed descriptors so that message type and body cannot drift apart accidentally. Runtime envelopes should carry a typed descriptor rather than a free-form kind string.

## Consequences

### Positive

- Keeps prompt injection where it is necessary.
- Prevents service/control messages from being reinterpreted by the model.
- Gives structured messages stable contracts and versioning.
- Lets AsyncAPI serve as the source of truth for service message schemas.
- Avoids inventing a universal cross-channel message AST.
- Preserves per-integration flexibility for very different channel formats.

### Negative

- The registry becomes more explicit and more granular.
- Integrations must register handlers for multiple message types instead of one generic formatter.
- Some message classes now require contract maintenance and schema versioning.

### Operational implication

When adding a new outgoing message class, Balda must first decide whether it is:

- model-authored text, or
- system-authored structured output

If it is system-authored and semantically stable, it should receive:

- a contract message type
- a typed payload
- a structured renderer per integration as needed

If it is model-authored, it should stay on the prompt-formatting path.

## Worked flow: locator response

1. The concrete transport verifies its request, parses the command, and checks
   its explicit whitelist.
2. Ingress resolves access and publishes a neutral `commandcmd.Payload` to
   `balda.v1.cmd.command`, addressed by canonical session ID.
3. CommandActor selects the exact `locator` handler by name. No transport
   callback contains locator policy.
4. The handler obtains `<channel_type>:<address_key>` from `locatorref`, creates
   `locatorfmt.Response`, and asks `deliveryfmt.StructuredMessageRegistry` for
   the transport renderer.
5. The handler publishes one formatted delivery command with a stable dedupe
   key derived from the command operation.

```mermaid
flowchart LR
  T[transport parser + whitelist] --> I[ingress access check + publish]
  I --> C[CommandActor]
  C --> L[locator handler]
  L --> F[locatorref + locatorfmt]
  F --> R[transport structured renderer]
  R --> D[delivery actor]
```

The transport packages own markup renderers and registration. `locatorref` and
`locatorfmt` remain transport-neutral. `actors/command/locator` owns the
behavior; the removed `locatorapp` service is no longer part of the path.

`/status` follows the same structured path with the
`balda.status.response.v3` contract. Its handler combines epoch-fenced turn
snapshots with conversational waiting evidence and read-only active-runtime
auto state. Model diagnostics keep the durable requested preference separate
from a generation-valid active observation; absent attachment evidence remains
unknown. Telegram, Slack Agent, Zulip, and Mattermost own the final markup and
escaping. v1 and v2 renderer registrations remain for compatibility.

Successful `/model` and `/model <model-id>` responses follow the same structured
path under the `balda.model.response.v1` contract. Bare `/model` reads the
exact-session provider-neutral model-control snapshot read-only (lazily opening
the exact retained runtime on a cold session and reusing the existing runtime
when warm), maps available models in snapshot order with exact trimmed
active/requested markers, and bounds the listing to 64 entries. Successful
`/model <model-id>` results carry the live or replacement change outcome,
effective model, and replacement context-preserved note. Telegram, Slack Agent,
Mattermost, and Zulip own renderer markup, escaping, and deterministic output
bounds; missing or failing renderers fail closed with no plain-text success
fallback, while authorization, usage, and non-success responses stay plain.

Successful `/reset` and `/new` responses also use the session activation
contract. Fresh-lifetime publication returns the immutable public runtime
receipt, and the command handler resolves the channel renderer without reading
later mutable session or provider state. Bounded failure responses stay plain.

## Summary

Balda will keep prompt injection for channel-specific model text formatting, and use typed structured rendering for system-authored service messages. Structured service messages will be identified by stable contract types, with AsyncAPI as the schema source of truth where applicable. Presentation routing will be resolved by `(integration, message type)`.
