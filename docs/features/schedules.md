---
title: Schedules
description: Run recurring engineering tasks in private sessions and optionally send their results to chat.
---

# Schedules

Schedules let Balda run a recurring task without a chat message. By default,
each run starts in a new private session. An optional **Keep session across
runs** setting reuses one private session for that schedule. Balda stores every
run and its available output in Backoffice and can optionally send a final
report to a chat. When a task has nothing to report, the schedule agent returns
the reserved `NO_RESULT` outcome. Balda stores the run as successful with empty
public output and sends no chat message.

Use a schedule for work such as:

- preparing a daily engineering summary;
- reviewing dependency or security updates every week;
- checking a repository for stale work;
- generating a recurring operational report.

Schedules use five-field UTC cron expressions. They never continue a recipient
chat conversation. A retained schedule session reuses only that schedule's own
model context and workspace.

## Before you start

You need:

- an administrator account in Backoffice;
- a configured agent provider for task execution; and
- optionally, a destination for the final report.

A report destination can be a public locator returned by `/locator` in a chat,
or a managed alias created on the Backoffice **Aliases** page. An alias such as
`main_chat` is easier to retarget later without editing every schedule.

## Create a schedule

1. Open **Operations → Schedules** in Backoffice.
2. Select **Add schedule**.
3. Enter a stable ID. It may contain lowercase letters, digits, `_`, and `-`,
   and cannot be renamed later.
4. Enter a five-field UTC cron expression.
5. Optionally enter a locator or managed alias in **Report to**.
6. Choose **Automatic** or an enabled **Provider**. The same choice applies
   to **Run now** and scheduled runs, independently of the report destination.
7. Write the task instruction in **Content**.
8. Optionally select **Keep session across runs** when later runs should build
   on the schedule's earlier model context or workspace.
9. Save the schedule. A newly created schedule starts enabled.

Common UTC cron expressions include:

| When | Expression |
| --- | --- |
| Every day at 09:00 UTC | `0 9 * * *` |
| Every Monday at 08:30 UTC | `30 8 * * 1` |
| On the first day of each month at 12:00 UTC | `0 12 1 * *` |

Write the content as a complete instruction. A scheduled run does not inherit a
recipient chat's conversation, even when it sends the result there. Retained
runs are serialized so two runs cannot modify their shared context concurrently.

## Schedule examples

### Daily engineering digest

Use this schedule to send a weekday summary to a managed `main_chat` alias.

| Field | Value |
| --- | --- |
| ID | `daily_engineering_digest` |
| Cron | `0 9 * * 1-5` |
| Report to | `main_chat` |

Paste this into **Content**:

```text
Review the changes merged into the base branch during the previous 24 hours.

Return a concise engineering digest with:
- shipped user-visible changes;
- important fixes and maintenance work;
- failed or missing validation;
- follow-up actions, with owners when the repository identifies them.

Use repository history and available project tools as evidence. Do not modify
the repository.
```

Balda runs it at 09:00 UTC from Monday through Friday, stores the complete run
in history, and sends the final digest to the locator currently mapped by
`main_chat`.

### Weekly dependency review

Use this schedule to prepare a Monday dependency report without automatically
changing versions.

| Field | Value |
| --- | --- |
| ID | `weekly_dependency_review` |
| Cron | `30 8 * * 1` |
| Report to | `main_chat` |

Paste this into **Content**:

```text
Review this repository's dependency manifests and lockfiles.

Identify:
- dependencies that are clearly outdated or unsupported;
- known security or compatibility concerns available through configured tools;
- upgrades likely to require migration work;
- a prioritized, low-risk update plan.

Do not change dependency files. State which checks were unavailable instead of
guessing.
```

The report arrives every Monday at 08:30 UTC. Because the instruction forbids
edits, the run produces a reviewable plan rather than an automated upgrade.

### Nightly repository health check

Use a history-only schedule when the result should remain in Backoffice until
an administrator reviews it.

| Field | Value |
| --- | --- |
| ID | `nightly_repository_health` |
| Cron | `0 2 * * *` |
| Report to | Leave empty |

Paste this into **Content**:

```text
Inspect the repository and run its documented fast validation checks.

Report:
- the exact checks attempted and their results;
- new test, lint, or build failures;
- suspicious uncommitted or generated files;
- the smallest concrete next action for each failure.

Do not modify files and do not run deployment commands.
```

Balda stores the nightly result at 02:00 UTC in run history. No chat message is
sent because **Report to** is empty.

## How a run works

```mermaid
flowchart LR
    Trigger["Cron slot or Run now"] --> Snapshot["Freeze task and report destination"]
    Snapshot --> Session["Run task in a private session"]
    Session --> Store["Store input, status, and available output"]
    Store --> Output{"Visible final output?"}
    Output -->|Yes| Report{"Report to configured?"}
    Output -->|No| History["Keep run in history"]
    Report -->|Yes| Deliver["Send final result to chat"]
    Report -->|No| History["Keep result in run history"]
    Deliver --> History
    History --> Retain{"Keep session?"}
    Retain -->|No| Cleanup["Clean up private session"]
    Retain -->|Yes| Reuse["Reuse it on the next run"]
```

The selected report destination is fixed when the run is admitted. Retargeting
an alias afterward affects later runs, not one already queued or running.

Only the final output or a bounded failure message is sent to the destination.
Progress updates and permission questions are not sent there. A task that needs
interactive approval cannot pause and ask the recipient; it fails closed. The
reserved `NO_RESULT` terminal outcome is not promoted to a report: the run
succeeds with empty public output and skips delivery even when **Report to** is
configured. Blank or invisible-only provider output is a failure, not a silent
success.

## Run and monitor a schedule

Open a schedule detail page to see its next and last run times and newest-first
run history. Use **Run now** to start an extra run without moving the next cron
slot. Running a disabled schedule requires confirmation.

The history distinguishes scheduled and manual runs and shows states such as:

- queued or starting;
- running;
- delivering the report;
- succeeded;
- failed; or
- canceled.

Open an individual run to inspect its frozen task input, selected concrete
locator, durable agent output, and delivery state. A delivery failure does not
erase a successfully generated result. A successful `NO_RESULT` run exposes
empty public output and has no delivery state because there was no report to
send.

## Change or stop a schedule

- **Edit** changes future runs and recalculates the next cron slot.
- **Disable** prevents future due slots from being selected. A run already
  admitted may still finish. A retained session remains available when the
  schedule is enabled again.
- **Enable** starts scheduling from the next future slot.
- **Delete** archives rather than physically erasing the schedule. Its read-only
  detail and run history remain available under the **Deleted** and **All**
  inventory views. Its retained private session is removed.

Clearing **Keep session across runs** also removes the retained private session
after any active run settles. Changing content or cron while leaving the option
enabled preserves the session.

If you change **Provider** on a schedule that keeps its session, review
the warning when saving. Cancel to keep the previous settings. Confirm
to start the next run with a clean session, even when returning to
**Automatic**. Accepted runs finish with their original selection and the
history stays available. If a selected provider becomes unavailable, the run
fails and its details explain the problem. Balda will not switch providers silently.

The inventory opens on **Active**. Use **Deleted** for archived schedules and
**All** to review both lifecycle states. If a managed schedule was deleted, you
may create its ID again. Balda treats this as a new generation: the new
definition starts enabled, while earlier run history and last-run evidence stay
available. A form opened before deletion or recreation is stale and must be
reopened after the conflict response.

Schedules declared in `.config/balda/config.yaml` are visible but read-only in
Backoffice. Change them in configuration and restart Balda. Backoffice-managed
schedules and their enabled state survive restarts. Configuration-owned IDs
remain reserved, including after a configuration entry is removed and retained
for historical review; they cannot be reused by a managed schedule.

## Troubleshooting

### The schedule did not run at the expected local time

Cron expressions use UTC. Convert the intended local time to UTC and account
for daylight-saving changes outside Balda.

### The run failed before starting

Open the run detail for its bounded failure reason. Common causes include an
unavailable agent provider, an invalid or missing report alias, or temporary
runtime pressure.

### The task succeeded but no chat message arrived

First inspect the run output. If the run succeeded with empty output, the agent
returned the reserved `NO_RESULT` outcome, so no report was created and no
external message is expected even when **Report to** was configured. Otherwise,
check the run's delivery state and selected locator. A non-empty output remains
in run history when delivery is pending or failed. If **Report to** was empty,
no external message is expected.

### Editing an alias did not redirect an active run

This is expected. Each run freezes its concrete destination at admission. The
new alias mapping applies to later runs.

For configuration examples and the complete field contract, see
[Balda configuration](../reference/configuration.md). For operational and
durability details, see the
[job runtime reference](../reference/job-runtime.md#scheduled-job-runtime-semantics-internal)
and [Backoffice Schedules reference](../reference/backoffice.md#schedules-management).
To trigger tasks from external events instead, use [Webhooks](webhooks.md).
