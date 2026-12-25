# Server and daemon transport

Before upgrading to schema 36, finish active work, stop the server and
back up the SQLite database. Upgrade the server, all daemons, the CLI
and the desktop app together. An older server requires a copy of the
database from before the upgrade. Older daemons use a different frame format.

Migration 0036 converts existing registrations to bots and links past tasks
and sessions to those bots. New tasks can also run a coding runtime
directly on a project machine. The [desktop and CLI](desktop.md) send
the selected target to the server. The server resolves it before it
contacts the daemon.

The daemon opens `GET /v1/daemon` with its machine bearer token. The
server authenticates the HTTP upgrade. The server then acts as the ACP
client and the daemon acts as the ACP agent. Each WebSocket text message
contains one JSON-RPC 2.0 object. Use a string or an integer request ID.
Responses can arrive out of order. Notifications have no ID. The transport
uses the shared `acprpc.Peer` codec with an 8 MiB frame limit, up to 256
concurrent requests in each direction, and `$/cancel_request` cancellation.

## Connection

1. The server sends `initialize` with protocol version 2. The daemon
   returns its version, session capabilities and machine information
   in `_meta["solax.dev/machine"]`. The authenticated token determines
   the machine identity. A version mismatch returns `-32022`.
2. The server sends `session/list`. The daemon lists its open runtime
   sessions. For each entry the server checks `session/status` and uses
   `session/resume` to attach to the open session. The server reconciles
   these sessions with SQLite. A missing runtime can start again when
   the session has pending input.
3. The daemon uses WebSocket ping and pong for liveness. It sends
   `_solax/runtimes` when installed tools change. This notification
   updates the runtime inventory without replacing the session list.

## Session calls

| Method | Contract |
| --- | --- |
| `session/new` | Use the absolute daemon-side `cwd`, optional appended `systemPrompt`, and initial `configOptions`. The response confirms the requested session ID. |
| `session/resume` | Attach to an open session or start a runtime from its stored native reference. A state snapshot precedes the response. |
| `session/options` | Read the current selectors and commands for an open session. |
| `session/set_config_option` | The runtime advertises only its current selection. Other values require a new runtime configuration. |
| `session/prompt` | The server uses the claimed input batch ID as the idempotency key. The daemon returns it as `messageId` on acceptance. |
| `session/update` | The daemon sends the ACP update directly in `params`. A terminal idle state ends the turn. |
| `session/cancel` | The server sends a notification to interrupt foreground work. The write can complete before the runtime handles the interrupt. |
| `session/close` | Request runtime shutdown. The server retains the transcript and native reference. |

The server owns history. The daemon keeps a bounded queue of outgoing
notifications in memory. It drops live chunks while disconnected.
A WebSocket write does not confirm a database commit. A daemon process
restart loses its queue and in-memory prompt deduplication. A resume
with `replayFrom.type = "start"` has no retained daemon transcript to
replay. The daemon sends `replay_complete` and a foreground snapshot.
These notifications have no history sequence. The server stores only
sequenced, reliable updates and ignores duplicate session sequences.

## Solax metadata

| Key | Scope | Data |
| --- | --- | --- |
| `solax.dev/machine` | Initialize result | Runtime probes and remote directory roots |
| `solax.dev/session` | Runtime setup | Requested session ID, target, task, role, credential, runtime, workspace policy, native reference, concurrency limit, and last sequence |
| `solax.dev/routing` | Prompt | Input mode and reminders |
| `solax.dev/event` | Live session update | Sequence, timestamp and turn ID |

The server sends [SessionStart](../pkg/protocol/daemon.go) in
`solax.dev/session`. The `target_kind` field identifies the target.
The `runtime` field selects the coding CLI in both cases.

| Target | Session fields | Default concurrency key |
| --- | --- | --- |
| `direct` | `runtime` | `direct:<runtime>` |
| `bot` | `bot_id`, `bot`, `runtime` | `bot:<bot_id>` |

`SessionStart.SlotKey` uses the wire name `slot_key`. If it is set,
`SessionStart.Slot()` uses that key. Otherwise it uses the bot ID, then
the bot name (`bot:<name>`), then the runtime. The daemon applies
`max_concurrent` to sessions with the same key on that machine. Two bots
that use the same runtime have separate limits. Direct sessions on that
runtime share their own limit.

The server selects the role for each session. A task that the user starts
uses `interactive` and gets an expiring delegation token. The token is
bound to the owner, target, task, runtime session, and token epoch.
The subject is the bot ID or `direct:<machine_id>:<runtime>`. The
server checks that the session is open and the epoch is current. A
delegated task or workflow step uses `worker` and cannot delegate further.
Archived chat sessions never start a runtime.

The daemon supplies the Solax plugin or bundled skills to both roles.
Claude Code and compatible forks use a plugin directory. Pi loads an
extension. Codex and Antigravity receive the bundled skill instructions.
The plugin provides tools and instructions. The server checks authority
independently for each request.

Keep the session credential (`agent_token`) on the authenticated daemon
connection. Never log the setup parameters or forward them to desktop clients.

A missing session returns `-32002`. The server clears the live flag and
retries setup. Code `-32050` means the runtime has no free slot. The
server keeps the task queued. A transport failure leaves the claim
available for retry. Other application errors fail the delivery.

See [session setup](https://agentclientprotocol.com/protocol/v2/session-setup)
and the [prompt lifecycle](https://agentclientprotocol.com/protocol/v2/prompt-lifecycle).
The [pinned schema](../pkg/acp/v2/MAINTENANCE.md) defines the wire types used here.
