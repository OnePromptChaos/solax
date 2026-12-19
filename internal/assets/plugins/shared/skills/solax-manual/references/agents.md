# Agents configuration

## Roles and permissions

- **Worker agent** (default): executes tasks dispatched by the user, the Super Agent, or workflows.
- **Super Agent** (`--super`): the single router that talks to the user.
- **What the Super Agent can do**:
  - `solax agent list`
  - `solax agent add <name> ...` on any approved machine (worker agents only; `--super` returns `403`).
- **What only the user (CLI client token or Desktop) can do**:
  - `solax agent edit <agent> ...`
  - `solax agent rm <agent>`
  - Set or change `--super`.

## Creating an agent

```bash
solax agent add <name> \
  --machine <machine-name-or-id> \
  --runtime <claude|codex|pi|custom-fork> \
  [--model <model>] \
  [--effort <level>] \
  [--max-concurrent <n>] \
  [--option KEY=VALUE ...] \
  --desc "<what this agent is good at>" \
  [--instructions "<system prompt rules>" | --instructions-file <path|->]
```

### Naming rules

- Names are case-sensitive Unicode text. Solax trims leading and trailing whitespace and rejects empty names and control characters.
- Each machine must have a unique name for each active agent. You can reuse a name on another machine or after you remove the agent.
- Quote names in shell commands, for example `solax agent add 'Go Reviewer 🦀' --machine mac --runtime codex`. For a name that starts with a dash, put the flags first and use `--` before the name.
- Use an agent ID or a unique name for `solax task send`, `solax agent edit`, and `solax agent rm`. If multiple machines have the same agent name, use `solax agent list` to find the ID on the intended machine.

### `--machine`

- Accepts a machine name or machine ID (`mch_...`).
- If two non-revoked machines share the same name, use the machine ID from `solax machine list`.
- Always pass `--machine` explicitly when creating an agent from the Super Agent.

### `--runtime`

- Built-in runtimes: `claude`, `codex`, `pi`.
- Custom runtimes: any `claude_compatible` binary configured on that machine's daemon (reported by `solax machine list`).
- Before creating an agent on a remote machine, verify in `solax machine list` that the machine reports that runtime as ready.

### `--model`

- Optional. Empty uses the runtime CLI's default model.
- Passed as `--model <model>` (`claude`, `pi`) or `model` in `thread/start` and `thread/resume` (`codex`).
- Changes apply to sessions started after the update.

### `--effort`

Optional reasoning/thinking depth override. Empty uses the runtime's default.

| Runtime | Supported values | How Solax passes it |
| --- | --- | --- |
| `claude` (and forks) | `low`, `medium`, `high`, `xhigh`, `max` | `--effort <level>` |
| `codex` | `minimal`, `low`, `medium`, `high`, `xhigh` | `config.model_reasoning_effort` on thread start/resume and `effort` on `turn/start` |
| `pi` | `off`, `minimal`, `low`, `medium`, `high`, `xhigh` | `--thinking <level>` |

- Reset to runtime default (user only): `solax agent edit <agent> --effort ""` or select "Runtime default" in Desktop.

### `--max-concurrent`

- Default: **4** concurrent sessions per agent.
- Must be a positive integer (`>= 1`).
- Limit is enforced per agent (machines have no global slot cap).
- Extra tasks for a busy agent stay `queued` and start in FIFO order when a session frees up.
- When an agent hits its limit and a new task arrives, the daemon evicts the longest-idle session of that agent. Later replies to an evicted task resume its session automatically.
- Tasks for other agents on the same machine do not wait.

### `--desc`

- Used by the Super Agent to route work.
- Write concrete scope: languages, frameworks, machine environment (for example "Linux GPU server", "macOS iOS builds"), and strengths ("Go backend implementation and tests", "strict security review").
- Editable by the user via `solax agent edit <agent> --desc "..."` or in Desktop.

### `--instructions` and `--instructions-file`

- Appended to the agent's system prompt after the Solax role prompt (`# Instructions`).
- Keep instructions concrete and operational: coding conventions, verification commands, output structure, and strict constraints.
- `--instructions` and `--instructions-file` are mutually exclusive. `--instructions-file -` reads stdin.
- Changes apply to sessions started after the edit.

### `--option KEY=VALUE`

- Repeatable runtime-specific key/value pairs. JSON literals (`true`, `3`, `{"a":1}`) are parsed as JSON; other values are strings.
- Legacy `pi` option `thinking=<level>` still works when `--effort` is empty.
- On `solax agent edit`, `--option` replaces the entire options map.

## Editing and removing (user only)

```bash
solax agent edit <agent> --desc "..." --model "..." --effort high --max-concurrent 4 --instructions "..."
solax agent edit <agent> --model "" --effort "" --instructions ""   # clear overrides
solax agent rm <agent>                                             # past tasks stay
```

In Desktop: open **Agents**, select an agent, edit **Model**, **Effort**, **Max concurrent**, **Description**, or **Instructions** directly.
