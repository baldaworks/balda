# ADR 0002: Backoffice-managed runtime providers

- Status: Accepted
- Date: 2026-10-17
- Last reviewed: 2026-10-28
- Owners: Balda maintainers
- Decision scope: managed provider definitions, protected values, session binding, and restore
- Depends on: ADR 0003, YAML-first provider driver registry
- Supersedes: none
- Approval: Prism Story `balda-2pss`, Human gate approved 2026-10-19

## Context

Balda reads providers from `runtime.providers` and selects the root with
`balda.provider`. Providers may be hosted, ACP-backed, or ordered pools.
Operators currently edit YAML and restart Balda to change them.

Backoffice should manage an additional set of definitions without breaking
YAML. Changes apply to new sessions; active sessions keep their selected graph.
The local-lifetime `/reset` and `/new` operations preserve that exact graph,
including configuration and reasoning, separately from current catalog selection.
Their queued FIFO boundary may adopt current MCP, skills, commands and enabled
plugin contributions for the same workspace; it does not select newer provider
revisions or clear the requested model override.

ADR 0003 defines the runtime driver registry and YAML normalization. This
decision adds only the persistence, encryption, and session binding needed for
managed providers. The approved amendment in `balda-cjue` permits an explicit
short-lived ACP connection for discovery. Agent sign-in, auth home management,
artifact retention and arbitrary shell commands remain outside this decision.

## Original implementation (October 2026)

This decision was approved and implemented on 2026-10-19 through Prism Story
`balda-2pss`.

- [`go.mod`](../../../core/go.mod) pins `github.com/baldaworks/runtime/v2` v2.7.0,
  whose driver descriptors expose the contract versions stored by managed
  revisions.
- [`internal/apps/balda/providers`](../../../core/internal/apps/balda/providers)
  reconciles configured and managed sources, validates mutations, compiles
  exact bindings, and restores their revisions.
- [`internal/apps/balda/secrets`](../../../core/internal/apps/balda/secrets) is the
  shared AES-GCM boundary used by managed providers and MCP management with
  separate AAD domains.
- SQLite migration 67 and PostgreSQL migration 32 add provider state,
  immutable revisions, the global state version, audit writes, and the inline
  session provider binding.
- [`internal/apps/backoffice/providers.go`](../../../core/internal/apps/backoffice/providers.go)
  exposes the administrator Providers inventory and lifecycle actions through
  the existing SSR/HTMX UI contract.

The deferred decisions at the end of this record remain outside the
implementation.

## Decision

### 1. Use one namespace with two sources

| Source | Storage | Backoffice |
| --- | --- | --- |
| `configured` | Effective `runtime.providers` | redacted, read-only |
| `managed` | Shared SQLite or PostgreSQL state | create, edit, enable, disable, delete |

Provider IDs are immutable and share one namespace. A configured and managed
provider with the same ID is an error. Balda never chooses a source by
precedence.

`balda.provider` remains configuration-owned and may reference either source.
Moving a definition between sources uses a new provider ID.

YAML-only installations keep their current behavior. Balda does not copy YAML
providers into the database.

### 2. Store immutable managed revisions

Each managed edit creates an immutable revision. A provider record contains its
stable ID, current revision ID, and enabled/deleted state. One global
`provider_state_version` changes with every managed mutation and is the only
optimistic token because each mutation validates the complete graph.

One revision contains:

- canonical driver type and driver contract version;
- storage format version;
- a persisted public `ProviderDefinition`;
- encrypted protected values, when present;
- immutable identity values;
- ordered pool member IDs;
- a server-computed indication of whether Balda-controlled execution inputs are
  reproducible.

`ProviderDefinition` is a small storage envelope, not a second driver model. It
contains the public typed configuration with protected fields absent, the
presence state of other protected fields, and the names of protected environment
fields. The encrypted payload contains their values. Balda reconstructs a
complete `agentconfig.Config` from the envelope and payload before asking the
runtime driver to validate and normalize it. This preserves the difference
between an absent environment value and an explicitly empty value without
exposing either one.

The runtime `DriverDescriptor` gains one `ContractVersion`. Balda uses the
runtime registry for canonical type, validation, normalization, and
`immutable_identity_fields`; it does not add a second driver registry.

Changing an immutable field requires a new provider ID. For ACP this includes
canonical type and `registry_id`. Managed forms reject explicit `cmd`. An installed
binary can be selected by preset name on PATH or by absolute path to that
executable. Custom ACP requires an operator-listed executable on Core.
Probes bind the binary selection to the host and provider revision. A change
of host or executable requires reconnection or an explicit reset when
selections are pinned.

Managed Registry ACP may remain floating. Such a revision is valid but marked
non-reproducible until a future artifact contract retains exact bytes.

### 3. Encrypt managed values with the application key

Balda moves the existing AES-GCM primitive behind an application-scoped
`SecretProtector` with narrow `Seal` and `Open` operations. MCP and provider
management use the same deployment key with different AAD domains. The existing
MCP credential-key setting remains the key source in this increment, so current
encrypted MCP data needs no migration or re-encryption.

Managed API keys and every managed ACP `env` value are write-only protected
values. Public definitions contain only environment names and presence
information.

One encrypted payload belongs to one provider revision. Its AAD binds:

```text
managed-provider-revision-v1
provider_id
revision_id
```

`revision_id` is an opaque generated identifier. Balda allocates it before
sealing the payload; it is not a digest of either plaintext or ciphertext.

Changing a protected value creates a new revision and reseals the payload.
Plaintext never enters HTML, logs, audit records, revision IDs, session state,
or errors.

The key is optional for YAML-only installations and managed definitions without
protected values. A protected revision cannot be created or opened without the
matching key. Operators back up the key with the database. Key rotation is
deferred.

Configured provider secrets remain external deployment input. Balda neither
copies nor fingerprints them.

### 4. Resolve managed state directly from the database

There is no provider publication layer, in-memory provider catalog generation,
or activation intent.

A managed mutation:

1. reads `provider_state_version`;
2. validates the complete candidate graph;
3. atomically commits the revision or lifecycle state, audit record, and
   incremented state version using optimistic compare-and-swap.

The mutation conflicts if another provider mutation changed the version.
SQLite and PostgreSQL commit either the complete valid graph change or nothing.

A new session reads configured providers plus one consistent committed managed
state and compiles its graph. The state store exposes one `ReadProviderState`
operation that returns the state version, provider records, and referenced
revisions from one logical database snapshot. Each backend may implement that
contract with an appropriate transaction isolation level or a version-checked
retry; callers cannot assemble a state from unrelated reads.

Mutation validation uses the same state version later supplied to the
compare-and-swap. The database remains authoritative; this increment adds no
provider cache or invalidation mechanism.

### 5. Persist the provider graph with the session

Provider revisions are not runtimecatalog contributions. Runtimecatalog keeps
ownership of commands, hooks, skills, and MCP.

The session stores a `ProviderBinding` value beside its catalog snapshot:

```text
ProviderBinding
  root_provider_id
  ordered entries:
    provider_id
    source
    revision_id
```

Managed entries reference immutable database revisions. Configured entries
reference the current configured provider by ID and a canonical public-definition
revision. That revision includes environment names and `inherit_env`, but
excludes the API key and all environment values. Configured API keys and
environment values remain external and unpinned, including explicitly empty
values.

The graph compiler preserves pool order and rejects missing or disabled
providers, empty IDs or pools, cycles, duplicate members, source collisions,
unavailable driver contracts or protected values, identity violations, and
invalid runtime definitions.

Session creation persists `ProviderBinding` and the independent catalog
snapshot ID together in the same session-state row and atomic upsert before
exposure. A session cannot commit one pin without the other. No binding table or
binding ID is introduced.

Managed revisions and tombstones are retained indefinitely in this increment.
Physical purge and revision rollback are deferred.

### 6. Build runtimes from the binding

Runtime construction loads the exact managed revisions named by the binding,
decrypts protected values only at build time, reconstructs typed configs, and
passes one scoped graph to `agentfactory`. It never selects newer managed
revisions by provider ID.

All provider consumers use the same bound graph, including ordinary and locally
reset sessions, scheduled and webhook sessions, pools, goal and session-memory
runtimes when applicable, and native hook provider validation.
`hooknative.Registry` remains only the native hook-adapter registry.

New sessions resolve current committed state. Active sessions keep their exact
runtime binding across `/reset` and `/new`.

Disable and delete affect only new bindings. Exact restore of an existing
binding may load its retained managed revisions even when the corresponding
provider record is now disabled or tombstoned.

### 7. Bound restore guarantees

Managed public definitions, explicit managed environment values, API keys, and
pool graphs are reproducible Balda-controlled inputs while their revisions,
driver contracts, key, and any required retained artifacts remain available.
This does not promise the same external account state, model availability, or
execution result.

Configured API keys and environment values, inherited process environment,
agent auth homes, external accounts and model availability, and floating
Registry artifacts remain external and mutable.

A configured entry restores using current YAML only while its public-definition
revision still matches. Managed entries restore from exact revisions. A
non-reproducible binding receives a computed warning; no restore-grade taxonomy
is persisted.

If a binding cannot be reconstructed, the existing bounded fresh-session
fallback may use current state. Balda records the fallback and does not call it
exact restore.

### 8. Keep validation and Backoffice passive

`balda validate` remains database-free. It validates configured definitions
and reports references that may come from managed state as deferred.

`balda preflight` and `balda start` open state but do not require or compile the
selected root graph. This supersedes the original eager-readiness decision:
Backoffice must start even when the selected managed provider needs repair.
Provider-backed work resolves the graph on first use; collisions, invalid
graphs, missing contracts, and undecryptable required revisions fail that
operation without making the base application unavailable.

Administration → Providers shows source, canonical type, public model or mode,
pool members, enabled/deleted state, revision, reproducibility warning, and
state version.

Configured rows are read-only. Managed rows support create, edit, enable,
disable, and delete. Protected fields accept replace or clear and otherwise
show presence only.

### Optional ACP discovery and replay (balda-cjue)

Backoffice uses Laravel Go, Inertia, React, AdminLTE and Bootstrap. Listing,
opening the editor, validating a draft and saving offline do not start an
agent. The administrator can explicitly connect to a signed-in agent.
Cloud API model discovery remains a separate explicit action.

Core owns the probe. It uses the same runtime driver as execution, the Core
working directory for a local agent and the verified login directory for SSH.
Only the preset, registry identifier, provider identity, SSH reference and
expected inventory version come from the form. Core resolves retained launch
settings and secrets. The SSH service checks the endpoint version during
directory discovery and dialing. The probe has no MCP bindings, tool grants,
Balda conversation or prompt. An agent may retain its own session record.

Under `/api/core/v1/providers/probes`, POST creates a handle. GET, PATCH and
DELETE on the handle read, change and release it. All require current provider
management rights and the same authenticated owner. Core holds at most two per
operator and sixteen in total. The idle timeout is five minutes, the absolute
lifetime fifteen minutes. Reading does not extend the lease. Reconnect after
Core restarts or a request reaches a different replica. Route requests to the
same Core process while a probe is active. No shared session store is needed.

Each full response or config update replaces the option set. A reset opens a
fresh probe and replays the remaining explicit choices. The browser submits
the handle and revision on Save. Core checks the target, inventory version and
confirmed selections and consumes the handle after a successful write.
Unsupported kinds remain visible and cannot be selected. Never infer an ID
from a label. Model and thought level are presentation categories only.

Revisions with a binary override use format 5 locally and 6 over SSH,
with optional selections. Core derives argv at execution time and checks
custom executable authorization again. Without a binary override, revisions
with selections use format 3 locally and 4 over SSH. Versions 1
and 2 remain readable without backfill. The existing definition JSON stores
ordered ID, kind and value triples. Omission inherits the agent value. Boolean
false and the string `default` are explicit values. The option catalog and
probe handles are transient. No DDL changes are needed. Each new runtime and
pool member uses the exact bound revision. A session model preference takes
priority over the recipe model. Apply the model first, verify the final set
and stop before the prompt if a required option disappeared or drifted.

### Upgrade and rollback

Publish the compatible ACP client first, then runtime, then Core and its
generated API client. Upgrade all readers before exposing writes through
Backoffice. Keep compatible readers in place when rolling back the UI.
After formats 3 through 6 have been written an older Core cannot replay those
revisions. Disable new probe writes first and retain revision history.

Mutations require current administrator authority, same-origin and CSRF checks,
optimistic state, and an audit event in the same transaction.

## Ownership

- `runtime/v2/agentconfig` owns provider types, driver descriptors,
  `ContractVersion`, validation, and normalization.
- `internal/apps/balda/providers` owns source reconciliation, graph validation,
  revisions, mutations, and binding resolution.
- `internal/apps/balda/secrets` owns encryption only.
- `internal/apps/balda/state` owns records, revisions, opaque ciphertext,
  state version, tombstones, and atomic audit writes.
- The session capability binder carries `ProviderBinding` beside the catalog
  snapshot.
- `internal/apps/balda/agent` builds runtimes from the binding.
- Backoffice owns HTTP and presentation through a provider-service port.
- Runtimecatalog remains unchanged.

```text
runtime.providers ----+
                     +--> provider resolver --> ProviderBinding --> runtime
managed state DB ----+
```

## Compatibility and migration

Existing YAML, root selection, pools, profiles, environment expansion, and
process inheritance keep their current meaning. YAML-only deployments require
no key or managed-provider migration.

Legacy sessions without a provider binding resolve the current configured graph
on first compatible load. If it differs or cannot be resolved, Balda uses the
existing fresh-session fallback.

Database migrations add provider records, immutable revisions, one provider
state-version row, and a provider-binding field in session state for SQLite and
PostgreSQL. They do not edit YAML.

Before rolling back, operators restore a fully configured YAML root graph.
Older binaries ignore managed-provider tables.

## Alternatives considered

- Replacing YAML was rejected because it breaks deployment ownership and
  offline validation.
- Source precedence was rejected because collisions could redirect a root or
  pool member.
- Runtimecatalog contributions were rejected because provider graphs and
  protected values have different lifecycle requirements.
- Provider publication and activation intents were rejected because new
  sessions can read committed state directly.
- A separate managed-driver registry was rejected because ADR 0003 already
  defines the driver registry.
- Separate binding records, rollback, and purge were deferred because inline
  bindings and indefinite retention satisfy the first increment.
- Arbitrary managed commands were deferred because they execute host code with
  protected environment values.
- Mandatory probes were rejected because offline definitions must work and ACP
  probes can mutate auth state.

## Consequences

The design adds one state version, immutable managed revisions, one inline
session binding, and one encryption boundary. New sessions perform one
consistent provider-state read.

Configured credentials retain legacy behavior and remain outside exact restore.
Managed auth, discovery, custom commands, artifact retention, rollback, purge,
and key rotation remain future work.

## Acceptance criteria

1. YAML-only installations behave as before.
2. Configured and managed IDs share one collision-free namespace.
3. Every managed mutation atomically commits revision/lifecycle state, audit,
   and one incremented `provider_state_version`.
4. A new session observes either the complete state before a mutation or the
   complete state after it.
5. Managed API keys and environment values are encrypted with revision-bound
   AAD and never enter public surfaces.
6. Existing encrypted MCP data remains readable with the current deployment
   key.
7. One atomic session-state write contains the root and exact ordered transitive
   provider entries together with its catalog snapshot ID.
8. Runtime and native-hook provider resolution use the bound graph.
9. New sessions adopt current committed state; active sessions retain their
   binding across `/reset` and `/new`.
10. Managed explicit commands and unlisted generic executables are rejected.
11. Missing revisions, contracts, keys, or required artifacts fail exact
    restore without silently selecting newer managed revisions.
12. Listing, validation, mutations, and startup compilation do not execute
    providers, authenticate, or discover models.
13. `ReadProviderState` never combines provider records and revisions from
    different committed state versions.
14. Disable and delete do not prevent exact restore through an existing binding
    while its immutable revisions remain retained.

## Deferred decisions

- Authentication and managed auth homes.
- Model and session-option discovery.
- Registry artifact resolution and retention.
- Custom executable authorization and isolation.
- Revision rollback and physical purge.
- Application-key rotation.
- Managed selection of `balda.provider`.
