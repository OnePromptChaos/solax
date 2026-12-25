# Desktop and CLI transport

The desktop and CLI connect to `/v1/acp` with a client bearer token.
Both act as ACP v2 clients. The server is their agent. The server uses separate ACP
connections to the [daemon](daemon.md) and [Workflow Runner](workflow.md).
Only the server maps public sessions to those connections.

A CLI in a user-started project session can use its delegation token.
The server checks the owner, target, task, runtime session, token epoch,
and expiry. Direct child tasks and workflow runs are roots on this
private connection. Workflow steps stay attached to their run. A delegate
cannot open the parent session, subscribe to owner-wide updates or claim
another caller's draft. Machine, worker and legacy Super tokens cannot
open this connection.

Use one JSON-RPC 2.0 object per WebSocket text message. The limit is
8 MiB per message and 256 concurrent requests in each direction. The
server sends a ping every 30 seconds. Reconnect and resume after link
loss. A slow client can lose its connection. It can recover committed
events from the server.

## Setup

Send `initialize` first. Use protocol version 2 and an implementation
name and version. The server advertises session status, options and image
prompts.
The desktop advertises session commands and form elicitation. Both
peers use `capabilities._meta["solax.dev/desktop"] = {"version":2}`
for the [Solax extensions](../pkg/protocol/desktop.go).

Use `session/list` to page through the owner's root sessions. Use the
returned cursor as an opaque value. Each session has an opaque ID and an explicit
`_meta["solax.dev/object"]` with its kind, business ID, and root ID.
A child also has a parent ID. The runtime ID can change. Use it for
queue operations only.

For a task, `solax.dev/object` identifies the target with `targetKind`
(`direct` or `bot`), `machineId`, and `runtime`. A bot target also has
`botId` and `bot`. The optional `machine` field gives the machine name.
Use `projectId` to associate the session with its project. The REST task
and the task in `solax.dev/result` use `target_kind`, `machine_id`,
`bot_id`, and `project_id`. Display the bot name for a bot task and
the runtime name for a direct task.

| Method | Effect |
| --- | --- |
| `session/new` | Save a task or workflow draft. Supply an absolute `cwd`. The server resolves the effective workspace. |
| `session/prompt` | Insert a message in an open root. The first prompt consumes the draft and starts work. |
| `session/resume` | Open a root, announce its children and synchronize their state. |
| `session/status` | Report `open` or `saved` and the current foreground state. |
| `session/options` | Return configuration options and available commands for a session. |
| `session/set_config_option` | Use a client token to update `model` or `effort` for a writable task. |
| `session/cancel` | Interrupt foreground work. Send a notification. A child must have the advertised cancel capability. |
| `session/close` | Stop work in the open root and its descendants. Withdraw forms and discard unused drafts. Retain committed history. |

Closing a tab or losing a connection keeps work active. An ended
workflow needs a new run. A saved script is a template, separate from its
runs. The server exposes archived chats and their descendants for
read-only replay. It rejects new chat drafts and default chat requests.

## Requests and retries

To start a project session, send `session/new` with an absolute `cwd`.
Set `_meta["solax.dev/setup"].kind` to `task`. Choose one target.

For a direct session, specify a coding runtime. The project selects
the machine. An explicit `machine` must match the project machine.

```json
{"jsonrpc":"2.0","id":2,"method":"session/new","params":{"cwd":"/","_meta":{"solax.dev/setup":{"kind":"task","runtime":"claude","project":"demo"}}}}
```

For a bot session, specify the bot ID or a unique name. Omit `machine`
and `runtime`. The bot and project must be on the same machine.

```json
{"jsonrpc":"2.0","id":3,"method":"session/new","params":{"cwd":"/","_meta":{"solax.dev/setup":{"kind":"task","bot":"reviewer","project":"demo"}}}}
```

Use a project name or ID. The first prompt starts an independent task
root in the project folder. Send follow-ups to that root. A delegate
uses the parent project by default. A user request without a project
creates a managed project on the target machine. For a direct task
without a project, supply a machine name or ID.

For a workflow, set `kind` to `workflow`. Supply a `workflowName`,
inline `source` or a previous run ID in `resume`. Supply the arguments
in `_meta["solax.dev/target"].args` on the first prompt. A run that a
delegate proposes stays pending until a user approves it. Only users
can change saved workflows and manage machines, bots, and projects.

Prompt with text, resource links, or base64 image blocks. The runtime receives
links as Markdown text and receives image blocks directly. Workflow runs accept
only text descriptions and run arguments. A user can send a follow-up to
a direct child task by prompting its parent with the announced child ID
as the target. Only the child receives the text and image blocks in its
transcript. The parent retains the prompt receipt for retries. A workflow
alone controls input to its task steps.

```json
{"jsonrpc":"2.0","id":4,"method":"session/prompt","params":{"sessionId":"task/tsk_a","idempotencyKey":"follow-up-18","prompt":[{"type":"text","text":"Add a test."}],"_meta":{"solax.dev/target":{"sessionId":"task/tsk_b"}}}}
```

Use a new idempotency key of 1 to 255 characters for each submission.
After a lost response, resume the same root. Retry with the same key,
content, mode, target and arguments and a new RPC ID. The server
returns the same `messageId` for a committed prompt. It rejects
conflicting content. A request without a key has no retry guarantee.
The response confirms acceptance. An idle state ends foreground work.
The desktop can use `_meta["solax.dev/result"]` for the accepted
business object.

## History and live work

For full replay, send `replayFrom: {"type":"start"}` on the root.
The server announces each child before its events and sends one
`replay_complete` per session. It omits historical states and child
capabilities. It then sends current associations, settings and state
before the resume response. Without a cursor it skips history and
markers. The desktop discards transient chunks on link loss.

Use `session/update` for transcripts. Apply message patches by kind and
ID. A missing content field preserves the previous value. Null clears
it. A mirrored `session_message` links both sides of a delegation.
The `solax.dev/event` sequence belongs to one public session. The
`solax.dev/runtime` sequence belongs to a downstream runtime.
The desktop displays standard user, agent and inter-session messages.
A linked report includes the result or error in `content`. Its
`solax.dev/child` metadata can include a display code and the state at
the time of the report. The recipient and sender refer to each other
by message ID. The server projects a workflow step as a tool call.
When a turn ends without the last tool patch, replay marks the open
foreground tools as completed or cancelled. It omits old state updates.

The server sends `elicitation/create` with a session form for each
pending workflow question. The `solax.dev/step` metadata identifies the
workflow and step. Return `accept` with a text answer or an allowed
choice. A choice can include a note. The server commits the first
valid answer, acknowledges it to the submitting desktop with
`_solax/answer_result` and sends `$/cancel_request` to other windows.
An invalid answer can be retried. A declined or cancelled form leaves
the question pending until the next resume.

The `_solax/push` extension carries business updates for inventory and
queues. A withdrawn task input has a `user_message` patch with null
content. The desktop and CLI use REST for read-only task and workflow
details, templates, queue edits, and administration.

Use `GET /v1/machines` to check runtime availability. Use `GET /v1/bots`
to list configured bots. Refresh the list on a `bots.changed` push.
A client token can create a bot with `POST /v1/bots` and edit or remove
one with `PATCH` or `DELETE` on `/v1/bots/{bot}`. Use the bot ID if
the same name occurs on several machines. For object summaries, use
`GET /v1/objects/{type}/{id}` with `bot`, `machine`, `project`, or `message`.

## CLI

Start with `--project`. The CLI looks up the project machine and selects
the first runtime with `ok: true` in the order that the machine reports.
To choose a target, specify either `--runtime` or `--bot`. The CLI prints
the public session ID to standard error. To resume a task root that you
started, use `--session` alone with a public session ID, task ID, or task
number.

```sh
solax machine list
solax project add demo ~/src/demo
solax chat --project demo
solax chat --project demo --runtime claude "Review the login flow"
solax chat --session T-12 "Add a regression test"
solax task send --runtime codex --project demo "Run the tests"
solax task send --runtime pi --machine mac "Draft a release note"
```

Bots are optional. Manage them in Desktop under **Settings → Bots** or
use the CLI. Removing a bot keeps its task history.

```sh
solax bot add reviewer --machine mac --runtime claude
solax bot list
solax bot edit reviewer --desc "Reviews Go code"
solax chat --project demo --bot reviewer
solax task send reviewer "Review the tests" --project demo
solax recall --bot bot_123
solax bot rm reviewer
```

The CLI uses the same session methods for chat, task dispatch, replies,
transcript replay, workflow execution and answers. `task cancel` closes a
root task. To stop a delegated task permanently without closing its parent,
it sets `_meta["solax.dev/stopTask"]` on the child cancel notification.
A normal interrupt leaves the session available for another turn.

`solax watch` requests `watch: true` in the version 2 Solax capability.
The server snapshots the last committed sequence of each session at
initialization. It starts forwarding new events when a tree changes.
The subscription includes new roots. It does not replay earlier history
or recover events missed while disconnected. JSON output contains ACP
updates and business notifications, one object per line.

The old stream, chat REST routes, session events endpoint and REST calls
for task and workflow execution have been removed. See
[the HTTP endpoints](openapi.yaml).

## Database upgrade

Finish active tasks and workflows, stop the server and back up the
SQLite database. Upgrade the server, daemons, CLI and desktop together.

Migration 0027 adds drafts and prompt receipts. Migration 0028 builds
the public session tree and backfills history. It checks source counts
and foreign keys in the migration transaction. Inspect
`public_session_issues` for delegated work without an unambiguous
parent. Such work stays read-only in ACP.

Migration 0029 converts historical reports to linked session messages,
removes redundant transcript copies, preserves sequence numbers and
binds new drafts to the caller role and runtime. It recovers an old
result from stored records when the association is unambiguous.
Otherwise the original report text remains. Migration 0030 adds
`inputs.blocks_json` and `acp_prompts.content_json` to persist image
content blocks across delivery and replay.

Migration 0033 stores the public parent session ID of each delegated
task and workflow. Workflow steps retain the workflow as their parent.
Migration 0034 binds delegate drafts to the caller session and adds a
token epoch to each runtime session. Migration 0035 clears the former
global agent role and archives chat trees as read-only history. Start
a new project session to continue that work.

Migration 0036 copies the former agent registrations to `bots` and
preserves their IDs and settings. It records `target_kind`, `bot_id`,
`machine_id`, and `runtime` in tasks, sessions, and task drafts. Existing
tasks and sessions become bot targets. The migration discards task drafts
that lack a machine or runtime. For new direct tasks and sessions, the
database stores a null `bot_id`. The public API omits that field.
