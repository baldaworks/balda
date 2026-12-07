# Backoffice application

This page is the authoritative application and Web UI foundation for
Backoffice. Read it before changing `cmd/balda` or
`internal/apps/backoffice`.

## Application boundary

- `cmd/balda` is the sole executable entrypoint. Its `start` command owns the
  production process lifecycle; `backoffice bootstrap-admin`,
  `backoffice reset-password`, and `backoffice recover-2fa` are offline
  administrator maintenance subcommands.
  `backoffice qa serve` is a local preview command without application state.
- `internal/apps/balda` composes one state provider for bot and Backoffice.
- `internal/apps/backoffice` owns Backoffice application behavior, including
  HTTP routes, security enforcement, server-side rendering, view models,
  templates, static assets, and tests.
- The browser communicates only with Backoffice. Backoffice performs Assistant
  calls server-side; the browser must never call Assistant directly.
- `superadmin` is the interface name, not a new authorization role. Existing
  `administrator` and `operator` roles remain authoritative.

The source rollback restores the complete original embedded application and
browser security owners. Existing extraction deployments must first follow the
[non-destructive audit schema compatibility procedure](database.md#embedded-backoffice-compatibility-after-the-extraction-rollback).
It is not an automatic database downgrade or a restore of an older backup.

## Startup and configuration

`balda start` reads `.config/balda/config.yaml` once, applies `BALDA_*`
overrides, opens the database selected by `balda.database`, and applies its
embedded Goose schema and data migrations. Backoffice uses that same provider
and canonical user store; it does not select a second database or run separate migrations.
Provider opening automatically converts legacy owner/collaborator data.
It also applies a Goose SQL data migration for retained configured MCP snapshots
created before provider targeting was captured. The migration adds exact format
markers in app KV and preserves the original snapshots, session IDs and history.
Restoration accepts those markers only when the configured source, transport,
command/arguments, directory, URL and environment/header keys match the original
revision. These older revisions never recorded binding values or targeting:
they keep host-file values and provider-default selection. New snapshots retain
full-value hashes and exact targeting. Restore first attempts those pins
exactly. If that attempt fails while the caller and service remain active,
Balda replaces the saved ADK session at the same locator with a fresh one using
current eligible capabilities; fallback failure still aborts restoration.
The lifecycle checks canonical administrator bootstrap before MCP or ingress,
then binds one shared HTTP listener before enabling inbound transports. A failed
prerequisite, route conflict, or listener bind aborts startup. Shutdown stops
inbound transports and the shared HTTP listener before the shared provider.

When provider-backed work first builds a hosted or ACP provider shell, it uses
the complete selected MCP configuration, including unreachable, unresponsive
or unauthorized servers. Base startup, catalog publication and inventory do
not compile, authenticate, or launch the selected agent provider and do not
connect to configured HTTP/SSE servers. Balda schedules owned stdio discovery before advancing startup, with
handshake and restart work in supervised workers. MCP failure is an invocation
or observed-health outcome; during a healthy active session it does not remove
selected revisions or reset a conversation. Missing historical revisions,
malformed local settings, and unavailable protection material fail exact
restore and can trigger the fresh-session fallback described above. Caller
cancellation and shutdown stop that fallback.
The credential bridge and catalog keep their position before provider construction.

Saving the same worker authorization repairs local projection or a previously
failed credential request. It preserves the definition revision, capability
snapshot and existing provider runtimes, without MCP discovery or a tool call.
The next invocation may attempt attachment; saving authorization does not claim readiness.
A first or changed binding follows ordinary immutable catalog publication.
Changing a file-owned remote to stdio uses the current stdio declaration;
removing it excludes it from new selections. Retained remote captures, grants,
and session pins remain available under their exact identities.

Commands:

- `balda validate` checks configuration and the application graph without
  opening or migrating the database. It is not a user-readiness check.
- `balda init` creates the first administrator and prints its generated password
  once, alongside the owner token. Its username is `superuser`.
- `balda backoffice bootstrap-admin` generates and prints a password once by
  default; it also accepts an operator-provided password on non-terminal stdin.
  It creates the first unbound primary administrator on a fresh database, or
  configures the selected credential-disabled administrator. Replacing a
  usable credential requires `--reset` and revokes all existing browser
  session families.
- `balda backoffice reset-password` generates and prints a new primary administrator
  password, revoking its browser session families. Use `--user-id` to select
  another administrator, or non-terminal stdin to supply a password.
- `balda start` applies schema and data migrations, then refuses incomplete
  administrator bootstrap before binding any listener or ingress. Migration
  failures also abort startup.

The safe shared HTTP defaults are loopback `127.0.0.1:8095`, public origin
`http://127.0.0.1:8095`, and an empty deployment prefix. Backoffice starts at
`http://127.0.0.1:8095/backoffice/`. Its defaults include a 15-minute opaque
access-token lifetime and a 30-day rolling refresh-token lifetime.
`access_token_ttl` must be
positive and shorter than `refresh_token_ttl`; both are bounded. A
non-loopback listener requires an HTTPS public origin.

Configure Backoffice in the existing Balda file; do not create a second
configuration or database section:

```yaml
balda:
  http:
    listen_addr: "127.0.0.1:8095"
    base_url: "http://127.0.0.1:8095"
    base_path: ""
  backoffice:
    access_token_ttl: "15m"
    refresh_token_ttl: "720h"
    qa_ui: false
    redirect_to_v2: false
```

Every field has the normal `BALDA_*` environment override, for example
`BALDA_HTTP_LISTEN_ADDR`, `BALDA_HTTP_BASE_URL`, `BALDA_HTTP_BASE_PATH`,
`BALDA_BACKOFFICE_ACCESS_TOKEN_TTL`,
`BALDA_BACKOFFICE_REFRESH_TOKEN_TTL`, and `BALDA_BACKOFFICE_QA_UI`. Access
tokens may live from 1 minute through 1 hour. Refresh families must outlive
access tokens and may live for at most 30 days. Every successful refresh renews the deadline to the effective rotation time
plus `refresh_token_ttl`; the default is 30 elapsed days (`720h`), rather than a
calendar month. Explicit YAML and environment values continue to override the
default.

`balda.http.listen_addr` is the one local bind for Backoffice, generic webhooks,
and enabled HTTP transport callbacks. `base_url` is the public origin, without
a path or trailing slash; it is independent of that bind. `base_path` is an
optional canonical absolute deployment prefix without a trailing slash, for
example `/balda`; an explicit empty value selects the origin root. Backoffice
serves pages, assets, OAuth callbacks, and browser/session endpoints under
`<base_path>/backoffice/`. Browser cookies are scoped to that browser subtree,
not the sibling `/webhooks` or `/gateway` routes. A reverse proxy must forward
the configured paths unchanged.

When Laravel Backoffice is available at `/v2` on the same public origin, set
`balda.backoffice.redirect_to_v2` or `BALDA_BACKOFFICE_REDIRECT_TO_V2` to `true`.
GET and HEAD requests for the old pages receive a temporary redirect to their
`/v2` paths with the query intact. Reload open Backoffice tabs after the switch.
The Core API, browser health endpoint and registered MCP OAuth callbacks still
use their original paths. Set the option back to `false` and restart Balda to
restore the embedded browser interface during the migration.

For an example deployment, set `balda.http.base_url` to
`https://balda.example.com` and `balda.http.base_path` to `/balda`. The public
URLs are `https://balda.example.com/balda/backoffice/`, its management page at
`https://balda.example.com/balda/backoffice/webhooks`, an `orders` callback
at `https://balda.example.com/balda/webhooks/orders`, and Slack callbacks at
`https://balda.example.com/balda/gateway/slack/events` and
`https://balda.example.com/balda/gateway/slack/commands`. These example addresses require a reverse proxy and
external callback registrations matching the configured origin and prefix.

If a `balda.http` field is omitted, it falls back to its corresponding
`balda.backoffice.listen_addr`, `public_url`, or `base_path` value and then the
default. Set the shared fields explicitly for new deployments. The former
Backoffice address fields do not create a second listener or browser mount.

## Deployment and first administrator

The shipped Balda binary embeds the Backoffice UI; no second binary, frontend
toolchain, or runtime asset download is required:

```bash
mkdir -p ./bin
go build -trimpath -o ./bin/balda ./cmd/balda
./bin/balda init
./bin/balda validate
```

For a fresh database, `init` creates the administrator with username and display
name `superuser` and prints its password once. Store the output securely, then start:

```bash
./bin/balda start
```

`bootstrap-admin` generates a new password when run without redirected input.
The optional stdin path remains available for an operator-provided password;
terminal input is never read or echoed. Never put passwords in command
arguments, shell history, environment variables, or logs. Resetting an existing
usable credential requires an explicit `--reset`; it invalidates every browser
session family for that user.

For an existing installation with legacy owner/collaborator records, stop
Balda, take a consistent database backup, and deploy the new binary. Opening
the selected state provider automatically runs the forward-only Goose data
migration for SQLite or PostgreSQL. The conversion preserves users, roles,
bot bindings, and profiles. The following SQL password migration sets the
initial primary credential without credential files.

Newly converted users have active bot access. A following SQL migration gives
the primary administrator (`superuser`) the initial password `superusersuperuser`
and marks it temporary, requiring replacement at first browser login. It also
repairs already-converted primary administrators whose browser credential is
still disabled. Start directly after deploying:

```bash
./bin/balda start
```

Other converted users retain disabled browser credentials and can receive them
through the administrator's Access credential reset flow. Existing usable primary
credentials and browser sessions remain unchanged; subsequent starts do not reset
passwords. To generate and print a new administrator password once, run:

```bash
./bin/balda backoffice reset-password
```

This revokes that user's browser refresh families. Select another administrator
with `--user-id`; non-terminal stdin may supply an operator-chosen password.
The command opens the provider and applies migrations before changing credentials.

Legacy conversion copies a Telegram collaborator's stored username and first
name into separate optional binding fields. Legacy owner records contain neither
field, so conversion leaves both empty. After a verified Telegram message or
command from a bound principal, Balda refreshes those fields from Telegram.
The schema upgrade backfills already-converted Telegram collaborator bindings
from retained legacy collaborator rows. If those rows are unavailable, the
fields stay empty until a verified event arrives.
The numeric Telegram principal remains the authorization key; provider profile
fields never replace the Backoffice username or display name.

User conversion and its Goose version marker commit in one transaction.
Repeated provider opening creates no duplicates. Invalid source records or
unmarked legacy records mixed with canonical users fail instead of silently
merging users; a failure rolls back conversion and does not advance its version.
After it succeeds there is no legacy runtime fallback. Rollback means restoring the pre-migration
database backup with the old binaries stopped; do not roll back only the binary
or re-enable legacy reads.

## Core service accounts

An existing named `administrator` service account can call the management
operations under `/api/core/v1` and use the same bearer token on protected
`/v2` requests. Core checks the live token and role, and records the service
account as the audit actor. Workflows requiring a personal password, passkey,
or browser session use a human administrator. `operator` service accounts
retain their existing permissions.

Issue named automation credentials with `balda backoffice service-account
create NAME --role administrator`. The command prints the token once. Revoke
it with `balda backoffice service-account revoke NAME`.

## Browser sessions and refresh rotation

Successful login creates a short-lived opaque access token and a longer-lived
refresh family. When access expires, the browser submits a guarded refresh form
automatically and returns to the page the user was opening. The server consumes generation
N, creates generation N+1, replaces the access, refresh and CSRF cookies, and
renews the family deadline to 30 days after that successful refresh by default.
The active token, family deadline and success audit commit in one transaction;
refresh and CSRF cookies use that committed deadline. Historical generations keep
their original expirations for replay detection. A valid token can refresh just
before its current deadline; at or after that deadline it requires a new login.
If the host clock moves backward, rotation timestamps never precede stored last
activity or token issuance. A correction alone cannot extend the last renewed
deadline. A stale concurrent rotation receives a conflict and can be retried. The browser does not replay the request that
encountered expiry, especially an unsafe mutation.

A duplicate refresh within 30 seconds of rotation receives a conflict without
clearing cookies or revoking the family; another browser request may already
have installed the new pair. Reuse of an older consumed token is treated as
verified replay: Backoffice revokes the family and requires a new login.
Invalid, expired, credential-stale, disabled, or administratively revoked
families also require re-login.

When upgrading, set existing explicit `refresh_token_ttl: "12h"` values or
`BALDA_BACKOFFICE_REFRESH_TOKEN_TTL=12h` overrides to `720h` to use the monthly
window. Changing the default does not replace an explicit setting. An existing,
still-valid family adopts the effective configured lifetime on its next
successful refresh; an already-expired family requires sign-in.

Provider opening automatically applies a forward Goose migration for SQLite or
PostgreSQL that permits renewal of the family deadline. It leaves stored sessions
and immutable token histories unchanged. Take the usual consistent database backup
before upgrading. After rolling generations have been issued, use a binary that
supports their different historical expirations; reverting only to an older binary
with fixed-deadline validation is not a supported downgrade.

Access administrators can revoke another browser family. Account owners can
revoke their own families, but revoking the current one requires explicit
confirmation. Family revocation invalidates the current access token and every
refresh generation in that lineage. Password reset, password replacement, and
user disablement revoke all affected families rather than leaving a refresh
credential that could restore access.

Account and Access detail list active browser families only. When viewing your
own sessions, the current family appears first; other active families are in
descending order of their last recorded sign-in or refresh. The
**Older active sessions** link continues
through further active families; historical revoked and expired rows remain in
storage for authorized investigation but do not crowd the default list.
**Last sign-in or refresh** is not a record of every page visit. The session
card shows a short browser/platform label when the request User-Agent can be
recognized; old or unrecognized sessions show an unknown device. The
**Connection peer** is the direct socket address and may be a reverse proxy.
Forwarded IP headers are ignored because Backoffice has no configured trusted
proxy chain. Neither field is used to authorize or identify a user, and the
raw User-Agent and token values are never displayed.

## Operations, recovery, and QA

- Run `balda validate` for read-only configuration/graph checks. `balda start`
  is the authoritative user-readiness gate and refuses to expose listeners
  until provider migrations and administrator bootstrap are complete.
- Back up and restore the selected database as documented in
  [Balda state database](database.md). SQLite may be shared only by one Balda
  process; stop it for file backup or restore. PostgreSQL backups must include
  schema, data, sequences, and Goose
  migration history.
- Access is administrator-only. Account, Overview, and Agent are available to active
  administrators and operators; Audit is administrator-only. Account places
  **Change password** before profile details. A successful change creates a
  fresh browser session and revokes previous access and refresh credentials.
  Each configured Telegram, Slack Agent (`slackagent`), Zulip, or Mattermost
  integration has its own account-binding panel. An administrator generates a
  single-use `bind_<token>` invitation for the selected existing user. The bot's
  verified instance and sender identity determine attachment; browser input
  cannot choose the principal or instance. User role and primary designation
  stay unchanged. No owner token is required. Invitations expire after 24 hours;
  issuing over a pending invitation requires explicit replacement confirmation.
  Cancel requires confirmation and leaves confirmed bindings intact. Disabled
  users cannot receive invitations, and disabling revokes pending invitations.
  Unavailable bot identity offers Retry connection instead of issuance. Telegram
  provides a start deep link and command, Slack a verified workspace DM and native
  command, Zulip a realm bot DM and start command, and Mattermost a `/msg @bot`
  DM action with a slash command only when its receiver is enabled. Mattermost
  uses the existing Direct and locator contract, including D and G channels.
  Refresh bindings shows confirmed principals and pending/expired metadata only.
  The invitation value is shown once in the issuance POST response, never in
  Backoffice navigation, session storage, server logs, or persisted state.
  The explicit Telegram bot deep link carries the payload as its intended
  provider action; it is never used as a Backoffice redirect or history URL. Only its
  digest is stored. Generic webhooks are not user bindings. Removing a confirmed
  binding requires confirmation of the affected principal's bot access. Other
  bindings, the browser account, and browser sessions remain.
  Committed role/status changes immediately affect bot authorization for every
  attached principal. Telegram bindings show the provider username and first
  name separately, with empty values when the provider has not supplied them.
- Access opens with the user list and filters for name, username, role, and
  status. User detail separates profile, chat bindings, credential reset, and
  browser sessions. Audit lists newest events first by event time, then stable
  ID, with actor, action, target, outcome, and filters that persist on the next
  page. Technical IDs remain available in event details. Agent shows the
  effective startup profile, configured root provider ID and type, model,
  reasoning effort, and global instruction read-only. Pool providers do not
  claim a currently active member. Overview lists configured integrations only;
  its cards show daily-operation channel settings and canonical callback
  locations without legacy bind addresses. A configured card makes no claim
  about live connectivity or health.
- A terminal refresh failure offers sign-in as the primary action. A
  concurrent-refresh conflict offers a safe page reopen because another
  request may already have installed new cookies. Failed native and HTMX forms
  retain their HTTP status and show an actionable message.
- Keep `qa_ui: false` in production. A private development instance may enable
  the same synthetic previews under `/qa/ui/`, but the preferred local workflow
  uses `balda backoffice qa serve` without configuration or database access.
  QA routes accept GET/HEAD only and send `no-store` and `noindex` headers.
  Follow the [Backoffice UI review runbook](backoffice-ui-review.md) for routes,
  browser checks, and the separate authenticated runtime check.
- Username/password remains the browser sign-in provider. Administrators can
  optionally enable a WebAuthn passkey as their second factor in Account; it is
  off by default for each user. OIDC remains deferred.

## Providers management

### Managed lifecycle inventory

Providers, MCP servers, Schedules, and Webhooks use the same lifecycle
navigation. **Active** is the default and hides deleted managed records;
**Deleted** shows only retained deleted records; **All** shows both. The selected
view is preserved while opening a detail, returning to the inventory, or opening
the create form. These reads are passive: filtering or opening a deleted detail
does not restore, probe, run, or otherwise mutate the resource.

Deleting a managed record is a soft lifecycle transition, not physical erasure.
Its identifier, version lineage, audit evidence, and feature-specific retained
history remain available. Deleted details are read-only: MCP and Provider
details expose safe retained metadata, while Schedule and Webhook details also
retain their run or request history. Actions that would edit, enable, diagnose,
rotate a secret, test, or delete the record again are unavailable.

A new managed record may reuse an identifier only when the current managed
record with that identifier is deleted. This is a recreate, not a continuation
of the deleted mutable state: it advances the generation, starts enabled, and
never inherits protected inputs. Supply again only the protected inputs required
by the new definition; a Provider may remain keyless or use deployment-owned
environment. A recreated Webhook receives a new one-time secret. Retained Provider/MCP
revisions and Schedule/Webhook run or request history remain attached for audit
and exact historical use. Forms from before deletion or recreation fail with a
conflict and must be reopened.

Configuration-owned identifiers remain reserved even when reconciliation has
retained a deleted configuration record. They cannot be claimed by a managed
create. Active managed identifiers also conflict. Recreate affects future
selection or admission only: it does not repin an existing Provider/MCP binding
or rewrite already admitted Schedule/Webhook work.

Administration → Providers combines two sources in one provider-ID namespace:

- `configured` rows come from effective `runtime.providers`; they are redacted
  and read-only;
- `managed` rows live in the selected state database and support create, edit,
  enable, disable, and delete.

Each managed edit creates an immutable revision. Changes affect new sessions and explicit replacements through
`/reset` and `/new`. Both commands also clear the previous manual model selection. Disable and
delete stop new bindings while retained revisions remain available to existing
exact bindings. A state-version conflict returns its original HTTP error and
requires reopening the page before retrying.

API keys and explicit ACP environment values are write-only. The page shows
only presence and environment variable names, and supports keep, replace, or
clear. Protected revisions require
`balda.security.key`; back up that exact key with the database.
Configured secrets remain deployment-owned and are never copied into managed
state.

Provider listing, editing, and validation are passive: they do not launch an
ACP process, call a hosted provider, authenticate, fetch Registry metadata, or
discover models. Managed `generic_acp`, explicit commands, command overrides,
and managed root selection are intentionally unavailable.

The selected agent provider is also outside the base startup readiness gate.
Backoffice remains available when `balda.provider` is empty or points to a
disabled, deleted, incomplete, or otherwise unusable managed provider, so an
administrator can repair it here. The first provider-backed operation resolves
and builds the current graph; failure is limited to that operation and does not
select a fallback provider. Retained encrypted-state integrity is an earlier
startup boundary: a missing or mismatched `balda.security.key` blocks startup
rather than exposing Backoffice against unreadable historical secrets.

## Web UI foundation

The foundation is:

```text
AdminLTE presentation
        +
Go SSR as authority
        +
HTMX as optional enhancement
        +
server-side security boundary
```

The pinned stack is:

| Component | Version | Responsibility |
| --- | --- | --- |
| Go `html/template` | Go 1.26.10 | Authoritative SSR and HTML fragments |
| AdminLTE | 4.9.1 | Shell and UI components |
| Bootstrap | 5.3.8 | Shared confirmation modal |
| HTMX | 2.0.10 | Browser navigation and fragment updates |
| Bootstrap Icons | 1.13.1 | Local icons |
| Vanilla JavaScript | Built in | HTMX lifecycle, focus, sidebar and create-form field visibility |

The shell adapts the AlaTooGuide Backoffice layout: a sticky utility top bar with the
current authenticated username, the sole Account navigation link and native
CSRF-protected sign-out; a branded permission-derived sidebar; a shared content frame; and a footer
in normal grid flow. The top bar and sidebar brand share the same height;
navigation scrolls content below the top bar so page headings remain visible.
The viewer identity is independent of an inspected user.
The sidebar groups authorized links by purpose: Workspace contains Overview and Agent;
Operations contains Plugins, MCP, Schedules, Webhooks, Aliases, and Fact memory; Administration contains Access and Audit.
It omits groups with no authorized links. Active administrators see all three;
active operators see Workspace while Account remains available in the top bar.
Nested Access, Plugins, MCP, Schedules, Webhooks, Aliases, and Fact memory pages keep their parent sidebar link active.
Desktop collapse hides the sidebar and expands content. Mobile navigation uses
an overlay with backdrop, Escape and focus containment.

Console, authentication and recovery use the Cobalt & Raspberry light theme from the Balda Backoffice Stitch project. The navigation rail is cobalt, primary actions are raspberry, and status labels use semantic colors.
`data-lte-color-mode="off"` disables OS-driven mutation. Shared CSS tokens and
primitives own surfaces, headings, controls, statuses, cards, tables, empty and
danger states. Review the synthetic component and full-layout examples before
changing runtime page layouts; see the UI review runbook.

Go templates are the only source of HTML. JavaScript must not assemble HTML.
Backoffice requires JavaScript for navigation, session refresh, and interactive forms.

HTMX may improve navigation and interaction, but it must not own
authentication, authorization, validation, or domain state. Those concerns
remain server-side and authoritative.

Eligible HTMX mutation forms expose a server-rendered live status. While a
request is pending, the form has `aria-busy=true`, its enabled submit controls
are temporarily disabled, and a repeated submission is ignored. Success,
failure, fragment replacement, and history restoration settle the form and
clear write-only inputs. Native forms keep normal browser submission and
navigation behavior; the server response remains the authority in both modes.

Tables that exceed their container keep horizontal scrolling inside the page.
Their scroll instruction is rendered with the page but is shown only after the
browser measures real overflow. Only then does the region become keyboard
focusable and reference the instruction. Wider non-overflowing tables receive
no extra tab stop or scroll announcement. This behavior is recalculated after
resize, HTMX replacement, and history restoration.

## Confirmation dialogs

Actions that require acknowledgement open a shared Bootstrap dialog with the
specific target, consequences, Cancel and the action button. Cancel, Close,
Escape and the backdrop leave the action unsubmitted. Affirmative confirmation
submits once; a later attempt needs fresh consent, including after an error.
Keyboard focus stays in the dialog and returns to the initiating control when
it remains available. The standard modal opens without a fade animation so
immediate dismissal and navigation cannot race its transition.

Ordinary settings remain checkboxes: hook enablement, MCP provider targets and
webhook delivery acknowledgement still select their own values. Conditional
confirmations keep their existing meaning: own credential/current browser
session revocation, changes to effective bot access, pending invitation
replacement, and running or testing an inactive definition. Enabling a plugin
does not introduce an acknowledgement.

Go templates author the dialog shell outside the replaceable/history content,
plain confirmation metadata on the relevant form and a disabled hidden consent
field with the server's exact name/value. The shared script presents text and
resumes the original native or HTMX form with its entered data, submitter,
versions and request keys. It does not generate HTML or authorize a mutation.
Consent is transient and cleared on cancellation, replacement and navigation;
malformed or unavailable confirmation machinery fails closed with a visible
reload message. Existing server acknowledgement, authority, CSRF/origin,
assurance and stale-state checks remain authoritative. Native password and
WebAuthn flows retain their transport and history restrictions.

## Packaging and frontend provenance

The Balda Go binary contains the Backoffice templates, CSS, JavaScript, icons, and
fonts. Node/npm as a frontend build or runtime dependency, an SPA router, a
separate frontend development server, and CDN-hosted runtime assets are
prohibited. The local QA preview is served by the same Go binary and uses the
same embedded templates and assets.
Application CSS and JavaScript use content-versioned asset URLs so a browser or
edge cache receives the matching files after a deployment. Static asset responses
use immutable caching; a change to either application file changes its URL.

Every vendored frontend dependency must be pinned with its exact version,
license, and SHA-256 digest in
`internal/apps/backoffice/internal/webui/static/vendor/provenance.json`.

## Rendering contract

Return an HTML fragment only when all of these conditions hold:

```text
HX-Request: true
HX-Target: main-content
HX-History-Restore-Request != true
```

The fragment contains only:

```html
<title>...</title>
<main id="main-content">...</main>
```

Every other request, including an HTMX history restoration request, receives a
complete HTML document. Every rendered response contains exactly one
`main-content` element. Links and forms targeting `#main-content` use
`hx-swap="outerHTML"` because the response includes the main element itself.

Use a buffered HTML writer. Do not commit response headers or status until the
template has rendered successfully.

## Mutations and errors

A successful mutation follows these response contracts:

| Request | Response |
| --- | --- |
| Ordinary form submission | `303 See Other` with `Location` |
| HTMX request | `204 No Content` with JSON `HX-Location`: local `path`, `target: "#main-content"`, `swap: "outerHTML"` |

Invitation issuance is the deliberate exception: return `200 OK` with the full
page for native forms or `#main-content` for HTMX, and `Cache-Control: no-store`.
Reveal the newly generated value in that response only; a redirect would need
credential persistence. Protected GET of the issuance URL redirects to user
detail without a secret. Reload, refresh, and history recovery expose only safe
metadata. The shared `.app-main` is the explicit HTMX history element so
complete history-recovery responses restore content without re-executing shell
scripts; HTMX history caching is disabled on binding detail and secrets are
cleared on pagehide. Native no-store POST history may require reopening the
issuance URL as GET; it redirects to metadata-only user detail. Cancel and identity retry retain the ordinary contracts.

Errors retain their original HTTP status. For an eligible HTMX fragment
request, an error replaces only `#main-content`; it must not replace the shell
or return a successful status.

Logout, CSV downloads, and WebAuthn interactions must disable HTMX boosting.
They use their native browser request and response behavior.

## Adding a page

Add pages in this order:

1. Implement authentication, authorization, CSRF protection, assurance,
   validation, and audit behavior in Go.
2. Add the server-side route.
3. Build navigation only from server-provided capabilities.
4. Use the shared AdminLTE shell and console view model.
5. Render through a buffered HTML writer.
6. Add the template to the explicit allowlist under
   `internal/apps/backoffice/internal/webui`.
7. Render exactly one `main-content` element. Links and forms targeting `#main-content` use
`hx-swap="outerHTML"` because the response includes the main element itself.
8. Do not assemble HTML with JavaScript.
9. Verify the full page, fragment, canonical URL, and error paths.

## Verification matrix

For every page or interaction, verify:

| Path | Expected behavior |
| --- | --- |
| Full-page navigation | Complete HTML document, canonical URL, one `main-content` |
| Eligible HTMX navigation | Only `title` and `main#main-content` |
| HTMX history restoration | Complete HTML document |
| Ordinary mutation | `303` with `Location` |
| HTMX mutation | `204` with `HX-Location` |
| Validation or authorization error | Original error status and correct full-page or fragment shape |
| Logout, CSV, or WebAuthn | Native non-boosted behavior |

## Optional administrator passkey 2FA

2FA is off by default, including after automatic upgrades. Each administrator
can enable it in **Account → Two-factor authentication**; operators continue
using password authentication. Bot bindings and admission are independent.
One passkey is active at a time. Use a browser with JavaScript and WebAuthn support
and an authenticator that supports user verification (PIN or biometric).
Password-only accounts also use the JavaScript-enabled Backoffice browser.

Set `balda.http.base_url` to the exact HTTPS origin, for example
`https://lab.example.org`, or `http://localhost:8095` for local development.
`balda.http.base_path: /balda` remains a separate setting. The RP ID is the
origin's hostname;
only that exact origin is accepted. IP origins, including the existing default
`http://127.0.0.1:8095`, cannot enroll keys. The default still starts and supports
password sign-in, and Account explains the unavailable enrollment capability.
Changing the hostname changes the RP: recover and register a new key rather than
expecting the old key to work. An enrolled administrator never falls back to
password-only access when verification is unavailable.

```yaml
balda:
  http:
    base_url: https://lab.example.org
    base_path: /balda
  backoffice:
    ceremony_ttl: 5m
```

`ceremony_ttl` must be positive and at most 15 minutes. Its environment
override is `BALDA_BACKOFFICE_CEREMONY_TTL`. Ceremony state is one-use, expiring and
bound to its browser, CSRF token, purpose, user and current authority.

- **Enable:** confirm the current password, then register and verify a passkey.
  The setting becomes enabled only after successful completion. Old browser
  sessions are revoked and the current browser receives verified access.
- **Sign in:** submit the password, then verify the passkey. Until verification
  finishes, the browser has no usable access or refresh credentials. Temporary
  passwords still require password replacement after both factors succeed.
- **Authenticated session:** after the sign-in assertion, Account, Access, Audit,
  MCP and other authorized routes use the current session. Refresh rotates access
  authority without another passkey challenge. Normal session expiry, revocation,
  role, CSRF and factor identity checks continue to apply.
- **Replace:** confirm with the current password, then register the new key.
  Only successful registration replaces the key and revokes old sessions.
  **Disable:** confirm with the current password. Successful removal returns to
  password authentication and revokes old sessions.
- **Cancel or retry:** cancelling the authenticator or leaving the ceremony
  keeps the factor setting unchanged. Retry while the ceremony is live, or
  cancel and start again. Unsupported browsers show guidance;
  they cannot bypass an enrolled factor. Authentication pages and ceremonies
  are native, non-boosted and excluded from HTMX history; responses use no-store.

Password change, Access password reset and `balda backoffice reset-password` preserve
an enrolled passkey. Losing the key requires an explicitly confirmed operation
by an administrator with host/database access, using the normal configuration:

```bash
balda backoffice recover-2fa --username superuser --confirm
```

Use the exact normalized username of an existing active enrolled administrator.
Unknown, disabled, operator, already-off and unconfirmed targets fail. This
maintenance operation opens and upgrades the selected database without starting
HTTP, MCP or channels. It atomically disables the factor, advances authority,
revokes browser sessions and writes an audit event. It leaves the password hash
and bot bindings intact and prints no password or session credential. Sign in
with the existing password and register a replacement key from Account.

Factor transitions and verification appear in Audit. The verifier dependency
and source reuse are documented in the
[WebAuthn dependency review](backoffice-webauthn-dependency-review.md).

## Plugins management

Administrators open **Operations → Plugins** at `<backoffice_path>/plugins`.
The **Installed** and **Marketplaces** tabs manage the global package catalog
shared with chat. Operators cannot read these pages or submit their actions.
Management uses the ordinary browser session; access refresh returns to the
requested Plugins page without an additional passkey prompt. The browser needs
JavaScript.

**Installed** lists **Name**, **Version**, **Marketplace**, **Enabled** and
**Actions**. Open a package to inspect its exact selected revision, origin
availability, activation outcome and runtime catalog/health independently.
Commands and skills expose names/descriptions; MCP servers expose
names/transports. Inspection uses retained metadata and never invokes a command
or test tool. Disabled packages remain inspectable.

A **Balda extension** marker beside an installed package name in the list and
detail means its selected revision's `plugin.json` declares
`extensions["dev.baldaworks.balda"]`. The marker can remain visible for a
disabled package or one with extension diagnostics. It does not indicate that
commands are usable or that the runtime is healthy.

**Marketplaces → Add marketplace** accepts these fields:

| Field | Meaning |
| --- | --- |
| **Name** | Unique configured marketplace identity used for selection. |
| **Source** | Existing supported local directory or Git repository source. |
| **Ref** | Optional Git branch or tag selector; unavailable for local sources. |
| **Sparse** | Optional Git-relative checkout paths, one per line; unavailable for local sources. |

Git fields appear when the Source is a Git source. Source is a transient write
input: it is cleared after submission and on browser history restoration, never
refilled on validation errors. Saved Source projections omit URL userinfo,
query and fragment values; local sources use a logical label rather than a host
path. Adding a definition does not fetch or install packages. These forms do
not provision Git credentials.

Use **Refresh marketplace** to materialize discovery. Opening a page does not
fetch Git or update discovery. **Last attempt** records the latest accepted
attempt, separately from **Last successful refresh**. A failed attempt displays
its bounded failure label and keeps earlier discovery as stale reference;
candidate review stays unavailable until Refresh succeeds. Duplicate plugin
names make discovery fail rather than selecting an arbitrary package. The
discovery table uses **Name**, **Version**, **Description**, **Installed** and
**Actions**. **Review install** selects the configured marketplace and
package explicitly, even when another marketplace publishes the same name.
The same **Balda extension** marker beside a discovered package name describes
that row's candidate revision. A stale row keeps the marker from its last
successful discovery until a successful refresh replaces it.

**Install plugin** and **Upgrade plugin** review an exact candidate revision;
source/content changes after review require reopening. Upgrade stays bound to
the installation's proven origin and preserves Enabled. Removing a marketplace
does not remove installed packages, but Upgrade becomes unavailable when its
origin cannot be resolved. An unprovable origin is unavailable with a bounded
explanation; the UI does not adopt a replacement origin.

**Disable plugin**, **Rollback** and **Remove plugin** require confirmation;
**Cancel** performs no mutation. Rollback selects an exact retained revision
and preserves Enabled. Remove excludes the installation from future catalog
selection while retaining revision archives and plugin data. Existing active
sessions keep their exact command, skill and MCP snapshot. Restore first tries
that snapshot; on failure, Balda may replace the saved ADK session with a fresh
one using current eligible capabilities. No management action itself resets a
session. New sessions and explicit `/reset` or `/new` lifetime boundaries select
current eligible catalog capabilities. The latter selects only when the queued
FIFO boundary runs and selects the active provider configuration, model and reasoning for the same workspace.

Enabled describes selection policy, rather than readiness. Current catalog,
runtime health and **Activation outcome** remain separate. If durable acceptance
succeeds but publication/completion fails, the page shows **Accepted; recovery
pending**, effective state and a reopen link; it suppresses mutation replay.
Ordinary lifecycle recovery reconciles the retained activation intent. A stale
form returns 409 with **Reopen plugin** or **Reopen marketplace** guidance.
Contextual HTMX errors preserve the error status and replace only a Plugins
main region, so validation, conflicts and pending state remain actionable.

Backoffice consumes its local `PluginsOperations` port through
`pluginbackofficeapp`, using the same global `pluginapp.Service` and catalog
serialization as chat. `plugincmd` owns neutral management values; `state` owns
full-state comparisons, generation fences and current browser authority plus
body-free audit at durable logical acceptance. Filesystem staging and runtime
publication happen outside that SQL transaction. One Balda process owns a state
directory; the in-process catalog lock does not coordinate independent processes
sharing its filesystem. No additional schema migration or listener is needed.

See [Plugins and session capabilities](plugins.md), the
[runtime contribution catalog](../architecture/runtime-contribution-catalog.md)
and [ordered browser review gates](backoffice-ui-review.md#plugins-layout-and-application-gates).

## MCP management

Administrators with a normal browser session can open **MCP** at `/mcp`.
Operators do not receive MCP navigation and cannot open the pages or submit
mutations. All forms use the current session CSRF token and same-origin guard;
the host rechecks current user, credential, MFA and browser-family versions
at the durable write boundary. MCP definition form intake is bounded to 1 MiB;
other browser forms retain their existing limits. The **Refresh state** form
has a separate 4 KiB limit because it accepts only the CSRF token.

Inventory combines configured and Backoffice-managed connections. It shows
source, transport, provider targets, tool availability and OAuth
status separately. **Available** reflects observed tools for the selected revision;
saving or storing an authorized grant does not establish readiness. An ordinary
Pending state is shown as **Not checked** for HTTP and SSE because no current
runtime observation establishes readiness. Pending stdio is shown as
**Starting**, where a local process may actually be starting. Inventory and
detail use the same transport-aware labels; established non-Pending meanings are
unchanged. Provider invocation, candidate probes, and explicit diagnostics do
not become background discovery authority. Recovery labels use exact current
grant/capture state and trusted upstream observations. Opening, reloading, or
navigating between inventory and detail with GET is passive: it does not connect
to an MCP server, run `initialize` or `tools/list`, discover OAuth metadata,
retry authorization, poll health, or write MCP state.

The shared **Active**, **Deleted**, and **All** views follow the managed
lifecycle contract above. A deleted managed server can be recreated with the
same public ID only when no configured server reserves it. Recreation creates a
new revision and does not inherit protected values, OAuth authorization, tool
observations, or readiness. Existing exact pins can still use their retained
revision; recreation does not move them.

`/mcp/new` creates a managed server. `/mcp/connections/{connection_id}` shows
its current state and editor. The immutable server ID must be unique across
both sources. Stdio uses a direct command, working directory and one argument
per line; HTTP and SSE use a URL and headers. Their OAuth settings are
managed separately in Backoffice when the definition is an eligible
Backoffice-managed remote with OAuth enabled.
The new-server form shows only the selected transport's fields
and excludes inactive draft fields from submission. Switching back retains the
draft until navigation or submission clears write-only values.
Choose all providers or specific configured providers. The editor supplies
explicit literal, protected and deployment-variable value sources. Keep retains
an existing value, Replace supplies a new value, and Remove deletes it. Existing
values are never prefilled. Protected replacement inputs are write-only and are
cleared after browser requests and history restoration. Save and reopen to add
more binding rows. When changing transport, remove incompatible bindings.

**Probe candidate** validates and discovers the proposed revision without
saving, publishing or selecting it. Full discovery has a ten-second caller
deadline, with earlier cancellation honored. Successful probing reports a tool count
and leaves runtime readiness unchanged. Probe inputs are cleared; enter them
again before saving. Saves redirect to the current detail. Conflicts return
409 and require reopening the editor. Errors retain their HTTP status and never
reflect submitted values or private transport errors. Native forms use 303;
creation is native even with JavaScript; eligible saved-editor HTMX mutations
use 204 with a local `HX-Location`. If a change commits but reading its current
state fails, the error response explicitly reports the saved change and offers
**Open saved connection**. Use that record to check its state instead of repeating
creation; the error status and write-only input clearing are preserved.

**Refresh state** on an existing, non-deleted detail is an explicit diagnostic
POST. It is available only through the normal authenticated administrator
session and requires the current same-origin CSRF token. The request supplies
only that token and the connection ID in the route; the server resolves the
authoritative current configuration definition or selected managed revision at
action time. The bounded check performs a protocol-valid `initialize` followed
by complete `tools/list` discovery, reports the exact tool count on success, and
always closes its transport and process resources. Connection, authentication,
protocol, timeout, cancellation, and cleanup failures produce the same fixed,
secret-free failure presentation.

The last secret-free result and check time remain visible on later passive GETs
for the exact checked revision while the Balda process is running. A definition
change does not inherit that observation; process restart clears it. If checks
overlap, an older request cannot replace the result of a newer check. It does not
save readiness, tools, failures, revisions, grants, or credentials durably; change
catalog/runtime health or provider/session attachment; or start OAuth discovery,
authorization, token refresh, or grant writes. Runtime-derived state remains
separate, such as **Not checked** when a remote has no current runtime observation.

Configuration-owned entries are read-only: browser editing, selection changes,
probe edits, lifecycle changes, deletion, and OAuth actions are rejected. Their
only action is the read-only **Refresh state** diagnostic; change their
definition or credentials in the host configuration. The dedicated
**Enable/Disable connection** and **Delete connection** controls apply only to
managed connections and require explicit confirmation. New managed connections
start enabled for their selected providers. **Save definition** preserves the
connection's enabled or disabled state. Selection changes affect new sessions;
existing sessions retain their exact revision until release. Deletion
tombstones the managed connection and does not erase retained revisions. Deleted
connection details expose retained metadata without edit, probe, diagnostic,
selection, or OAuth forms.

Backoffice owns the `MCPOperations` and `MCPAuthorizations` consuming ports and its HTML views.
`internal/apps/balda/mcpbackofficeapp` adapts the host's definition and catalog
owners to that port. Validation, encrypted values, durable authority fences and
readiness policy remain in their existing owners. Balda configures the port
before the Backoffice HTTP listener starts; startup stage ordering is unchanged.
The opt-in browser acceptance gate signs in through the existing `/login` form
with one-off administrator test credentials. It adds no token command,
credential issuer, pre-authenticated browser state, or login bypass, and keeps
those credentials out of rendered HTML, logs, traces, screenshots, and test
output.

### OAuth authorization

The **OAuth** section, status, and authorization actions appear only for a
non-deleted Backoffice-managed HTTP/SSE definition with OAuth explicitly
enabled. Managed definitions with OAuth disabled and every configuration-owned
definition are OAuth-neutral: they show no **Not configured** or
**Authorization required** status, no OAuth actions, and no OAuth remediation
after a diagnostic failure. A public or static-header server does not require
sign-in. For an eligible managed definition, availability shows whether tools
can be used while authorization status shows the saved service authorization.
Required-login guidance comes from current attachment or grant evidence, not
merely an empty grant.

When adding an HTTP/SSE server, use **Create and authorize in browser** or
**Create with device code** to save once and start authorization. **Create
server** and **Probe candidate** remain available for public/header-only
connections. If authorization cannot start after saving, **Open saved
connection** returns to that connection for retry; do not create it again.

On an eligible saved managed remote, **Authorize in browser** or **Authorize
with device** starts a native flow from its current trusted definition. A static
`Authorization` header conflicts with worker OAuth and must be removed in the
managed definition before authorization. Configuration-owned definitions never
enter this Backoffice OAuth flow.

Open **Client settings — optional** when the service requires a client ID,
authentication method, client secret or scopes. The operator enters service
account credentials at the external service, never in Balda. The authorization
is shared by the installation. Client secrets are encrypted and write-only. Browser authorization can use
supported server client registration when the ID is blank; device authorization
requires a pre-registered client and server support. Unsupported device flows
show an error; use browser authorization when the service supports that flow.
Leave **OAuth scopes · one per line** empty to use the access scopes advertised
by the protected MCP resource. If that metadata omits scopes, Balda does not
substitute every scope advertised by the authorization server. An explicit
resource selection remains narrow: selecting `tools:read` does not add
`tools:write`, `profile` or `email`.

When the trusted authorization server explicitly supports both `refresh_token`
and `offline_access`, Balda adds the renewal permission automatically, even if
the resource does not list it. Administrators select resource access; no manual
protocol scope setting is needed. Registration, authorization and renewal use
the resulting scope identity. An omitted token-response scope retains the
requested identity; an explicit response must grant the required resource
access. Refusing optional renewal permission does not invalidate working
resource access.

Browser authorization requires S256 PKCE. If discovery advertises
`authorization_response_iss_parameter_supported: true`, the callback must include
`iss`. Every supplied `iss` must exactly match the trusted OAuth issuer that
issued the MCP code, including when support was not advertised. An upstream
identity provider used for login does not replace that issuer.

The selected browser callback depends on the discovered capability:

- Advertised `true`:
  `<balda.http.base_url><balda.http.base_path>/backoffice/mcp/oauth/callback`.
- Omitted or `false`: the same URL followed by `/<issuer_sha256>`, where
  `issuer_sha256` is the full lowercase hexadecimal SHA-256 of the exact
  discovered issuer string encoded as UTF-8, with no added newline or URL
  normalization. This distinct callback permits a response without `iss`.

Balda verifies the actual callback path against the initiating attempt before
exchanging the code. Automatic client registration receives the selected exact
URI. For a pre-registered client, add that URI at the authorization server;
registering only the shared URI is insufficient for an omitted/false capability.
Use the configured public origin and deployment prefix. For example, calculate
an issuer-specific URI with synthetic deployment values:

```python
import hashlib

issuer = "https://issuer.example.org"
callback = "https://balda.example.org/balda/backoffice/mcp/oauth/callback"
print(f"{callback}/{hashlib.sha256(issuer.encode('utf-8')).hexdigest()}")
```

A change in issuer or advertised capability can change the URI needed by a new
attempt; update the external client registration before retrying. Distinct
callbacks provide the [OAuth mix-up fallback](https://www.rfc-editor.org/rfc/rfc9700.html#section-4.4.2.2)
when issuer-response support is unavailable. They rely on exact redirect
registration and do not provide all the guarantees of an explicit issuer
response; PKCE, state and browser-authority checks remain required.

Begin, cancel, disconnect and retry are native forms with the existing normal
administrator, current assurance, CSRF and same-origin checks. The callback uses
one-use protocol state bound to the initiating browser family and issuer. Browser
start also sets a host-only, HttpOnly callback credential with `SameSite=Lax`,
scoped to that callback and expiring no later than the current access credential
or attempt. Callback validation uses the same current administrator and fresh
assurance checks, then clears this temporary cookie. Ordinary session cookies
remain `SameSite=Strict`.

Every callback outcome redirects to a safe continuation page before rendering,
including access or assurance failures. Use **Continue to MCP** to return through
a local browser navigation; this restores ordinary Strict-cookie eligibility
after the external issuer's redirect chain. The page contains no code or state;
refresh and history never replay the callback. Device verification
instructions appear once in the native begin response. Status GETs show safe
progress only; if instructions are lost, cancel and start again. Pending attempts
live only in memory: host restart invalidates them and requires a new attempt.
Already saved encrypted worker grants survive restart.

Completion checks the original definition revision, current administrator
versions and grant generation in one database transaction. An edit during code
exchange or device polling prevents installation. After installation, the same
host policy binds the exact initiating revision outside protocol locks. A later
edit can reject that binding without assigning the saved grant to another
revision. Existing session pins and ready runners retain their exact identity.
Service authorization is shared for the exact connection, resource, issuer and
client identity. Reauthorization with that same binding and sufficient resource
access can repair its retained sessions without rewriting their revisions.
Reducing actual resource permissions can deny tools to historical sessions that
require them. Clearing an explicit scope choice selects resource metadata
defaults; it does not necessarily remove previously granted resource access.

A blank client ID may create a different client through dynamic registration.
That new identity does not replace an older pinned client's credentials. Retained
lifetimes stay on their exact prior binding. Reauthorize the same client identity
to repair compatible retained access, or issue `/reset` or `/new` to create an
empty local lifetime with the current eligible catalog at the same locator.
That explicit FIFO boundary may select the newer MCP revision/client binding;
it never rewrites the old revision or gives its calls the new credentials.
Provider configuration/reasoning, requested model preference and workspace remain
pinned. Success confirms local publication; later tool execution proves readiness.

A saved grant is renewable only when the server actually issues a refresh token.
The private MCP credential bridge renews it on demand near or after access-token
expiry, retaining rotated credentials securely; native providers receive only
the local bridge capability. Server capability advertisements alone do not
promise renewal. Without a refresh token, valid access remains usable until its
actual expiry, then requires a new sign-in. Revoked, refused or insufficient
renewal also requires sign-in; **Retry tool attachment** alone cannot create
missing authorization or renewal credentials.

**Authorized** means service authorization was saved; **Available** reflects
observed tool readiness. Inspect both states on the connection. **Retry tool attachment**
uses its saved current grant without repeating OAuth and keeps an unchanged binding
revision. It repairs local projection or requests current credentials after a
recorded credential failure; it does not discover MCP tools, restart provider
runtimes or change historical pins. A transient OAuth refresh failure makes the
exact connection **Tools unavailable** while retaining its saved authorization.
A successful subsequent credential request or **Retry tool attachment** clears
that credential failure without restarting MCP or changing its revision. It does
not establish remote discovery readiness; a later invocation may attach again.
Retry does not dispatch a tool request. **Revoke authorization** requires confirmation
and revokes every retained worker grant context, including existing sessions.
Run one active writer for worker grants; keep the deployment credential key with
the database backup. The credential key is the application-wide
`balda.security.key`; configure its format and deployment override as described in
[MCP credential configuration](configuration.md#protected-values-and-worker-grants).
No tokens, client secrets or local bridge capabilities belong
in logs, URLs used for recovery, exported read models or browser history caches.

## Schedules management

For the user-facing workflow, see [Schedules](../features/schedules.md).

Administrators with a normal browser session can open **Schedules** at
`<balda.http.base_path>/backoffice/schedules`. Operators cannot view or mutate
schedules. The
inventory lists recurring definitions from both `balda.scheduler.jobs` and
Backoffice, with source, UTC cron, a **Report to** column for the configured alias or locator,
enabled/runtime state, and next/last run times. Internal `@once` timers are not
listed. Opening a detail loads the instruction content only for that guarded
administrator page; the inventory omits it. HTML content and safe errors are
escaped. Forms use the current CSRF token and same-origin guard, and durable
writes recheck current administrator, credential, MFA and browser-session
versions. Session refresh returns to the requested Schedules page.

The versioned Core schedule inventory at `/api/core/v1/schedules` exposes
`report_to` when a delivery alias or locator is configured. The list response
omits instruction content.

The inventory defaults to **Active**; **Deleted** and **All** expose archived
managed definitions and their retained history. Creating the same ID after a
managed deletion recreates it at a newer generation with the newly submitted
definition. Earlier runs and last-run evidence remain visible, while a stale
pre-delete form conflicts. Active and configuration-owned IDs, including a
retained record for a removed configuration entry, remain reserved.

`/schedules?new=1` creates a Backoffice-owned schedule. IDs use lowercase
letters, digits, `_` and `-`, start with a letter or digit, and are fixed after
creation. The ID must be unique across sources. The form uses a five-field UTC
cron expression, content, a **Keep session between runs** checkbox, and one optional **Report to** field. Leave it empty
for no delivery, or enter a public `<channel_type>:<address_key>` locator
(including a direct-message locator) or a managed alias such as `main_chat`.
The form does not ask for a destination type. Each run starts in a new private
session independent of that destination unless **Keep session between runs** is
selected. The retained mode serializes cron and manual runs through one
schedule-private model context and workspace; it never reuses the destination
chat session. A supplied locator is checked for
syntax, but its external address need not exist when the schedule is saved or
run. An alias may be named before its mapping is created. Without a destination,
the output remains in run history
and no external report is sent. A new managed schedule starts enabled. The
selected report locator receives only the final
output or bounded failure message, never progress or interactive permission
questions. A permission request requiring a live conversation fails closed.
Saving an edit recalculates its next future slot while preserving its enabled
state. Confirmed disable prevents future due
selection; an already admitted or published run may finish. Confirmed enable
selects a new future slot. Confirmed delete archives the definition; its
detail and run history remain accessible at `/schedules/{id}`. Stale versions
or ID collisions return a conflict, and the editor asks the administrator to
reload. Invalid cron, alias name, or supplied locator leaves the prior
definition intact. Disabling a schedule preserves its retained session. Clearing
the checkbox or deleting the schedule removes that session after active work
settles; content and cron edits preserve it while the checkbox remains selected.

Configuration-owned schedules are read-only in Backoffice. Change their
definition in `.config/balda/config.yaml` and restart Balda. A removed config
entry becomes an archive so its history remains readable. A config ID that
collides with a managed or internal job aborts startup rather than changing
ownership. Managed definitions and enabled state survive restart and are never
deleted by config reconciliation.

**Run now** is available on active details for both sources and queues one
execution without moving the recurring cron slot. Running a disabled schedule
requires a separate confirmation. A duplicate submission from the same form
uses one request key and returns the same durable run; opening the page again
starts a new request. The newest-first history distinguishes scheduled and
manual triggers and shows queued, retrying, starting, waiting-for-execution,
running, delivering-report, succeeded, failed or canceled state. It includes failures before
command publication and terminal execution outcomes, with bounded failure
labels instead of raw provider errors. At admission, each run selects its report
locator from the current alias mapping and freezes it for retries, restart and
delivery. A missing alias creates a failed run; the recurring definition stays
active for the next cron slot. A manual failure does not move its cron cursor.
Opening a run shows the selected concrete locator, frozen input, and durable
provider output. Delivery status remains separate from
the output: a failed or pending send does not erase the result. After execution
and, when applicable, final delivery settles, Balda deletes the private session
and its runtime events and ephemeral workspace branch unless the frozen run
uses retained-session mode. A retained session stays private and is reused only
by the same schedule; interrupted cleanup
retries after restart without sending a second report. A canceled run without
a queued report closes without waiting for delivery. History is paginated and remains
available after deletion. A successful Run now redirect means admission, not
completion; refresh the detail to observe the result.

The shared state provider applies Goose SQL migrations for SQLite and
PostgreSQL before Backoffice or ingress starts. They classify existing
recurring rows as config-owned and `@once` rows as internal, add source and
version fences, and create the durable run ledger. Later SQL migrations
preserve optional report settings and add idempotent run-session cleanup state.
Back up the selected
database before upgrading. A migration failure aborts startup without running
the scheduler. Restoring an older binary after new managed schedules or runs
have been written requires a matching pre-upgrade database backup.

Backoffice owns the `SchedulesOperations` consuming port and SSR views;
`internal/apps/balda/schedulebackofficeapp` adapts the host-owned
`scheduledjobs.Management` use case. `schedulecmd` holds the transport-neutral
management values. `scheduledjobs` owns validation, source reconciliation,
admission and dispatch policy; `state` owns the SQL rows and transactional
authority/audit fences. Balda configures the port before the Backoffice
route starts on the shared listener, preserving the existing startup order.

## Webhooks management

For the user-facing workflow, see [Webhooks](../features/webhooks.md).

Administrators can open **Webhooks** at
`<balda.http.base_path>/backoffice/webhooks`. Operators cannot view or change
routes. The inventory combines routes from `balda.webhooks.routes`
and Backoffice, showing **Route name**, **Source**, **Webhook URL**, **Report to**, and
**State**. Config routes are read-only: edit their declarations in
`.config/balda/config.yaml` and restart Balda. Backoffice-managed definitions
and enabled state survive restart. The route name is fixed after creation and
unique across both sources. Names use `^[a-z0-9][a-z0-9_-]{0,63}$` for both
config and managed definitions. A name conflict fails
explicitly rather than letting one source silently override another.

Use `/webhooks?new=1` within Backoffice to create a managed route. Enter a
unique lowercase route name, a nonempty Go text/template prompt, and
one optional **Report to** value: a public `<channel_type>:<address_key>`
locator or a managed alias such as `main_chat`. The external address or alias
mapping may be added later. Without a recipient, output remains in request
history and no report is sent. The read-only **Webhook URL** updates as the name
is entered. Every route, whether config-owned or managed, existing or new,
uses `<balda.http.base_path>/webhooks/<name>` for inbound POSTs. There is no
editable or persisted per-route path. With explicit `balda.http.base_url`, the
inventory and detail show the complete public URL; otherwise they show the
canonical root-relative path and explain that the public origin is missing.
The browser authentication origin does not fill in the missing webhook origin.
Changing `base_path` changes every route address after restart. Each accepted
request runs in a new private session, independent of the recipient.
**Wait for report delivery before acknowledging the POST** requires a Report to value. Choose deduplication by
request ID, header, or request body hash; header mode also needs a header name.
The route starts enabled. Confirmed enable, disable, and delete affect new
requests; work already admitted retains its selected definition and concrete
recipient. Deletion archives the route and its history. An archived name cannot
be edited, tested, rotated, or admitted. A new managed route may recreate that
name at a newer generation when no configuration route reserves it. Recreation
generates a new one-time secret; it never recovers or reuses the deleted
credential. Earlier request history remains visible, and stale pre-delete forms
conflict. A removed config route is archived on the next restart and can reappear under its
original config identity. Stale definition versions require reopening the editor.

Creation generates a random secret for `X-Balda-Webhook-Secret`. Copy it from
the no-store creation response: the secret cannot be read again. A confirmed
rotation returns a new one-time secret and immediately invalidates the old
one for new external requests. The database keeps a verifier, not plaintext;
inventory, detail GETs, history, audit, logs, and browser history do not return
the secret. Config route authentication remains governed by config and is never
copied into the managed route table. Protect the listener with a private
network or trusted gateway even when a route has header authentication.

**Test POST** is available on non-archived config and managed route details.
It uses the current prompt and admission path with administrator browser authority,
without revealing or requiring the webhook secret. Testing a disabled route
requires separate confirmation; archived routes cannot be tested. Retrying the
same form submission reuses its request key. The newest-first, paginated
**Request history** includes accepted external and test requests, including
execution failures, with raw input, execution status, durable output, selected
Report to locator, and separate delivery state. Rejected requests create no
history row. Binary request bodies are displayed losslessly as hex. Older
admissions written before raw-body capture show **Input unavailable for this
older request**. A successful POST or test response means
admission; refresh the detail to see later execution or delivery results.

The shared listener binds `balda.http.listen_addr` on every `balda start`, even
with no enabled generic route. `balda.webhooks.enabled` controls
config-route availability only; each managed route has its own enabled state.
Unknown, disabled and archived names reject new external POSTs. Managed edits become
visible to new requests without restart; config edits require restart. A bind
failure or a route-name conflict aborts startup. Generic webhook routes
are separate from chat transport callbacks under `/gateway`; they keep their
own authentication and admission rules.
Route management uses the existing administrator browser session, CSRF and
same-origin checks, and transactional user, credential, MFA, session, and
definition-version fences. Audit events omit secret values.

The shared provider applies embedded Goose SQL migrations for SQLite and
PostgreSQL before ingress. The slug upgrade removes the route path column and
active-path index while preserving names, source, state, versions, prompt/report
settings, secret verifiers and request input/output history. Existing custom URLs
stop working; update senders to the canonical URL. Config declarations containing
`path` fail startup even when disabled, identifying
`balda.webhooks.routes.<name>.path`. Back up the
selected database before upgrading; migration failure aborts startup. Restoring
an older binary requires a matching pre-upgrade database backup; the removed
custom paths cannot be reconstructed. Backoffice owns the
`WebhooksOperations` consuming port and escaped views; `webhookbackofficeapp`
adapts `webhookmanagement` and `webhookapp`. The `webhookroutecmd` contract
holds neutral management values, `channel/webhook` handles HTTP transport,
`webhookapp` owns route selection, authentication, templates and admission,
`webhookfx` composes ingress, and `state` owns SQL persistence and guarded
authority/audit transactions. See [the runtime contract](job-runtime.md#inbound-webhook-contract-internal)
and [UI review](backoffice-ui-review.md#webhooks-layout-and-application-gates).

## Managed locator aliases

Administrators can open **Aliases** at
`<balda.http.base_path>/backoffice/aliases` to create, inspect, retarget, and
delete named report destinations. Operators cannot view or mutate
them. A name such as `main_chat` maps to one public locator such as
`telegram:-1003953132277:0`. Names use lowercase letters, digits, underscores,
and hyphens, begin with a letter, and cannot be `owner`, `collaborator`, or a
role-qualified selector. Names are fixed after creation. The locator is checked
for public syntax; its external address need not exist when saved.

`/aliases?new=1` creates a name, and `/aliases/{name}` edits its current locator.
The inventory and editor display the name and concrete locator separately.
Writes use the normal administrator browser authority, same-origin and CSRF
checks, current user/credential/MFA/session versions, and optimistic alias
versions. A stale edit returns 409 and requires reopening the alias. Deletion
requires confirmation. Deleted names are absent from the inventory and cannot
resolve; recreating a deleted name advances its version so old forms cannot
change the new mapping. Audit events contain the name and operation, not the
locator value.

The host-owned `aliases` service validates and resolves names; `state` persists
the mapping and checks authority and versions in the same SQL transaction as
the audit event. `aliascmd` carries neutral values. Backoffice owns only the
`AliasesOperations` consuming port and escaped views, bound by
`aliasbackofficeapp` before the HTTP listener starts. Current mapping changes
apply to future admitted schedule runs and webhook requests; accepted work
retains its selected concrete locator.

## Fact memory management

Administrators open **Operations → Fact memory** at
`<balda.http.base_path>/backoffice/memory`. This manages the existing single
global fact source used by all Balda sessions, MCP tools and the memory actor.
It has no per-fact owners, scopes or grants. Operators do not see the navigation
link and cannot access its routes. Management uses ordinary Backoffice
administrator authentication; it adds no passkey ceremony.

The inventory shows **Fact** and **Actions**. **Search facts** filters text
case-insensitively without changing memory; **Clear** restores the inventory.
**Add fact** opens `/memory?new=1`, and **Edit** opens `/memory/{fact_id}`.
Each editor has one **Fact** textarea. Save changes that fact only; Cancel
leaves memory unchanged. Multiline text stays one entry, including an existing
whole-file `MEMORY.md` import. Deletion requires **Confirm deleting this fact**.
There is no bulk clear, import or export action.

POST `/memory` creates a fact; POST `/memory/{fact_id}` edits it; POST
`/memory/{fact_id}/delete` confirms deletion. These suffixes are relative to the
Backoffice mount above. Fact IDs remain stable across edits. Edit and delete
forms carry the global memory version: any intervening accepted write, including
an MCP or actor append of another fact, makes the form stale. A 409 retains the
submitted text and old version and offers **Reopen this fact**; reopen and review
the latest state before saving again. There is no silent overwrite or automatic
retry of a stale edit.

Empty input returns 400, invalid/revoked authority or disabled memory returns
403, stale fact or authority versions return 409, a missing fact returns 404,
and unavailable/corrupt storage returns safe 503 feedback. Expired browser
authentication can return 401 through ordinary session recovery before the
feature runs. On an uncertain failure, reopen and check current memory before
retrying. Empty inventory and a search with no matches have distinct messages.
When `balda.memory.enabled: false`, the page explains the configuration state
and exposes no operative form controls.

Writes use existing browser authority, CSRF and same-origin checks. The SQL
transaction rechecks current user, credential, MFA and session versions, changes
the existing app-KV record and appends a body-free audit event atomically. Audit
contains actor, operation, fact ID and time, never the fact or search text.
Browser responses are private/no-store and do not enter HTMX history caching.

Accepted changes apply on the next active or restored session turn. Deleting
the last fact retains an initialized empty record, preventing file reimport,
and sends an explicit superseding empty-memory boundary. It does not reset the
session or delete historical conversation; historical prompts may still contain
previous facts. This is separate from optional locator-scoped session memory.

`memory` owns validation, ordered mutations and serialization through the same
Store used by runtime writers. `memorycmd` carries neutral values; `state`
owns guarded KV/audit persistence. Backoffice consumes `FactMemoryOperations`
through `memorybackofficeapp`, bound before startup. This feature adds no table
or schema migration. Run the ordered synthetic layout and isolated authenticated
browser checks in the [UI review runbook](backoffice-ui-review.md#fact-memory-layout-and-application-gates).

## Agent hooks management

Administrators open **Operations → Agent hooks** at `/hooks` under the
Backoffice mount. The page manages executable lifecycle definitions with
explicit enablement, event/provider/source selection, bounded argv and timeout,
optimistic versions, deletion confirmation, existing browser authority and
body-free transactional audit. Operators cannot read or mutate definitions.
Changes apply to the next matching event. See [Managed agent hooks](agent-hooks.md)
for event semantics, executable privileges, failures and ownership.

Native tool events (`PreToolUse`, `PostToolUse`) use the same guarded Agent hooks
editor. Its capability banner reports configured provider support and explains
new-session activation. Unsupported configurations return 400 with the submitted
draft intact. Tool-event matchers apply to the provider-native tool name.


## Skills management

Administrators open **Operations → Skills** at `<backoffice_path>/skills`.
Operators cannot inspect or mutate this global catalog. Ordinary browser login,
access refresh, CSRF and origin protections apply. Refresh returns to the
requested Skills page. There is no additional passkey ceremony.

The inventory separates managed standalone installations, existing global
standalone roots and plugin contributions. Duplicate names remain distinct;
unqualified selection is ambiguous and qualified selection identifies the exact
source. Plugin rows link to their owning Plugins page. Existing filesystem
skills are read-only here: management does not adopt, overwrite or delete them.
Workspace skills are session-scoped and are not enumerated globally.

**Install skill** accepts a local directory or Git repository **Source**, an
optional Git **Ref**, and a relative **Skill path** containing `SKILL.md`.
Use `.` when the source root is the skill. A repository may contain several
skills: only the chosen subtree is installed. No `plugin.json`, marketplace
index, Node runtime or `npx` installer is required. Review shows the skill's
metadata, content revision and resolved Git commit before acceptance. The
complete directory, including supporting resources, is retained without
executing its scripts. Acceptance rechecks that reviewed bytes are unchanged.

Source is private transient input. It is cleared on submission, errors and
history restoration, never refilled. Remote labels omit credentials, query and
fragment; local labels omit host paths. Configure source access on the host;
these forms do not provision Git credentials.

Managed payloads use Balda's immutable revision archive. The standalone archive
layout includes `<name>/SKILL.md` beneath the retained source
revision; accepted descriptors and private origins are stored in the shared
state database's versioned application metadata. Mutable staging is isolated
under `<state_dir>/skill-staging`. This does not take ownership of the runtime
account's existing `.agents/skills` or workspace directories.

**Review update** uses the recorded origin and retains Enabled. **Enable skill**,
**Disable skill** and **Remove skill** use retained revisions without fetching
the origin. Disable/remove require confirmation. Remove excludes the source
from new selection while retaining archived instructions/resources and session
pins. Management does not reset or repin existing lifetimes. New sessions and
explicit `/reset` or `/new` FIFO boundaries select current eligible catalog
capabilities; the latter selects the active provider revision and model for the same workspace.

GET pages read retained metadata only. **Refresh sources** explicitly rebuilds
eligible global roots with current managed/plugin/configured sources. Normal
complete catalog reconstruction during startup or another accepted catalog
operation also captures current unmanaged roots. Invalid refresh leaves the
last usable catalog and displays bounded diagnostics.

Stale forms or changed/expired reviews return 409 with reopen guidance. A
change committed before publication fails appears as **Accepted; recovery
pending** with distinct desired/current revisions. Do not repeat installation
or update. **Recover publication** rebuilds the current desired catalog from
retained descriptors without fetching managed origins or adding another
mutation audit. Startup performs the same recovery. Exact generation and the
complete enabled source set fence publication, including removal of the final
skill. One Balda process owns a state directory.

`skillapp` owns source/lifecycle policy, `catalogapp` owns capture and complete
publication, and the shared state provider owns guarded metadata/audit. The
Backoffice `SkillsOperations` port is bound by `skillbackofficeapp`; the Web UI
does not own catalog policy. There is no schema migration for this app-KV data.
Older binaries do not understand managed selections; deployment rollback needs
a matching state backup when retained managed capabilities matter.

For equivalent host-local automation while Balda is stopped, see
[Standalone skill management](skills.md). The `balda skill` CLI uses the same
review, optimistic state and publication lifecycle.

## Chat session archive

Administrators open **Workspace → Chat sessions** at
`<balda.http.base_path>/backoffice/chat-sessions`. Operators cannot read the
inventory, individual sessions or HTMX fragments, and do not see its navigation
entry. The ordinary browser login and refresh flow applies; there is no extra
factor ceremony. Every read rechecks current administrator and browser-family
authority, including credential/MFA versions and expiry.

The inventory contains individual conversational lifetimes, ordered by latest
observed activity (creation time before any messages). A successful reset or
close retains the earlier lifetime and its chat; exact durable restore continues
that same lifetime. Channel, location, locator, audience and root/topic/thread
are historical snapshots. Personal topics remain personal; group transcripts
show each actual speaker rather than assigning one group owner. Missing names
and location metadata stay explicitly unknown. **Active** describes the
stored session status, not provider connectivity. Pending and uncertain records make
no claim of successful activation. **Partial coverage** marks adopted sessions;
messages before capture began are not backfilled.

Search uses a literal, case-sensitive substring of session metadata (label,
location, locator and topic/thread label),
not chat text. Channel and lifecycle filters persist through **Older sessions**
keyset navigation, with at most 50 rows per page. Each detail at
`/chat-sessions/{archive_uuid}` shows the newest 100 messages chronologically
within that window. **Older messages** opens the preceding window. Previous/next
lifetime links use recorded predecessor relationships. Speaker names, timestamps,
plain multiline text and attachment names/kinds are escaped; attachments are
labels, without downloads or stored binaries. Private execution replay, internal
runtime identifiers, prompts, tools, reasoning, progress and credentials are not
browser projections.

These pages are passive SQL readers. Opening them cannot restore/create a
runtime, look up provider profiles, invoke a model, send a reply or change chat
state. Invalid IDs/filters/cursors return a safe 400; absent records return 404;
unavailable storage returns 503. Full pages and fragments retain private/no-store,
CSP, prefix-aware navigation and ordinary refresh behavior. There are no runtime
controls, composer, export or deletion actions. Archive rows follow the shared
database backup policy and have no automatic expiry.

Backoffice owns the `ChatArchiveOperations` consuming port and allowlisted SSR
views. `chatarchivebackofficeapp` binds the SQL-only `chatarchiveapp.Reader`;
`chatarchivecmd` holds neutral read values and `state` owns persisted summaries,
keysets and the current durable authority fence. Startup and lazy restoration
order are unchanged.
