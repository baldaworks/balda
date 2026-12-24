# Slack Agent Integration

Slack Agent is Balda's Slack integration. It uses Slack's `agent_view` over the
signed HTTP Events API. Balda serves plain HTTP; terminate public HTTPS in a
reverse proxy, ingress, or tunnel and forward the request without changing its
body.

## Slack App Setup

Create the connection under **Administration → Integrations → Add integration → Slack Agent**
in Backoffice, then use the two URLs for that ID. For filtering private
channels, see [required metadata scopes](reference/integrations.md).

1. Create a Slack app and configure it as an agent.
2. Install it to the workspace with `chat:write`, `im:history`,
   `app_mentions:read`, `channels:history`, and `files:read` bot scopes. Add
   `files:write` when Balda must deliver generated photos or documents. Add
   `groups:history` only when Balda must load context from private-channel
   threads. The bot must be a member of each public or private channel whose
   thread context it reads. `files:read` is required for files attached to the
   message that starts a turn and for files loaded from preceding thread
   messages. `files:write` is independent: it is used only for outbound media
   delivery, and omitting it does not disable text replies or inbound files.
   Slack adds the agent-specific `assistant:write` scope when the app is declared
   as an agent.
3. Enable Event Subscriptions and subscribe to these bot events:
   - `message.im`
   - `app_mention`
   - `agent_session_stopped`
4. Set the Events Request URL to
   `<balda.http.base_url><balda.http.base_path>/gateway/slack/{id}/events`.
5. Create a `/balda` slash command. Set its Request URL to
   `<balda.http.base_url><balda.http.base_path>/gateway/slack/{id}/commands`.

Slack validates the Request URL with a signed `url_verification` request. The
forwarding layer must preserve the exact raw body and the
`X-Slack-Request-Timestamp` and `X-Slack-Signature` headers.

## Connect an existing Backoffice account

In Backoffice Access, select the existing user and open that user's Slack binding
form. Balda verifies the configured bot's workspace and identity with `auth.test`.
Open its direct conversation and send the generated `bind_<token>` message, or
use `/balda start bind_<token>` there. The invitation is single use, expires in
24 hours, and preserves the selected user's role. Refresh bindings in Backoffice
to see the confirmed Slack account. No owner token is needed.

A workspace or bot mismatch, non-direct conversation, malformed invitation,
expired invitation or account conflict grants no access. Invitation messages
are handled before conversational processing and excluded from thread history.
If bot identity is unavailable, retry discovery in the Slack binding interface.

## Balda Configuration

The transport settings in these examples apply to initial import. For a
saved connection edit its settings and credentials in Backoffice.

Environment:

```env
BALDA_HTTP_LISTEN_ADDR=127.0.0.1:8095
BALDA_HTTP_BASE_URL=https://balda.example.com
BALDA_HTTP_BASE_PATH=/balda
BALDA_SLACK_AGENT_ENABLED=true
BALDA_SLACK_BOT_TOKEN=xoxb-...
BALDA_SLACK_SIGNING_SECRET=...
BALDA_SLACK_AGENT_ENABLE_STREAMING=false
```

Equivalent YAML:

```yaml
balda:
  http:
    listen_addr: "127.0.0.1:8095"
    base_url: "https://balda.example.com"
    base_path: "/balda"
  features:
    attachments:
      max_files_per_message: 10
      max_file_bytes: 26214400
      max_total_bytes: 52428800
      store:
        engine: local
  slack:
    bot_token: "xoxb-..."
    signing_secret: "..."
    agent:
      enabled: true
      enable_streaming: false
      suggested_prompts: false
```

The HTTP Events API requires the Bot OAuth Token and Signing Secret. No Slack
app-level token is required. User-token search, Canvas, file-search, and Slack
MCP scopes are not used by conversational ingress. With the example above, use
`https://balda.example.com/balda/gateway/slack/{id}/events` for Event Subscriptions
and `https://balda.example.com/balda/gateway/slack/{id}/commands` for `/balda`.

The attachment limit environment overrides are:

```env
BALDA_FEATURES_ATTACHMENTS_MAX_FILES_PER_MESSAGE=10
BALDA_FEATURES_ATTACHMENTS_MAX_FILE_BYTES=26214400
BALDA_FEATURES_ATTACHMENTS_MAX_TOTAL_BYTES=52428800
BALDA_FEATURES_ATTACHMENTS_STORE_ENGINE=local
```

The defaults are 10 files per message, 25 MiB per file, and 50 MiB across the
message. Values must be positive, and the total limit must not be smaller than
the per-file limit. The default `local` store writes content-addressed blobs
under `${balda.state_dir}/attachments`. Setting
`balda.features.attachments.store.engine` to `off` keeps text-only Slack turns
available but rejects a turn that contains files.

Event subscriptions and history scopes solve different problems:

- `app_mention` and `message.im` deliver explicitly addressed input;
- `channels:history` and optional `groups:history` allow an on-demand
  `conversations.replies` read after a thread mention;
- history scopes do not cause ordinary channel messages to be delivered as
  events or interpreted as turns.

## Messaging Behavior

After Slack ingress starts, Balda uses Slack `conversations.open` to resolve the
confirmed `superuser` binding to a direct conversation and sends the process
readiness message there. This best-effort notification is independent of agent
provider availability and does not create a Slack agent session. Failures are
logged with bounded integration/binding metadata and do not fail startup or
prevent readiness delivery to other integrations.

- Balda accepts human `message.im` events and explicit `app_mention` events in
  public and private channels. A DM may be text-only, mixed text and files, or
  an attachment-only `file_share`. A channel request may carry files but still
  requires an explicit app mention. Ordinary channel file shares,
  bot-originated events, hidden messages, edits, deletions, and unrelated
  subtypes are ignored, preventing response loops.
- Files on the triggering event are downloaded with the bot credential,
  persisted before the turn is published, and delivered to the provider in
  Slack payload order. Images are classified from their `image/*` MIME type;
  other files are documents. If any file fails validation, download, or
  persistence, Balda publishes no partial turn.
- Slack Connect `check_file_info` placeholders are resolved with `files.info`.
  A file that is inaccessible to the installed app is rejected without
  inventing content. Rate limits, Slack 5xx responses, network failures, and
  temporary storage failures ask Slack to retry; access, policy, unsafe URL,
  disabled-store, and size failures are acknowledged as terminal. Diagnostics
  contain safe reason codes and file IDs, never bot tokens or private URLs.
- A top-level DM message starts a Slack thread. Replies carrying `thread_ts`
  restore the same Balda session; different root timestamps remain isolated.
- In channels, every new Balda turn requires an explicit `@Balda` mention.
  This includes replies in Balda-created threads and threads created by humans
  or other agents. Ordinary channel messages never activate work, even when a
  Balda session already exists for that thread.
- For a mention inside an existing channel thread, Balda calls
  `conversations.replies` and includes the accessible discussion before the
  mention as bounded, author-attributed, untrusted background. The mention is
  kept separately as the current request; messages posted at or after its
  timestamp are excluded. Truncated context is marked explicitly.
- Files and images on those preceding messages, including file-only messages,
  use the same authenticated download, local persistence, and limits as files
  on the triggering mention. Files on the triggering mention consume the
  count and actual-byte budget first. Balda then considers deduplicated
  historical files newest-first within the remaining budget, while presenting
  retained historical attachments in chronological message and Slack file
  order after all current attachments.
- Historical file metadata remains inside the untrusted context block. A
  bounded `history_attachment_NNN` reference uses `supplied`, `duplicate`,
  `over_budget`, `unavailable`, or `unsupported` to explain each retained
  occurrence without exposing a private Slack URL, token, file body, or local
  path. A permanently inaccessible individual historical file becomes a safe
  marker and does not reject the current mention. A temporary Slack, network,
  or storage failure delays the whole turn so Slack can retry it without a
  partial durable publication.
- With attachment storage set to `off`, a triggering event that contains files
  remains terminal. A text mention with historical files still proceeds: the
  files are marked unavailable and the accessible text context is retained.
- A retryable history failure delays the turn and lets Slack retry the signed
  event. If history is permanently inaccessible because of scope, membership,
  or channel access, Balda still accepts the mention with an explicit
  context-unavailable marker instead of inventing the missing discussion.
- Balda delivers photo and document results from one non-empty regular local
  file. It rejects file-ID-only sources, URLs, directories, symlinks, missing
  files, and files larger than `max_file_bytes` before requesting an upload.
  Both media kinds use Slack's external upload flow: Balda obtains an upload
  ticket, streams the exact file bytes without attaching the bot credential,
  then completes the upload into the locator conversation and root thread.
  The filename, MIME type, and caption are preserved, and Slack's file ID is
  stored as the durable provider correlation.
- A definitive failure before completion can follow the normal retry policy.
  If the completion request may have reached Slack but its outcome is unknown,
  the durable delivery remains `sending` and is not retried automatically; an
  operator must resolve it to avoid posting a duplicate. Missing `files:write`
  fails only that media delivery. Diagnostics contain bounded stage, media
  kind, MIME class, byte count, settlement, and safe file-ID fields, never the
  local path, upload URL, token, caption, response body, or file bytes.
- The single configured Slack receiver uses workspace membership. Managed
  receivers additionally require a Balda grant for the specific bot before
  admitting a conversation, command or stop event. Use a direct invitation
  to grant access. A grant to one app cannot authorize a second app in the
  same workspace.
- `/balda locator` runs the shared Balda `locator` command and posts its result
  through the normal Slack delivery path. It returns the conversation-level
  reference `slackagent:c:<team_id>:<conversation_id>` because Slack slash
  payloads do not identify a thread. The command does not start an agent turn.
- `/balda model` performs a read-only exact-session model-control snapshot read
  (lazily opening the exact retained runtime on a provider-cold session) and
  returns a structured response listing available models in snapshot order with
  label and ID plus active/requested markers and requested/active state, up to
  64 models and fails closed when more than 64 are reported. `/balda model <model-id>` queues a
  same-provider change for that conversation while preserving its session
  context; successful live change, session/context-preserved replacement, and
  idempotent terminal replay return structured responses. Authorization,
  usage, and non-success results remain bounded plain text, and they do not
  reset the session.
- `/balda reset` and `/balda new` are bare aliases. They queue a new empty local
  conversation. At the FIFO boundary they select current catalog capabilities
  and the active provider revision and model for the same workspace.
  A manual model selection is cleared. Active model state is unknown until later
  provider attachment or execution.
  Provider use remains lazy, and success does not promise remote-history deletion.
- Slack Agent Session status is `processing` while a turn runs, `active` after
  completion or cancellation, `suspended` while Balda waits for user input, and
  `closed` when the Balda session closes.
- Balda derives the initial Slack Agent Session title from the first prompt.
- With streaming disabled, Balda replies through `chat.postMessage`. With
  streaming enabled, it uses `chat.startStream`, `chat.appendStream`, and
  `chat.stopStream` in the same thread.
- Slack's Stop button sends `agent_session_stopped`; Balda cancels the matching
  active turn and drops queued turns under the normal session cancellation
  rules.

## Sandbox Validation

Before production rollout, verify in a Slack developer workspace:

1. Slack accepts the Events Request URL challenge.
2. A request with an invalid signature is rejected and creates no Balda turn.
3. A human DM receives one response in the same Slack thread.
4. An app mention in both a public and private channel receives one response in
   the same thread. A follow-up creates another turn only when it mentions
   Balda again.
5. A mention inside a thread created by a human or another agent includes the
   preceding discussion, but not the triggering mention or later messages, as
   background context.
6. Unmentioned channel messages and bot/subtype events create no Balda turn or
   reply, including inside an existing Balda session.
7. The Agent Session title and processing/active states appear correctly.
8. The Stop button cancels active work.
9. Repeat the DM and channel tests with streaming both disabled and enabled.
10. Send an attachment-only image and a mixed text-plus-document request in a
    DM. Confirm each produces one response and the provider receives the
    persisted files in their original order.
11. Send a file with an explicit app mention in a public and, when configured,
    private channel. Confirm it produces one turn; confirm the same file share
    without a mention produces none.
12. Test one standard workspace file and an accessible Slack Connect file on
    the triggering event. For an inaccessible Slack Connect placeholder,
    confirm Balda creates no turn and logs only a safe terminal reason without
    a private URL or token.
13. Verify a request exceeding each configured count, per-file, and aggregate
    limit creates no turn. Temporarily set the attachment store to `off` and
    confirm file input is rejected while a text-only DM still succeeds.
14. In an existing channel thread, post an earlier document, image, and
    repeated reference to the same file, then explicitly mention Balda. Confirm
    the provider receives each accessible file once, current-request files are
    first, selected historical files are chronological, and the prompt contains
    matching bounded markers. Repeat with history exceeding the remaining
    budget and with an inaccessible Slack Connect file; confirm the mention
    still produces one turn with `over_budget` or `unavailable` markers. With
    storage `off`, confirm a text mention still succeeds with unavailable
    historical markers. Finally, repeat with a text-only thread and confirm its
    existing bounded context behavior is unchanged.
15. `/balda locator` posts a conversation locator, and `/balda locator extra`
    posts usage containing `/balda locator`; neither request starts a turn.
16. Trigger one generated image and one generated document. Confirm each is
    posted once in the originating root thread, keeps its filename and MIME
    type, and records a Slack file ID. Include a caption and confirm it appears
    with the file.
17. Attempt outbound delivery of a missing file, symlink, URL, and file larger
    than `max_file_bytes`. Confirm no Slack upload is requested and logs expose
    none of the source path or content.
18. Temporarily remove `files:write`. Confirm outbound media fails with a safe
    classified reason while a text-only response and inbound file request still
    work. Restore the scope before continuing.
19. In a controlled test environment, interrupt or force a server failure after
    the completion request is sent. Confirm the delivery remains `sending` and
    restarting Balda does not upload it again automatically. Resolve the record
    operationally; do not trigger an automatic replay.

Do not record tokens or signing secrets in logs, screenshots, or committed test
artifacts.

## Troubleshooting

- Receiver does not start: enable `balda.slack.agent.enabled` and provide the
  bot token and signing secret.
- URL verification or signatures fail: verify the signing secret and confirm
  the proxy preserves the raw body and Slack signature headers.
- Events do not arrive: confirm the app is configured as an agent, installed to
  the workspace, subscribed to the required events, and using HTTP Events API
  rather than Socket Mode.
- Slash commands fail: confirm `/balda` uses
  `<balda.http.base_url><balda.http.base_path>/gateway/slack/{id}/commands` and the
  reverse proxy preserves the path and raw request body.
- Replies or session states fail: inspect Slack API error codes and confirm the
  app has the required bot scopes.
- Current-message files fail: confirm `files:read`, conversation membership,
  attachment storage, and the configured count/byte limits. Missing access or
  a disabled store is terminal; temporary Slack, network, or storage failures
  are retried by Slack.
- Thread context is unavailable: confirm `channels:history` for public channels
  or `groups:history` plus app membership for private channels. These scopes do
  not require `message.channels` or `message.groups` event subscriptions. For
  historical files, also confirm `files:read`, attachment storage, and the
  shared count/byte limits. A permanent failure for one historical file is
  reported by a bounded marker; temporary access or storage failures retry the
  entire triggering event.
- Outbound media fails: confirm `files:write`, channel access, a non-empty
  regular local source, and `max_file_bytes`. A missing scope or invalid source
  does not affect text delivery. A delivery left `sending` after completion
  uncertainty is intentionally not replayed automatically.
