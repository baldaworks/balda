# balda — AGENTS.md

## Development Standards

- Follow idiomatic Go and Google Go best practices.
- Always use the `go-google-style-guide` skill when writing Go code.
- Always follow KISS and YAGNI.
- Prefer project-local tooling via `go tool ...` when available.
- Use Conventional Commits for all commits.
- Sync shared branches with merge (`git pull --no-rebase`), not rebase.
- When you finish implementation work, commit the completed changes before handing off.

<!-- promptkitty:fresh-origin-main-branches:begin -->
## Feature branch base

- Before creating a feature branch, run `git fetch origin main` and stop if it fails.
- Create the branch from the freshly fetched `origin/main`, for example with `git switch -c feature/<name> origin/main`. Do not branch from a local `main` or the current branch without verifying its base.
- Record the base commit from `git rev-parse origin/main` before starting work.
- Preserve uncommitted changes before switching branches. Merge when synchronizing an existing branch; do not rebase it.
<!-- promptkitty:fresh-origin-main-branches:end -->

## Quality Gates (Required)

Run before submitting changes:

```bash
task test
task lint
```

## Logging Policy

- Allowed: `github.com/rs/zerolog`, `log/slog`.
- Disallowed: `logrus`, `zap`, direct standard `log` usage.
- Initialize logging through `core/internal/logging.Init()`.
- Prefer structured logging fields over formatted strings.

## Balda Guardrails

- Keep Balda startup order strict: config load -> bundled MCP lifecycle -> balda provider -> channel runtime.
- Keep channel/session boundaries stable (`chat_id`, `topic_id`) and preserve lazy restore semantics.
- Keep workspace mode behavior stable (`on|off|auto`) with safe defaults and explicit failures.
- Keep Balda MCP/server contracts stable (`balda.workspace.*`).
- Keep config loading via app-specific `.config/balda/config.yaml` with `BALDA_*` env overrides.
- Keep transport-neutral delivery contracts in `core/internal/apps/balda/deliverycmd`; do not re-home shared locator/profile/progress/boundary contract types in `session` or concrete `channel/*` packages.
- Keep `session` focused on lifecycle/create/restore/reset semantics; do not make it the owner of transport delivery contract types.
- Keep `channel/*` packages as concrete transport adapters only; do not add imports from Balda application/use-case packages just to reuse types or formatting helpers.
- Keep `locatorref` independent from concrete transport adapter packages; public `<channel_type>:<address_key>` parsing/formatting must stay transport-agnostic.
- Prefer package-local ports plus composition-root adapters for use-case and integration seams (`sessionturn`, MCP surfaces, transport helpers) instead of direct dependencies on concrete runtime implementations.
- Do not add or maintain tests whose primary purpose is checking deprecated, legacy, removed, or unsupported surfaces by name.
- Do not add blacklist-style tests or command/config tables that only assert old names stay gone.
- Prefer positive tests of the current contract and behavior.
- Never write or maintain tests for removed functionality. Test only the current supported contract and behavior.

## Architecture Audit Standard

- Treat architecture work as enforcement of ownership boundaries, not only import cleanup.
- Every package change should preserve a clear owner:
  - external module `github.com/baldaworks/go-actorlayer`: generic actor/runtime primitives only; no Balda product policy.
  - `core/internal/apps/balda/execution`: runtime policy and host wiring only.
  - `core/internal/apps/balda/jobs`: durable job state, event projection, outbox.
  - `core/internal/apps/balda/actors`: product actor behavior and command handling.
  - Ingress: conversational intake in `core/internal/apps/balda/chatapp`, command publication in `core/internal/apps/balda/commandfx`, HTTP webhook handler in `gateway/webhook`, Core wiring in `core/internal/apps/balda/channel/webhook` and `core/internal/apps/balda/webhookapp`, transport adapters in `core/internal/apps/balda/handlersfx`.
  - `core/internal/apps/balda/channel/*`: provider-specific delivery behavior only.
  - `core/internal/apps/balda/state`: storage and read models only.

- Do not move shared transport-neutral contracts into concrete transport or session packages.
  - Shared locator/profile/progress/delivery boundary types belong in dedicated contract packages such as `deliverycmd`, `deliveryfmt`, `turncmd`, `controlcmd`, `goalkeepercmd`.

- Do not add reusable business logic to ingress adapters.
  - Ingress may normalize inbound transport input and enforce access/session preconditions.
  - Ingress must not become the default home for turn orchestration, goal policy, delivery workflow policy, or reusable runtime logic.

- Prefer ports plus adapters over concrete cross-layer dependencies.
  - Use small interfaces in the consuming package.
  - Put composition-root adapters in dedicated app/wiring packages such as `sessionapp`, `sessionturnapp`, `controlapp`, `deliveryfx`, `deliveryworkflow`.

- Concrete transport packages must stay concrete.
  - `channel/*` packages must not import Balda application/use-case packages for convenience.
  - Public locator parsing/formatting must stay transport-agnostic via `locatorref` or dedicated contract helpers.

- Transitional compatibility layers are allowed only with an exit path.
  - Compat aliases/adapters must be minimal, documented, and removable.
  - Do not let temporary glue in ingress adapters or other broad packages become permanent architecture.

- When changing architecture, update enforcement in the same change.
  - Update `.go-arch-lint.yml` together with the code.
  - Prefer tightening layer rules after moving code, rather than leaving broad transitional allowances indefinitely.

- Architecture audit findings should always include:
  - violated boundary,
  - concrete evidence (file/import/type dependency),
  - why the dependency is wrong,
  - intended fix shape (contract, port, adapter, or ownership move),
  - whether it is transitional or must be fixed immediately.

## Architecture Operations Checklist

Use this checklist before merging any architecture-affecting change.

- Ownership
  - Does each touched package still have one clear responsibility?
  - Did any package become a convenience hub for unrelated logic?

- Shared contracts
  - If a type is used across transports or layers, is it in a dedicated contract package?
  - Did any shared type drift into `session` or `channel/*` for convenience?

- Ingress purity
  - Did ingress stay limited to parse/auth/session-check/publish?
  - If logic was added to ingress adapters, can it move into an app/use-case package instead?

- Transport isolation
  - Did any `channel/*` package import application/use-case/runtime packages?
  - Did any provider-specific rule leak outside delivery/transport packages?

- Ports and adapters
  - If a package needs another layer, does it depend on a small interface/port?
  - Is the concrete adapter placed in a composition-root package instead of a broad feature package?

- Transitional glue
  - If a compat adapter/alias was added, is it minimal and explicitly temporary?
  - Is there a clear next step to remove it?

- Enforcement
  - Were `.go-arch-lint.yml` rules updated with the architecture change?
  - Did `task arch-lint` and `task lint` pass after the change?

## Architecture Change Decision Rules

- Prefer moving logic to the layer that owns the policy, not the layer that currently has convenient access.
- Prefer introducing a small local port over importing a concrete implementation across a boundary.
- Prefer dedicated wiring packages over adding adapters to `handlers`.
- Prefer tightening lint rules after cleanup in the same series of changes.
- Do not accept a new cross-layer shortcut without documenting why an existing boundary is insufficient.

## Bot Commands (Current Contract)

- `/start owner=<owner_token>`: direct message only; owner authentication/bootstrap entrypoint.
- `/start invite=<invite_token>`: direct message only; collaborator invite onboarding entrypoint.
- `/start <balda_token>`: direct message only; connect this account to the existing owner using a generated channel token.
- `/topic <name>`: owner/collaborator, direct message only; creates a topic session labeled `<name>` using the configured balda provider.
- `/goalkeeper <objective>`: owner/collaborator; starts goal work from the current session context in an isolated GoalKeeper workspace/state with started/validation/final updates and terminal Result/Artifacts/Confidence/Next action outcome.
- `/goalkeeper clear`: owner/collaborator; stops active goal work for the current session only.
- `/reset` or `/new`: owner/collaborator; queues behind active and prior session work in the existing FIFO, then publishes a new empty local ADK lifetime/archive at the same stable Balda session using the active provider graph, model and capabilities for the same workspace, clearing any manual model preference. The active model is unknown until later provider attachment or execution. Provider use stays lazy; success does not promise provider availability or physical deletion of remote provider history, and the chat/topic remains open.
- `/skill <skill> [prompt...]` or `/skill <plugin>:<skill> [prompt...]`: owner/collaborator; runs one skill from the current session snapshot as an ordinary turn. Slack uses `/balda skill ...`.
- `/locator`: owner/collaborator; replies with the current transport type and locator ref in the public config form `<channel_type>:<address_key>` for scheduler/webhook `target: locator` config.
- `/status`: owner/collaborator; returns a read-only structured snapshot of provider/model/reasoning, session state, and the active turn with bounded user text. Slack uses `/balda status`.
- `/provider [provider-id]`: owner/collaborator; with no argument reads committed provider metadata without constructing a runtime; with `<provider-id>` queues a provider switch through the existing FIFO, attempting capability-gated context fast-forward (`context_preserved`) and falling back to a fresh archive epoch (`context_reset`) only on definitive unsupported while preserving the predecessor capability snapshot. Slack uses `/balda provider [provider-id]`.
- `/close`: owner/collaborator, direct message only; resets the current session history and closes the topic when used from a topic session.
- `/cancel`: owner/collaborator; cancels the current session turn and drops queued turns for that session. It does not stop active `/goalkeeper` runs.
- `/user add`: owner only; generate a collaborator invite link.
- `/user list`: owner only; list collaborators and active invites.
- `/user remove <user_id>`: owner only; remove a collaborator by user ID.
- Keep command behavior and access expectations backward compatible; when changing commands, update `README.md` and the relevant page under `docs/reference/` as part of the same change.

## Scheduling

Recurring scheduling is owned either by `balda.scheduler.jobs` or Backoffice-managed definitions. It is not a chat command surface.

## Documentation

- Architecture navigation map for agents is in `docs/architecture/index.md`.
- Runtime contract and invariants are in `docs/architecture/runtime-contract.md`.
- Track migration execution plans with `bd`.
- Track migration debt and follow-up work with `bd`.
- Product installation/usage docs are in `README.md`.
- Development/contribution workflow is in `CONTRIBUTING.md`.
- Balda technical-reference navigation is in `docs/balda.md`; detailed specs
  and operational contracts are organized by topic under `docs/reference/`.

<!-- apm:backoffice:start -->
# AGENTS.md
<!-- Generated by APM CLI from distributed .apm/ primitives -->
<!-- Build ID: 262bfdf8e30b -->

## Global Instructions

## Backoffice Application

- `balda start` serves the Core API, callbacks and compatibility redirects.
- `core/internal/apps/balda` owns the shared provider and startup order.
- `core/internal/apps/backoffice` owns the Core administration API and authentication.
- The standalone [Balda Backoffice](backoffice/README.md) owns the Laravel Go, Inertia and React browser UI.
- Before changing these areas, you MUST read and follow `docs/reference/backoffice.md`.
- `docs/reference/backoffice.md` is authoritative if this summary and the reference differ.
<!-- apm:backoffice:end -->

## Release

- Omnidist profile is authoritative (`.omnidist/omnidist.yaml`, profile `balda`).
- Version source is Git tags (`version.source: git-tag`).
- Publish flows are tag-driven via GitHub Actions (`release.yml`, `omnidist-release.yml`).

<!-- BEGIN BEADS INTEGRATION v:1 profile:full hash:f65d5d33 -->
## Issue Tracking with bd (beads)

**IMPORTANT**: This project uses **bd (beads)** for ALL issue tracking. Do NOT use markdown TODOs, task lists, or other tracking methods.

### Why bd?

- Dependency-aware: Track blockers and relationships between issues
- Git-friendly: Dolt-powered version control with native sync
- Agent-optimized: JSON output, ready work detection, discovered-from links
- Prevents duplicate tracking systems and confusion

### Quick Start

**Check for ready work:**

```bash
bd ready --json
```

**Create new issues:**

```bash
bd create "Issue title" --description="Detailed context" -t bug|feature|task -p 0-4 --json
bd create "Issue title" --description="What this issue is about" -p 1 --deps discovered-from:bd-123 --json
```

**Claim and update:**

```bash
bd update <id> --claim --json
bd update bd-42 --priority 1 --json
```

**Complete work:**

```bash
bd close bd-42 --reason "Completed" --json
```

### Issue Types

- `bug` - Something broken
- `feature` - New functionality
- `task` - Work item (tests, docs, refactoring)
- `epic` - Large feature with subtasks
- `chore` - Maintenance (dependencies, tooling)

### Priorities

- `0` - Critical (security, data loss, broken builds)
- `1` - High (major features, important bugs)
- `2` - Medium (default, nice-to-have)
- `3` - Low (polish, optimization)
- `4` - Backlog (future ideas)

### Workflow for AI Agents

1. **Check ready work**: `bd ready` shows unblocked issues
2. **Claim your task atomically**: `bd update <id> --claim`
3. **Work on it**: Implement, test, document
4. **Discover new work?** Create linked issue:
   - `bd create "Found bug" --description="Details about what was found" -p 1 --deps discovered-from:<parent-id>`
5. **Complete**: `bd close <id> --reason "Done"`

### Quality
- Use `--acceptance` and `--design` fields when creating issues
- Use `--validate` to check description completeness

### Lifecycle
- `bd defer <id>` / `bd supersede <id>` for issue management
- `bd stale` / `bd orphans` / `bd lint` for hygiene
- `bd human <id>` to flag for human decisions
- `bd formula list` / `bd mol pour <name>` for structured workflows

### Auto-Sync

bd automatically syncs via Dolt:

- Each write auto-commits to Dolt history
- Use `bd dolt push`/`bd dolt pull` for remote sync
- No manual export/import needed!

### Important Rules

- ✅ Use bd for ALL task tracking
- ✅ Always use `--json` flag for programmatic use
- ✅ Link discovered work with `discovered-from` dependencies
- ✅ Check `bd ready` before asking "what should I work on?"
- ❌ Do NOT create markdown TODO lists
- ❌ Do NOT use external issue trackers
- ❌ Do NOT duplicate tracking systems

For more details, see README.md and docs/balda.md.

## Session Completion

**When ending a work session**, you MUST complete ALL steps below. Work is NOT complete until `git push` succeeds.

**MANDATORY WORKFLOW:**

1. **File issues for remaining work** - Create issues for anything that needs follow-up
2. **Run quality gates** (if code changed) - Tests, linters, builds
3. **Update issue status** - Close finished work, update in-progress items
4. **PUSH TO REMOTE** - This is MANDATORY:
   ```bash
   git pull --no-rebase
   bd dolt push
   git push
   git status  # MUST show "up to date with origin"
   ```
5. **Clean up** - Clear stashes, prune remote branches
6. **Verify** - All changes committed AND pushed
7. **Hand off** - Provide context for next session

**CRITICAL RULES:**
- Work is NOT complete until `git push` succeeds
- Always commit completed work before handing off; do not leave finished implementation changes only in the working tree
- NEVER stop before pushing - that leaves work stranded locally
- NEVER say "ready to push when you are" - YOU must push
- If push fails, resolve and retry until it succeeds

<!-- END BEADS INTEGRATION -->

<!-- BEGIN BEADS CODEX SETUP: generated by bd setup codex -->
## Beads Issue Tracker

Use Beads (`bd`) for durable task tracking in repositories that include it. Use the `beads` skill at `.agents/skills/beads/SKILL.md` (project install) or `~/.agents/skills/beads/SKILL.md` (global install) for Beads workflow guidance, then use the `bd` CLI for issue operations.

### Quick Reference

```bash
bd ready                # Find available work
bd show <id>            # View issue details
bd update <id> --claim  # Claim work
bd close <id>           # Complete work
bd prime                # Refresh Beads context
```

### Rules

- Use `bd` for all task tracking; do not create markdown TODO lists.
- Run `bd prime` when Beads context is missing or stale. Codex 0.129.0+ can load Beads context automatically through native hooks; use `/hooks` to inspect or toggle them.
- Keep persistent project memory in Beads via `bd remember`; do not create ad hoc memory files.

**Architecture in one line:** issues live in a local Dolt DB; sync uses `refs/dolt/data` on your git remote; `.beads/issues.jsonl` is a passive export. See https://github.com/gastownhall/beads/blob/main/docs/SYNC_CONCEPTS.md for details and anti-patterns.
<!-- END BEADS CODEX SETUP -->
