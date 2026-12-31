# Balda

[![test](https://github.com/baldaworks/balda/actions/workflows/test.yml/badge.svg?branch=main)](https://github.com/baldaworks/balda/actions/workflows/test.yml)
[![lint](https://github.com/baldaworks/balda/actions/workflows/lint.yml/badge.svg?branch=main)](https://github.com/baldaworks/balda/actions/workflows/lint.yml)

**A self-hosted engineering agent for team chat.**

Give Balda a task in Telegram, Zulip, Slack, or Mattermost. It works inside
your project with your chosen agent and tools, keeps the conversation context,
and returns work you can review: an answer, changed files, validation results,
or a commit.

Use it for everyday engineering questions, focused tasks in separate topics,
and longer goals that need several passes. Schedules and webhooks can start
work from external events, too.

[Core](core/) runs the agent and the administrative API.
[Backoffice](backoffice/) is the browser application. [Gateway](gateway/)
serves public REST, webhooks and messenger callbacks via JetStream. [API](api/) owns the shared contracts.
See [development setup](CONTRIBUTING.md) for module tasks.

## Choose a setup profile

Choose a profile before creating volumes. Both start without an AI provider
and use the same one-time administrator setup link.

| Profile | Download | Local build | Services |
|---|---|---|---|
| Simple | [compose.yaml](https://raw.githubusercontent.com/baldaworks/balda/main/deploy/simple/compose.yaml) | `task simple:local` → `dist/simple` | Core with SQLite and embedded JetStream, Backoffice |
| [Advanced](docs/reference/onboarding.md#advanced-with-docker-compose) | [compose.yaml](https://raw.githubusercontent.com/baldaworks/balda/main/deploy/advanced/compose.yaml) | `task advanced:local` → `dist/advanced` | Core, Backoffice, Gateway, PostgreSQL and NATS JetStream |

## Simple with Docker Compose

Download [compose.yaml](https://raw.githubusercontent.com/baldaworks/balda/main/deploy/simple/compose.yaml)
into an empty directory. Docker Compose pulls both public images by digest.
No checkout, registry login or local build is needed.

Run these commands in a terminal on the Docker host. Skip the download
if you already saved the file.

```sh
curl -fsSL https://raw.githubusercontent.com/baldaworks/balda/main/deploy/simple/compose.yaml -o compose.yaml
docker compose up -d --wait && docker compose exec core /usr/local/bin/balda setup-link
```

Open the private link within ten minutes. Save the generated password for
`superuser` or enter your own, then select **Get started**. You can sign in
before configuring a provider or connecting a bot. Simple runs Core and
Backoffice with local SQLite, embedded JetStream and Telegram polling.
For a [first Telegram reply](docs/reference/onboarding.md#first-telegram-reply), choose a default provider and link your administrator account to the bot.
See [setup and recovery](docs/reference/onboarding.md#simple-with-docker-compose)
for manual setup, restarts and backups.

### Build Simple from a checkout

Core and [Backoffice](backoffice/README.md) run as separate containers.
With Docker Compose and Task installed, run these commands at the repository root.

```sh
task simple:local
cd dist/simple
docker compose up -d --wait && docker compose exec core /usr/local/bin/balda setup-link
```

Use a fresh Compose project for a new installation. Keep the same project
name and volumes for later starts.

## What you can do

- **Work from chat.** Ask questions, request changes, and continue with follow-up
  messages in the same conversation.
- **Keep tasks separate.** Give each topic or thread its own session and context.
- **Run longer goals.** Start a GoalKeeper run with progress updates, validation,
  and a final result to review.
- **Use your preferred agent.** Connect Codex, Claude Code, OpenCode, Copilot,
  Gemini, or a configured hosted provider.
- **Connect your tools.** Add MCP servers, skills, and plugins for your workflow.
  [Skill commands](docs/commands.md#skill-skill-prompt) continue the shared topic
  conversation regardless of which participant invokes them.
- **Automate recurring work.** Start private runs from schedules and webhooks
  and send the results back to chat.
- **Manage it in a browser.** Backoffice brings together users, chat archives,
  integrations, schedules, and tools.

Balda runs on infrastructure you control, alongside your repositories and
configured agent runtimes.

## Get started

The guided setup below uses Telegram. You need Node.js/npm, a Telegram bot
token, and a supported agent CLI installed and authenticated. The Balda package
does not bundle agent CLIs. For Zulip, Slack, or Mattermost, follow the
provider setup guides below.

Install Balda and initialize it in your project:

```bash
npm install -g @baldaworks/balda
balda init
balda start
```

`balda init` creates your configuration, detects available agent CLIs, and
prints onboarding instructions and a generated Backoffice administrator
password. Save that password and follow the printed instructions to connect
your chat account.

Send your first task to the bot, then continue the conversation as you would
with a teammate. For a focused topic or a longer goal:

```text
/topic release-notes
/goalkeeper Prepare release notes for the changes since the last release
```

Use `/cancel` to stop the current turn. `/reset` and `/new` queue a fresh,
empty local conversation in the same workspace using the current catalog capabilities, provider revision and model.
A previous manual model selection is cleared. The active model remains unknown
until later provider attachment or execution.
The reset notice reports committed provider/configured-model/reasoning/MCP facts and labels a requested
model separately; it does not present those facts as an active runtime observation.
Both commands also work as the first command after a process restart: saved local
session state is restored inside the queue without a preliminary conversation turn.
Use `/status` to inspect the provider, requested and observed model state, session state,
and current turn without changing the runtime.
Use `/model` to list available models together with the requested preference and
current active observation, or `/model <model-id>` to queue a same-provider model
change while preserving the current session context. Bare `/model` performs a
read-only exact-session model-control snapshot read: on a provider-cold lifetime
it lazily opens the exact retained provider runtime (binding, snapshot, archive,
and identity) before querying the provider-neutral snapshot, while on a warm
lifetime it queries the existing runtime without resetting or replacing it.
Available models are shown in snapshot order with both label and ID (a blank
label still shows the ID), up to 64 entries; a snapshot reporting more than 64
fails closed. Entries are visibly marked when they are the active and/or
requested model, and requested/active state keeps `none (no explicit preference)`,
`pending`, `active`, `unknown (not attached)`, `provider observed`, and
`locally executed` semantics; active state is never inferred from requested
preference or configured/recipe defaults. Successful bare `/model` and
`/model <model-id>` responses use structured command responses (including
idempotent terminal replay), while authorization denial, usage errors, and all
non-success results remain bounded plain-text fail-closed responses. Bare
`/model` is read-only: it does not mutate durable metadata, journal/FIFO state,
history, or provider model state, and never resets the session. An unsupported
change leaves the current model and context intact; it never performs an
implicit reset.
Use `/provider` to read the committed provider without constructing a runtime, or `/provider <provider-id>` to switch providers through the session FIFO (first attempting capability-gated context fast-forward, and falling back to a fresh archive epoch with explicit context-reset reporting only when fast-forward is definitively unsupported).
Use `/status` to read durable status metadata without opening or restoring a
runtime or querying the model-control snapshot.
On a provider-cold lifetime, `/model` opens the exact retained provider runtime
lazily for both listing and model change, preserving the same session identity
and history.
Command availability varies by chat provider; see the
[command guide](docs/commands.md).

For the full setup, including Docker Compose, see
[getting started](docs/reference/onboarding.md).

## Connect your team chat

Open **Administration → Integrations** in Backoffice to connect multiple bots
without restarting Core. Choose the exact connection for user invitations,
aliases and scheduled reports. Before upgrading an existing installation,
read the [one-time import and rollback guide](docs/reference/integrations.md).

| Provider | Conversation scope | Setup |
| --- | --- | --- |
| Telegram | Direct messages and personal/group topics | [Onboarding](docs/reference/onboarding.md) |
| Zulip | Streams and topics | [Zulip guide](docs/zulip-webhook.md) |
| Slack | Agent DMs and mentioned channel threads | [Slack guide](docs/slack.md) |
| Mattermost | DMs and mentioned channel threads | [Mattermost guide](docs/mattermost.md) |

For managed connections, grant access to each bot separately. The same Balda
account can use several bots. See [command access](docs/reference/command-runtime.md#access-retries-and-identity).

## Make it fit your workflow

Choose your runtime in `.config/balda/config.yaml`. After the first import,
edit chat connections in Backoffice. A bootstrapped Core can start without a bot.

- [Configuration](docs/reference/configuration.md)
- [Telegram formatting](docs/telegram-formatting.md)
- [Backoffice](docs/reference/backoffice.md)
- [Schedules](docs/features/schedules.md)
- [Webhooks](docs/features/webhooks.md)
- [Goal-driven work](docs/goal-workflow.md)
- [Standalone skills](docs/reference/skills.md)
- [Plugins](docs/reference/plugins.md)
- [Agent hooks](docs/reference/agent-hooks.md)

## Documentation and development

Start with the [documentation index](docs/balda.md) for the complete reference,
or the [operations guide](docs/reference/operations.md) when maintaining an
installation.

Want to contribute? See [CONTRIBUTING.md](CONTRIBUTING.md), the
[test suites](docs/architecture/testing-and-evals.md#running-tests) and the
[architecture map](docs/architecture/index.md).

[GitHub Releases](https://github.com/baldaworks/balda/releases) ·
[npm](https://www.npmjs.com/package/@baldaworks/balda) ·
[MIT license](LICENSE)
