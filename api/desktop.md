# Desktop and CLI transport

The desktop and CLI connect to `/v1/acp` with a client bearer token.
Both act as ACP v2 clients. The server is their agent. The server uses separate ACP
connections to the [daemon](daemon.md) and [Workflow Runner](workflow.md).
Only the server maps public sessions to those connections.

A CLI running inside Super can use its bound agent token. The tasks
and workflows delegated by that chat are roots on this private connection.
Their descendants stay attached. Super cannot read the parent chat, open
another chat, subscribe to owner-wide updates or claim a human draft.
The server rejects machine tokens, worker tokens and unbound Super tokens.

Use one JSON-RPC 2.0 object per WebSocket text message. The limit is
8 MiB per message and 256 concurrent requests in each direction. The
server sends a ping every 30 seconds. Reconnect and resume after link
loss. A slow client can lose its connection. It can recover committed
events from the server.

## Setup

Send `initialize` first. Use protocol version 2 and an implementation
name and version. The server advertises session status, titles, options,
and image prompts.
The desktop advertises session commands and form elicitation. Both
peers use `capabilities._meta["solax.dev/desktop"] = {"version":2}`
for the [Solax extensions](../pkg/protocol/desktop.go).

Use `session/list` to page through the owner's root sessions. Use the
returned cursor as an opaque value. Use the server's default chat, even
if it is on a later page. Each session has an opaque ID and an explicit
`_meta["solax.dev/object"]` with its kind, business ID, and root ID.
A child also has a parent ID. The runtime ID can change. Use it for
queue operations only.

| Method | Effect |
| --- | --- |
| `session/new` | Open a chat or save a task or workflow draft. Supply an absolute `cwd`. The server resolves the effective workspace. |
| `session/prompt` | Insert a message in an open root. The first prompt consumes the draft and starts work. |
| `session/resume` | Open a root, announce its children and synchronize their state. |
| `session/status` | Report `open` or `saved` and the current foreground state. |
| `session/options` | Return the current configuration options and available commands for a session or default setup. |
| `session/set_config_option` | Update the `model` or `effort` configuration of the agent bound to a writable chat or task. |
| `session/set_title` | Rename a chat. The server publishes the stored title. |
| `session/cancel` | Interrupt foreground work. Send a notification. A child must have the advertised cancel capability. |
| `session/close` | Stop work in the open root and its descendants. Withdraw forms and discard unused drafts. Retain committed history. |

Closing a tab or losing a connection keeps work active. A closed chat
can resume. An ended workflow needs a new run. A saved script is a
template, separate from its runs.

## Requests and retries

To open the oldest chat or create the first one atomically, send
`session/new` with `_meta["solax.dev/setup"] = {"kind":"chat","default":true}`.
Resume with replay to retrieve its earlier messages.

Omit `solax.dev/setup` for a new chat. Set `kind` to `chat` to supply
a title. A task draft takes an agent and an optional project.

```json
{"jsonrpc":"2.0","id":2,"method":"session/new","params":{"cwd":"/","_meta":{"solax.dev/setup":{"kind":"task","agent":"coder","project":"demo"}}}}
```

For a workflow, set `kind` to `workflow`. Supply a `workflowName`,
inline `source` or a previous run ID in `resume`. Supply the arguments
in `_meta["solax.dev/target"].args` on the first prompt.

Prompt with text, resource links, or base64 image blocks. The runtime receives
links as Markdown text and receives image blocks directly. Workflow runs accept
only text descriptions and run arguments. To address a task that Super started,
prompt its parent chat. Set the target to the announced task session ID. Super
decides how to follow up. Workflow steps control their own tasks.

```json
{"jsonrpc":"2.0","id":3,"method":"session/prompt","params":{"sessionId":"chat/cht_a","idempotencyKey":"follow-up-18","prompt":[{"type":"text","text":"Add a test."}],"_meta":{"solax.dev/target":{"sessionId":"task/tsk_b"}}}}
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
queues. A withdrawn chat message has a `user_message` patch with null
content. The desktop and CLI use REST for read-only task and workflow
details, templates, queue edits and administration.

## CLI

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

Upgrade the server, CLI and desktop together. The old stream, chat REST
routes, session events endpoint and REST calls for task and workflow
execution have been removed. See [the HTTP endpoints](openapi.yaml).

## Database upgrade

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
content blocks across delivery and replay. Back up the SQLite database
before upgrading a deployed installation.
