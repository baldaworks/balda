# Balda Backoffice v2

Balda Backoffice is a standalone Laravel Go application with Inertia, React and the AdminLTE theme. It uses the typed Balda Core client for sign-in, session refresh, sign-out, the schedule inventory and schedule details. Core applies the state filter, sort order and pagination. Browser sessions carry the signed-in user's permissions. API integrations can use named service accounts issued by Core.

## Run locally

From the Baldaworks workspace, build and run the application with a reachable Core instance.

```sh
task worktree:run PROJECT=backoffice-v2 WORK=mf-backoffice-mvp TARGET=build
BALDA_CORE_URL=http://127.0.0.1:8095/api/core/v1 task worktree:run PROJECT=backoffice-v2 WORK=mf-backoffice-mvp TARGET=preview
```

Open [the local inventory](http://127.0.0.1:8097/schedules). Building requires Go 1.27 and a Node version supported by package.json. The application stores Core credentials in the server-side Laravel session.

## Use the mf installation

Run the following from the Baldaworks workspace.

```sh
task worktree:run PROJECT=balda-assistant WORK=mf-backoffice-mvp TARGET=k8s:mf:backoffice:forward
```

Open [Backoffice on mf](http://localhost:18097/). Keep the port-forward running while using the UI. The mf application uses the Core Service inside the cluster. Public integrations use the [Core API](https://balda.metalagman.dev/api/core/v1/schedules) with a bearer credential. A passkey registered on Balda's HTTPS domain requires that domain in the browser for its assertion.
