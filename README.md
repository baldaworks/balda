# Balda Backoffice v2

Standalone Laravel Go application with Inertia and React. The local preview serves
Overview, the schedule inventory and schedule details from its own HTTP listener.
The inventory uses synthetic schedules, supports state filtering, ID sorting and
pagination, and does not connect to a Balda deployment.

From the Baldaworks workspace with the inertia-app worktree:

    GOTOOLCHAIN=go1.27.4 task worktree:run PROJECT=backoffice-v2 WORK=inertia-app TARGET=build
    GOTOOLCHAIN=go1.27.4 task worktree:run PROJECT=backoffice-v2 WORK=inertia-app TARGET=preview

Open http://127.0.0.1:8097/schedules. Build requires Node 22.18+ on the 22.x line
or another version supported by package.json.
