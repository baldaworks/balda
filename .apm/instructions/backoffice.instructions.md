---
description: Locate and follow the authoritative Backoffice application foundation.
---

## Backoffice Application

- `balda start` serves the Core API, callbacks and compatibility redirects.
- `internal/apps/balda` owns the shared provider and startup order.
- `internal/apps/backoffice` owns the Core administration API and authentication.
- The standalone [Balda Backoffice](https://github.com/baldaworks/backoffice) owns the Laravel Go, Inertia and React browser UI.
- Before changing these areas, you MUST read and follow `docs/reference/backoffice.md`.
- `docs/reference/backoffice.md` is authoritative if this summary and the reference differ.
