# Backoffice UI review

The standalone [Balda Backoffice repository](https://github.com/baldaworks/backoffice-v2)
contains the Laravel Go application, Inertia pages, AdminLTE assets, and browser
tests. Review pages at `/v2` using the workspace `balda-backoffice` skill and
the [Balda Backoffice Stitch project](https://stitch.withgoogle.com/projects/4792710364374043045).

From the Baldaworks workspace, run these tasks with the Backoffice worktree
name. The browser task uses a synthetic Core with temporary sessions and data.

```sh
task worktree:run PROJECT=backoffice-v2 WORK=your-worktree TARGET=test
task worktree:run PROJECT=backoffice-v2 WORK=your-worktree TARGET=browser:test
```

For a review against an existing Core instance, build the worktree and run its
preview with the instance's Core API URL. Open the preview at
[localhost](http://127.0.0.1:8097/v2/).

```sh
task worktree:run PROJECT=backoffice-v2 WORK=your-worktree TARGET=build
BALDA_CORE_URL=http://127.0.0.1:8095/api/core/v1 task worktree:run PROJECT=backoffice-v2 WORK=your-worktree TARGET=preview
```

For each affected page, exercise list, detail, and permitted mutations with a
test account. Check validation, conflicts, authorization failures, and empty
states. On list pages, combine sorting and filters, follow pagination, and
return from a mutation to confirm the list retains its context. On desktop
and mobile widths, check keyboard focus, scrolling, and navigation.

After an mf release, run `task backoffice:v2:browser-smoke` from the
workspace root. Use a test account or the scoped service account for
authenticated checks against the deployed Core, and remove test records after
the check. OAuth callbacks stay on Core and return to the Laravel application.
