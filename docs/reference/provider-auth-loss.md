# Investigating interrupted provider authentication

The isolated test for balda-jgk8 uses Codex CLI 0.163.0 and codex-acp 1.10.1
with a temporary home, an empty inherited environment, synthetic credentials
and an HTTP server on loopback. Run it on Linux amd64 from the workspace
using `task worktree:run PROJECT=balda WORK=<branch> TARGET=qa:auth-loss`
with the appropriate working branch.

The first prompt receives a normal completion. The next prompt receives a
synthetic call to an unavailable tool and HTTP 401 during continuation.
The ACP response has stopReason end_turn and carries the failure in
result._meta.error. A reader looking only at the stop reason misses it.
The ADK adapter extracts the metadata. Balda captures the turn as failed
and dispatches a final error containing 401. The local dispatcher performs
no real messenger delivery.

This experiment does not reproduce a stalled turn. It cannot identify the
lost boundary in the ASUS incident without a request timeline and matching
terminal, archive and delivery records. A background catalog refresh 401
alone cannot establish that a prompt failed. Keep live credentials intact.
