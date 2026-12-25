# Solax

English | [简体中文](README.zh-Hans.md) | [繁體中文](README.zh-Hant.md)

Solax runs coding runtimes and bots on your machines.

Open a project and start a session directly with any coding runtime
(`claude`, `codex`, `pi`, `agy`, or a Claude-compatible fork) on the
same machine, or pick an optional named bot with custom instructions and
defaults. The session can work directly in the project, delegate tasks
to runtimes or bots, and propose workflows. Results return to the
session that requested the work.

Solax takes ideas from [Multica](https://multica.ai), [Alma](https://alma.now),
[Kero](https://kero.sh), and other great apps.

Thanks to EGOIST and the [MyGo](https://github.com/egoist/mygo) contributors
for the toolkit we use to build the native macOS interface in Go.

> **Status:** early work.
> **THERE WILL BE BREAKING CHANGES.**

## How it works

Solax has four parts. One binary, `solax`, runs the server, the daemon
and the CLI. The desktop app is a separate binary.

| Part    | Command                                  | What it does                                                                                                                             |
| ------- | ---------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------- |
| Server  | `solax server run`                       | Keeps all state and routes messages. Has no LLM logic.                                                                                   |
| Daemon  | `solax daemon run`                       | Runs on each machine. Starts the coding runtimes and turns their output into one event format. Your code and credentials stay on the machine. |
| CLI     | `solax`                                  | Client commands for humans and for sessions.                                                                                             |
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

The daemon finds the coding runtimes (`claude`, `codex`, `pi`, `agy`) on
its machine by itself, and looks again every 30 seconds for CLIs that
were installed, updated or removed. `solax machine list` shows them.

Add a folder on the machine as a project:

```sh
solax project add app ~/src/app --desc "The web app: Go API and React UI"
```

You can start a session directly with any ready runtime on the project's
machine—no bot configuration is required first.

In the desktop app, click **New session** on Home (or press ⌘N), choose
**app**, select a coding runtime (or an optional bot), enter a message
and select **Start session**. Each session has its own history. Sessions
in the same project share files. Give concurrent tasks separate files to
edit.

In the CLI, pass `--project` to start a session directly with the first
ready runtime on that project's machine, or pick one with `--runtime` or
`--bot`. The CLI prints the session ID to standard error. Enter one
message per line. Press Ctrl+C to disconnect. To resume, use the public
session ID, task ID or task number from `solax task list` in place of
`T-1`.

```sh
solax chat --project app "Fix the login bug"
solax chat --project app --runtime claude "Add a regression test"
solax chat --session T-1 "Check edge cases"
```

To create an optional named **bot** with reusable instructions, model,
effort, or concurrency limits:

```sh
solax bot add coder --runtime pi
solax bot add reviewer --runtime claude \
    --desc "Reviews Go code and finds bugs"
```

Bot names can contain Unicode text, spaces, and emoji. Quote names in
shell commands, for example `solax bot add 'Go Reviewer' --runtime codex`.
Names are case-sensitive and must be unique on each machine. If several
machines have a bot with the same name, find its ID in `solax bot list`.
Use that ID for `solax chat --bot`, `solax task send`, `solax bot edit`
and `solax bot rm`.

Use `--desc` to help people and sessions select the right bot for a task.
Optional instructions (`--instructions` or `--instructions-file`) follow
the Solax role prompt. Change them with
`solax bot edit reviewer --instructions-file review.md`. New sessions
get the updated text. You can also set `--machine`
(default: this machine), `--model`, `--effort`, `--option KEY=VALUE`
(an option of the runtime, for example `sandbox=danger-full-access`) and
`--max-concurrent` (see [Run tasks in parallel](#run-tasks-in-parallel)).

To start work in the background, use `task send` with either a bot name
or `--runtime` (plus `--project` or `--machine`). Replace `T-1` below
with the number that the command returns.

```sh
solax task send --runtime claude --project app "Find bugs in internal/auth"
solax task send reviewer --project app "Review the auth patch"
solax task list
solax task show T-1
solax task reply T-1 "Fix the first bug"
solax task cancel T-1
```

When you run `task send` without `--project`, Solax creates a project in
`~/.solax/projects` on the target machine. A delegated task uses the
parent project by default. To delegate to another machine, specify a
project and a runtime or bot on that machine. `task reply --steer`
adds the text to the turn that runs now. `solax task events <task-id>`
prints the stored session events of a task.

To follow everything live, run `solax watch`. To see a bot and its
machine ID, run `solax recall --bot <id>`. Use one of `--bot`,
`--machine`, `--project`, or `--message` with the full ID.

Use the task number from `solax task list`. The full task ID still works.
The number is unique for each owner.

### Delegation

The daemon loads the bundled Solax plugin or skills for Claude Code,
compatible forks, Codex, pi and Antigravity. No manual installation is
necessary. The server grants permissions per session.

- A session you start can delegate tasks, propose workflows and manage
  its own child tasks and runs. Give each child a complete prompt. It
  does not receive the parent conversation.
- Child sessions and workflow steps can work in their project. They
  cannot delegate further. Only the workflow can reply to its own steps.
- You manage machines, bots, projects and saved workflows. A session
  needs your approval before its proposed workflow can run.

### Upgrade to schema 36

Finish active tasks and workflows. Stop the server and back up the SQLite
database before the first start of the new version. Upgrade the server,
all daemons, the CLI and the desktop app together. To return to the old
version, restore the backup.

Migration 36 renames `agents` to `bots`, adds `target_kind` (`direct` or
`bot`) with explicit `machine_id` and `runtime` columns on sessions,
tasks and drafts, and drops the retired global router role. Existing
bots remain available in projects, and direct runtime sessions can run
without creating a bot first. Previous chats remain read-only under
**Settings › Archived chats**.

**Database upgrade for early forks**

Upstream databases upgrade from `0018_super_chats` to `0019_task_number`.
Do not use this build with a database that lists `0017_task_number.sql` in
`schema_migrations`. That fork used version 17 for a different change.
Back up the database before you reconcile the migrations.
Keep the old server until you verify the upgrade on a copy.

### Run tasks in parallel

Each bot—and each direct runtime on a machine—runs up to 4 tasks at a
time by default. More tasks for that slot stay `queued`, and they start
in order when a session is free. Tasks for other bots or runtimes do not
wait. To change how many tasks a bot can run at the same time:

```sh
solax bot edit reviewer --max-concurrent 2
```

`solax bot list` shows the limit in the `MAX` column. The limit is per
bot (or per direct runtime per machine); a machine has no total limit.
The runtime process of a task stays after the task ends. When a slot is
at its limit and a new task starts, the daemon closes the session in
that slot that has been idle the longest. A later reply to that task
resumes its session.

### Slash commands

Text that starts with `/` is a command when the runtime of the agent
reports it:

```sh
solax task reply T-1 /compact
```

To start with a separate history, create another project session.
Commands that need an interactive terminal give an error.

## Workflows

A workflow is a TypeScript script. The server starts a separate process
from the same `solax` executable for each active run. The runner uses
the embedded Go engine and talks to the server over [ACP stdio](api/workflow.md).
You do not need Node.js, npm or a separate runner installation.

The script starts tasks with `wf.task`, runs them at the same time with
`wf.parallel`, and asks you a question with `wf.ask`.

If the runner exits unexpectedly, the server can replace it up to three
times. Recovery keeps the same run ID, the original deadline and the
recorded order of parallel results. The server reuses committed tasks
and answers. A script error ends the run.

```sh
solax workflow run review.ts --args '{"pkg":"internal/auth"}'
solax workflow list
solax workflow list <wfl-id>
solax workflow answer <wfl-id> --step <key> "<choice>" [--text "<note>"]
solax workflow answer <wfl-id> --step <key> --text "<answer>"
solax workflow cancel <wfl-id>
```

`solax workflow save review.ts` keeps a script under its `meta.name`;
`solax workflow run --name <name>` runs it again.

`meta.phases` is the plan of a script, and `wf.phase(title)` starts each
phase. Each run keeps its plan. `solax workflow list <wfl-id>` prints
it, and the desktop app shows each phase as done, running, planned,
skipped or not reached.

`solax workflow run --resume <wfl-id>` starts a new run. It reuses matching
successful task and reply results. Questions and timers start again.
Only tasks from the current run can receive new replies. Use a fresh
`stepKey` to start a new task. By default the new run uses the script and the
`--args` of the earlier run. Give a file to run a fixed script, or
`--args` to change the args.

Project agents use the `solax-workflow` skill to propose runs. Each
proposal stays pending until you approve it. Inspect the script and its
arguments in the desktop app. Approve there or run
`solax workflow approve <wfl-id>`. To preview a run of your own, add
`--preview` to `solax workflow run`.

### Forks of Claude Code

A CLI that speaks the stream-json of Claude Code runs on the Claude Code
runtime. Add one, or point the built-in `claude` at another binary, in
`~/.solax/config.toml`; the base name of the binary is the runtime name.
Restart the daemon after a change.

```toml
[runtimes]
claude_compatible = [
  "mycc",                  # on the PATH
  "/opt/tools/other-cc",   # a path: the runtime is other-cc
  "~/bin/claude",          # the claude runtime uses this binary
]
```

### Codex profiles

Use `--option profile=NAME` when you add a Codex bot. Solax reads
`NAME.config.toml` from the base `CODEX_HOME` and applies its settings
over `config.toml`. The profile can replace a base setting and keep the
other settings in the same table.

Solax runs Codex with a separate home for each session. It links the base
instructions, authentication, skills, rules, plugins and hooks when these
files exist. Session history stays in the separate home. Running
`codex resume` from the base home does not show those sessions.

### Antigravity CLI

Install `agy` on the daemon machine. Start a session directly with
`solax chat --project app --runtime agy` or add a named bot with
`solax bot add worker --runtime agy`. The runtime supports text prompts
and interrupts. It rejects image input.

### Runtime startup environment and binary overrides

You can configure startup environment variables and an optional custom binary
path for any runtime held by a machine's daemon. Edit them directly in the
Desktop app under **Settings → Machines → `<Machine>` → Coding runtimes**
(click a runtime to expand, edit, and save/reload), or on the machine in
`~/.solax/config.toml` (mode `0600`) with `solax set runtime`:

```bash
solax set runtime agy --env HTTPS_PROXY=http://127.0.0.1:7890 --env HTTP_PROXY=http://127.0.0.1:7890
solax set runtime claude --env HTTPS_PROXY=
solax daemon reload
```

```toml
[runtimes.config.agy]
binary = "~/bin/agy-wrap"         # optional binary path override

[runtimes.config.agy.env]
HTTP_PROXY = "http://127.0.0.1:7890"
HTTPS_PROXY = "http://127.0.0.1:7890"
NO_PROXY = "10.0.0.0/8"
```

Configured variables apply to both runtime probing and newly started sessions.
When `HTTP_PROXY`, `HTTPS_PROXY`, or `ALL_PROXY` is set, Solax automatically
keeps loopback addresses and the Solax server host in `NO_PROXY`. Setting a
variable to an empty string overrides an inherited host value. `solax config`
masks proxy credentials and sensitive environment values.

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

The desktop app provides a clean workbench for project sessions, live
transcripts, workflows, machines, bots and archived chats. Management
views live inside the VS Code-style **Settings** editor tab (⌘,). See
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

Migration 25 stores workflow questions, UTC wake times and task turns
separately. Finish active workflows before upgrading. Earlier task steps
lack the project fingerprint and input binding needed for safe replay.
Upgrade the server, CLI and desktop together. Answers require a step key.

Migration 26 records the current runner generation and result order.
Finish active runs before upgrading from version 25. If an active run
has two or more completed or failed steps, version 25 cannot tell which
result the script saw first. Recovery marks that run as failed and
preserves its history. Review its effects before starting another run.

## Credits

- [Multica](https://multica.ai): server, local daemon and
  CLI; agents use the same CLI as humans.
- EGOIST's [MyGo module](https://github.com/egoist/mygo/blob/main/go.mod)
  provides `ui` for the desktop interface and `i18n` for translations.
- [Kero](https://kero.sh) by EGOIST: the desktop layout,
  palettes and themes.
- [Alma](https://alma.now), and other great apps.
