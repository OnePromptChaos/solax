# Workflow Runner transport

The server starts the same Solax executable in its internal
`workflow-runner` mode. Each active run has one child process and one
private ACP v2 session. The server is the client. The runner is the
agent. The [daemon](daemon.md) handles worker sessions separately.

The child uses the embedded MoeJS Go module. It has a private working
directory and no server credentials or database connection. The
server supplies the script on stdin. The script must use the workflow
API to call the server. Process separation does not provide an operating
system sandbox.

## Transport and lifecycle

Use newline-delimited JSON-RPC 2.0 over stdin and stdout. Keep
diagnostics on stderr. Each direction has its own request IDs and can
have up to 256 outstanding requests. Each frame can contain up to
8 MiB. The [Go types](../internal/workflowrpc/workflow.go) define the
private fields.

1. During `initialize`, both peers advertise extension version 2 in
   `capabilities._meta["solax.dev/workflow"]`. The client lists the six
   private methods and advertises `elicitation.form`. Check compatibility
   before sending source code.
2. The server sends `session/new` with an absolute `cwd`. The
   `solax.dev/workflow` metadata holds the source, arguments, deadline
   and optional run ID. The response includes the private session ID
   and script metadata. A check without a run ID ends here and rejects
   prompts. Only the child evaluates the module.
3. The server binds the session to one stored run and sends
   `session/prompt` with an idempotency key. The runner returns the
   inserted message ID. It reports progress through `session/update`.
   A notice can carry a sequenced log in `_meta["solax.dev/log"]`.
4. After the live running state, an idle update with `end_turn` carries
   the JSON result in `_meta["solax.dev/result"]`. An explicit JSON
   null is valid. The server checks the message ID, commits the result,
   closes the session and reaps the child.
5. To stop an active run, the server sends `session/cancel` and
   `session/close`. It allows two seconds for shutdown. Each peer
   cancels individual requests with `$/cancel_request`.

## Calls from the child

Each call carries the private `sessionId`. Each step has a stable
`stepKey` and a positive call sequence `seq`. The server derives the
actor from the bound run. The child cannot supply credentials, owner or
role. A repeat of the same step reuses its result or pending effect.

| Method | Effect |
| --- | --- |
| `_solax/dispatch` | Create a task and its initial input. Return a receipt after commit. |
| `_solax/reply` | Queue a follow-up for a finished task owned by this run. |
| `_solax/await` | Wait for the stored outcome of the named step. Only the session ID and step key are required. |
| `_solax/bots` | Return a snapshot of the owner's configured bots for `wf.bots()`. |
| `_solax/recall` | Look up an object by explicit type and ID. |
| `_solax/sleep` | Wait for the stored UTC wake time. |
| `elicitation/create` | Store a form question. The step fields are in `_meta["solax.dev/step"]`. Wait for a committed answer. |

For `wf.task(target, prompt, opts)`, the runner sends a bot name or ID
in `bot`, or a coding runtime in `runtime` with an optional `machine`.
The `project` field selects the folder and its machine. A direct task
without a project needs a machine. The outcome identifies the target
with `targetKind`, `bot`, and `runtime`. Use `bot`, `machine`, `project`,
or `message` for the type in `_solax/recall`.

The server currently allows 16 active runs and four concurrent script
checks. A run has up to six hours, 200 distinct steps and eight active
task turns. The original deadline includes time in the queue.

## Recovery and result order

Migration 26 adds a generation to each run. The server increments it
when it takes ownership of a run and before it starts a replacement.
It checks the generation in the same transaction as each runner write.
An old process cannot dispatch a task, change a step, append a log or
finish the run. User answers and daemon events belong to durable steps
and can still arrive while the runner is offline.

The server records the order of terminal step results in SQLite before
it sends them. The first order is 1. A duplicate gets its original
order. The call sequence `seq` identifies when the script started the
operation. The release order identifies when the script can observe the
result. They can differ.

| Response | Release order |
| --- | --- |
| Dispatch or reply receipt | None. The script is still waiting for the turn. |
| Await, bots, recall, or sleep result | `result.order` |
| Accepted question | `result._meta["solax.dev/order"]` |
| Stored step failure | `error.data.order` |

The Go event loop buffers out-of-order results before it settles JS
promises. If B originally won a race against A, B wins again even if
the response for A arrives first during replay. Validation errors that
create no step have no stored order. A conflicting step identity stops
replay before the server starts another effect at that position.

On a broken pipe or unexpected EOF, the server reaps the child and
starts a new private session. It allows up to three replacements per
run during one server lifetime, after 100, 200 and 400 milliseconds.
Cancellation and the original deadline interrupt this wait. Script
errors and invalid protocol messages fail the run directly.

On server startup, the server resumes active runs from the stored
source and arguments. It keeps the run ID, original deadline, answers,
timer deadlines, read snapshots and schema repair counts. The server
reuses committed task inputs even if the child missed the receipt.
An external operation performed by a worker can have its own retry
behavior.

An explicit `--resume` creates a new run. It can reuse matching
successful task and reply results. It starts a new sequence of releases,
asks questions again and starts new timers.
