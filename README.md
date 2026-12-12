# Solax

English | [简体中文](README.zh-Hans.md) | [繁體中文](README.zh-Hant.md)

Solax is an app for super-agent workflows.

You talk to one agent, the **Super Agent**. It gives tasks to coding agents
(Claude Code, Codex and pi) that run on your machines. When a task is done,
the result comes back to the Super Agent, and it replies to you.

Solax takes ideas from [Multica](https://multica.ai), [Alma](https://alma.now),
[Kero](https://kero.sh), and other great apps.

> **Status:** early work.

## How it works

Solax has four parts. One binary, `solax`, runs the server, the daemon
and the CLI. The desktop app is a separate binary.

| Part    | Command                                  | What it does                                                                                                                             |
| ------- | ---------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------- |
| Server  | `solax server run`                       | Keeps all state and routes messages. Has no LLM logic.                                                                                   |
| Daemon  | `solax daemon run`                       | Runs on each machine. Starts the agent CLIs and turns their output into one event format. Your code and credentials stay on the machine. |
| CLI     | `solax`                                  | Client commands for humans and for agents.                                                                                               |
| Desktop | [`apps/desktop`](apps/desktop/README.md) | Native macOS app, written in Go.                                                                                                         |

```text
 Desktop / CLI ──► Server ◄── Daemon (machine A) ──► Claude Code, Codex, pi
                          ◄── Daemon (machine B) ──► Claude Code, Codex, pi
```

Daemons connect out to the server, so a machine does not need an open port.

## Quick start

You need Go 1.27 or later, and at least one agent CLI
(`claude`, `codex` or `pi`) on your `PATH` or in a usual install
folder (`~/.local/bin`, Homebrew, nvm, bun).

Install the CLI:

```sh
go install ./cmd/solax
```

Run the server and the daemon on this machine:

```sh
solax setup local
```

You can run this command again at any time. It changes only what is missing.

The daemon finds the agent CLIs (claude, codex, pi) on its machine by
itself, and looks again every 30 seconds for CLIs that were installed,
updated or removed. `solax machine list` shows them.

Set up a Super Agent and one worker agent:

```sh
solax agent add router --runtime pi --super
solax agent add reviewer --runtime claude \
    --desc "Reviews Go code and finds bugs" \
    --instructions-file review.md
```

The Super Agent uses `--desc` to choose an agent for a task, so write it
clearly. The instructions (`--instructions` or `--instructions-file`)
are the system prompt of the agent: its sessions get them after the
Solax role prompt. They are optional. Change them with
`solax agent edit reviewer --instructions-file review.md`; a session that
starts after the change gets the new text. Other flags: `--machine`
(default: this machine), `--model`, `--effort`, `--option KEY=VALUE`
(an option of the runtime, for example `sandbox=danger-full-access`) and
`--max-concurrent` (see [Run tasks in parallel](#run-tasks-in-parallel)).

The Super Agent can set up worker agents, too: ask it for an agent, or
let it set one up when no agent fits a task. It runs `solax agent add`
with the same flags. Only you can edit or remove an agent, or set up the
Super Agent.

Set up a project, the folder where agents work:

```sh
solax project add app ~/src/app --desc "The web app: Go API and React UI"
```

The Super Agent uses `--desc` to choose a project, too. The Super Agent
itself works in `~/.solax/super`.

Talk to the Super Agent:

```sh
solax chat "Review the auth package of the app project"
```

Or give a task to an agent yourself:

```sh
solax task send reviewer --project app "Find bugs in internal/auth"
solax task list
solax task show T-1
solax task reply T-1 "Fix the first bug"
solax task cancel T-1
```

Without `--project`, Solax launches a new project for the task in
`~/.solax/projects` on the machine of the agent. `task reply --steer`
adds the text to the turn that runs now. `solax task events <task-id>`
prints the stored agent events of a task.

To follow everything live, run `solax watch`. To see an agent and its
machine ID, run `solax recall --agent <id>`. Use one of `--agent`,
`--machine`, `--project`, or `--message` with the full ID.

Use the task number from `solax task list`. The full task ID still works.
The number is unique for each owner.

**Database upgrade for early forks**

Upstream databases upgrade from `0018_super_chats` to `0019_task_number`.
Do not use this build with a database that lists `0017_task_number.sql` in
`schema_migrations`. That fork used version 17 for a different change.
Back up the database before you reconcile the migrations.
Keep the old server until you verify the upgrade on a copy.

### Run tasks in parallel

Each agent runs up to 4 tasks at a time by default. More tasks for the
agent stay `queued`, and they start in order when the agent has a free
session. Tasks of other agents do not wait. To change how many tasks an
agent can run at the same time:

```sh
solax agent edit reviewer --max-concurrent 2
```

`solax agent list` shows the limit in the `MAX` column. The limit is per
agent; a machine has no total limit. The agent process of a task stays
after the task ends. When the agent is at its limit and a new task
starts, the daemon closes the session of that agent that has been idle
the longest. A later reply to that task resumes its session.

### Slash commands

Text that starts with `/` is a command when the runtime of the agent
reports it:

```sh
solax chat /new                       # the Super Agent starts a new session
solax task reply <task-id> /compact   # compact the context of a task
```

`/new` (also `/clear` and `/reset`) is only for the Super Agent.
`/compact` works for all agents. The skills and commands that a runtime
reports work, too. Commands that need an interactive terminal give an
error.

## Workflows

A workflow is a TypeScript script that runs on the server in a sandbox.
It starts tasks with `wf.task`, runs them at the same time with
`wf.parallel`, and asks you a question with `wf.ask`.

```sh
solax workflow run review.ts --args '{"pkg":"internal/auth"}'
solax workflow list
solax workflow answer <wfl-id> "<choice>"
solax workflow cancel <wfl-id>
```

`solax workflow save review.ts` keeps a script under its `meta.name`;
`solax workflow run --name <name>` runs it again.

`meta.phases` is the plan of a script, and `wf.phase(title)` starts each
phase. Each run keeps its plan. `solax workflow list <wfl-id>` prints
it, and the desktop app shows each phase as done, running, planned,
skipped or not reached.

`solax workflow run --resume <wfl-id>` starts a new run that reuses the
successful steps of an earlier run and does the failed tasks again, for
example after an agent or its model was down. It uses the script and the
`--args` of the earlier run. Give a file to run a fixed script, or
`--args` to change the args.

The Super Agent writes and runs workflows itself with the
`solax-workflow` skill.

### Forks of Claude Code

A CLI that speaks the stream-json of Claude Code runs on the Claude Code
runtime. Add one, or point the built-in `claude` at another binary, in
`~/.solax/config.yaml`; the base name of the binary is the runtime name.
Restart the daemon after a change.

```yaml
runtimes:
  claude_compatible:
    - mycc                  # on the PATH
    - /opt/tools/other-cc   # a path: the runtime is other-cc
    - ~/bin/claude          # the claude runtime uses this binary
```

### Codex profiles

Use `--option profile=NAME` when you add a Codex agent. Solax reads
`NAME.config.toml` from the base `CODEX_HOME` and applies its settings
over `config.toml`. The profile can replace a base setting and keep the
other settings in the same table.

Solax runs Codex with a separate home for each session. It links the base
instructions, authentication, skills, rules, plugins and hooks when these
files exist. Session history stays in the separate home. Running
`codex resume` from the base home does not show those sessions.

### Antigravity CLI

Install `agy` on the daemon machine. Add an agent with
`solax agent add worker --runtime agy --dir /path/to/project`.
The runtime supports text prompts and interrupts. It rejects image input.

## Docker

Run `docker compose up -d --build`. The build compiles the server from
source. Compose publishes port `8740` on the local host.

The first start saves a client token next to the database. The default
path is `/data/server/client.token`. Keep the token private. If the first
start creates an owner but does not save the token, the next start issues
a new client token without replacing the owner. Set `SOLAX_DB` to choose
a database path or `SOLAX_LANG` to choose the language.

## Language

The CLI and the desktop app speak English or Simplified Chinese.

- CLI: `solax set lang zh-Hans` (or `en`, or `auto`). `auto` follows
  `$SOLAX_LANG`, then `$LC_ALL`, `$LC_MESSAGES` and `$LANG`.
  `$SOLAX_LANG` wins over the setting. Agent sessions always get English.
- Desktop: Settings › Look › Language. It follows the system by default.

## Add another machine

The server must listen on an address that the new machine can reach.
`solax setup local` and `solax server start` listen only on
`127.0.0.1:8740`; give them `--addr :8740` to accept other machines.

On the new machine, point the CLI to your server and start the daemon:

```sh
solax daemon start --server https://your-server:8740
```

The daemon prints a pairing code. Approve it from a machine that has a
client token:

```sh
solax machine approve <code>
```

## Desktop app

The desktop app shows the chat with the Super Agent, all tasks as live
transcripts, your agents and your machines. See
[`apps/desktop/README.md`](apps/desktop/README.md).

```sh
cd apps/desktop
go run .
```

## Repository layout

| Path               | Contents                                                      |
| ------------------ | ------------------------------------------------------------- |
| `cmd/solax`        | The `solax` binary                                            |
| `internal/`        | Server, daemon, CLI, auth, agent runtimes                     |
| `pkg/`             | Public packages: API client, event format (IR), wire protocol |
| `api/openapi.yaml` | REST API                                                      |
| `apps/desktop`     | macOS desktop app                                             |
| `tools/`           | Development tools                                             |

## Development

Each change must pass these checks:

```sh
go build ./...
go vet ./...
go test -race ./...
go run tools/stripcomments/main.go cmd internal pkg
```

Keep Go, SQL, JS and TOML sources free of comments. The last command
reports comments. Use `-write` to remove them. It preserves Go directives
and sqlc query annotations. For the desktop app, see
[`apps/desktop/README.md`](apps/desktop/README.md).

Commit messages use [Conventional Commits](https://www.conventionalcommits.org/).

### SQLite queries

Write server queries in [SQL files](internal/server/model/queries).
For a schema change, add a [migration](internal/server/model/migrations).
Set column types in [sqlc.yaml](internal/server/model/sqlc.yaml).
Run these commands from the repository root.

```sh
go generate ./internal/server/model
go test ./internal/server/model/... ./internal/server/service
```

The generator applies all SQL and Go migrations to an empty SQLite
database in memory. It writes `schema.sql` and runs the sqlc version
pinned in [generate.go](internal/server/model/generate.go). Include
`schema.sql` and the generated `*.sql.go` files in the same commit.
The pull request check repeats generation and checks for changes.

Use `model.Read` for a single read. Use `model.Snapshot` for reads that
must see the same data. Use `model.Atomic` for a write transaction.
Both callbacks receive a `*model.Queries` bound to the transaction.
Inside a callback, check for `sql.ErrNoRows` when a row can be absent.
The transaction maps database errors when the callback returns.

Declare timestamps as `DATETIME NOT NULL`. sqlc generates `time.Time`.
Both database connections use `_time_format=sqlite` and `_timezone=UTC`.
Migration 24 converts Unix milliseconds to UTC text. It maps the old
value `0` to Go's zero time. Back up the database before the upgrade.
Older servers cannot open the upgraded database.

## Credits

- [Multica](https://multica.ai): server, local daemon and
  CLI; agents use the same CLI as humans.
- [Kero](https://kero.sh) by EGOIST: the desktop layout,
  palettes and themes.
- [MyGo](https://github.com/egoist/mygo) by EGOIST: the native UI
  toolkit that the desktop app is built with.
- [Alma](https://alma.now), and other great apps.
