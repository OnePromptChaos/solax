# Server and daemon transport

Upgrade the server and its daemons together. Before the first start, stop
active work and back up the SQLite database. Migration 24 changes the time
columns. An older server requires a copy of the database from before the
upgrade. Older daemons use a different frame format.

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
| `solax.dev/session` | Runtime setup | Requested ID for a new session, agent, task, role, credential, runtime, workspace policy, native reference, concurrency and last sequence |
| `solax.dev/routing` | Prompt | Input mode and reminders |
| `solax.dev/event` | Live session update | Sequence, timestamp and turn ID |

Keep the agent token on the authenticated daemon connection. Never log
the setup parameters or forward them to desktop clients.

A missing session returns `-32002`. The server clears the live flag and
retries setup. Code `-32050` means the runtime has no free slot. The
server keeps the task queued. A transport failure leaves the claim
available for retry. Other application errors fail the delivery.

See [session setup](https://agentclientprotocol.com/protocol/v2/session-setup)
and the [prompt lifecycle](https://agentclientprotocol.com/protocol/v2/prompt-lifecycle).
The [pinned schema](../pkg/acp/v2/MAINTENANCE.md) defines the wire types used here.
