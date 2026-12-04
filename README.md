# Balda Backoffice v2

Balda Backoffice is a standalone Laravel Go application with Inertia, React and the AdminLTE theme. It uses the typed Balda Core client for sign-in, session refresh, sign-out, the schedule inventory and schedule details. Core applies the state filter, sort order and pagination. Browser sessions carry the signed-in user's permissions. API integrations and automated browser checks can use named administrator service accounts issued by Core.

## Run locally

From the Baldaworks workspace, build and run the application with a reachable Core instance.

```sh
task worktree:run PROJECT=backoffice-v2 WORK=mf-backoffice-mvp TARGET=build
BALDA_CORE_URL=http://127.0.0.1:8095/api/core/v1 task worktree:run PROJECT=backoffice-v2 WORK=mf-backoffice-mvp TARGET=preview
```

Open [the local inventory](http://127.0.0.1:8097/v2/schedules). Building requires Go 1.27 and a Node version supported by package.json. The application stores Core credentials in the server-side Laravel session.

## Run regression tests

From the Baldaworks workspace, use the name of your Backoffice v2 worktree.

```sh
task worktree:run PROJECT=backoffice-v2 WORK=your-worktree TARGET=test
task worktree:run PROJECT=backoffice-v2 WORK=your-worktree TARGET=browser:test
```

The browser task builds the application, installs the pinned Chromium build,
and checks login, schedule columns and list navigation after mutations at
1280 px and 390 px. It starts Laravel and a synthetic Core on loopback
listeners with temporary sessions and data.

## Use the mf installation

Open [Balda Backoffice](https://balda.metalagman.dev/v2/). Sign in with your Core account and its passkey when prompted. Backoffice uses the internal Core Service. External integrations use an administrator bearer credential with the [public Core API](https://balda.metalagman.dev/api/core/v1/schedules).

For headless browser checks, send the same `Authorization: Bearer …` header on
requests to the Backoffice origin under `/v2`. Scope the header to that origin
and path, including Inertia navigation and form submissions. Recheck redirect
destinations before adding the header again. The usual
Backoffice CSRF cookie and request header still apply to forms. Core checks the
token on each protected request, so revoking the service account ends access.
Personal password, passkey and browser-session operations use a human account.
