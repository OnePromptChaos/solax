---
name: solax-manual
description: Reference manual for Solax configuration, multi-machine setup, worker agent creation across machines, runtimes, models, effort levels, concurrency, projects, and CLI settings. Read this skill whenever the user asks about Solax settings or asks in natural language to create an agent (especially on another machine or with specific runtime, model, effort, concurrency, or options).
---

# Solax manual

Solax has four parts:

- **Server** (`solax server run`): stores all state and routes messages. It has no LLM logic.
- **Daemon** (`solax daemon run`): runs on each machine, probes installed agent CLIs every 30 seconds, and runs agent sessions locally. Code and credentials stay on that machine.
- **CLI** (`solax`): used by both humans and the Super Agent.
- **Desktop**: native macOS app for chat, tasks, workflows, agents, projects, machines, and settings.

## Reference map

Read the matching reference file before answering configuration questions or running non-trivial setup commands:

- [references/agents.md](references/agents.md): creating and configuring agents across machines (`--machine`, `--runtime`, `--model`, `--effort`, `--max-concurrent`, `--desc`, `--instructions`, `--option`, runtime effort levels, permissions).
- [references/machines.md](references/machines.md): multi-machine topology, exposing the server (`--addr`), pairing new machines (`solax daemon start --server`), approving/revoking machines, and `claude_compatible` runtime forks.
- [references/projects.md](references/projects.md): local vs managed projects (`~/.solax/projects`), machine affinity rules, `solax project` commands, and the Super Agent workspace (`~/.solax/super`).
- [references/config.md](references/config.md): `~/.solax/config.yaml`, `~/.solax/credentials.yaml`, environment variables (`SOLAX_HOME`, `SOLAX_SERVER`, `SOLAX_TOKEN`, `SOLAX_LANG`), `solax set`, slash commands (`/new`, `/compact`), and Desktop settings.

## Natural-language agent creation protocol (any machine)

When the user asks in natural language to create an agent on this machine or another machine:

1. Run `solax machine list` to get all machines, their approval state, online status, and reported runtimes.
2. Select the target machine by name or ID. Always pass `--machine <machine>` explicitly so the command never falls back to the Super Agent's own machine by mistake.
3. Verify the machine is `approved`, `online`, and reports the requested runtime (built-in `claude`, `codex`, `pi`, or a reported `claude_compatible` fork). If not, stop and tell the user what is missing; cite exact setup commands from [references/machines.md](references/machines.md).
4. Map the user's request to flags (details in [references/agents.md](references/agents.md)):
   - Use a Unicode name that is unique on the target machine. Quote the name as one shell argument.
   - `--machine <name-or-id>`: target machine.
   - `--runtime <runtime>`: runtime reported on that machine.
   - `--model <model>`: optional model override.
   - `--effort <level>`: optional reasoning effort supported by that runtime.
   - `--max-concurrent <n>`: optional concurrency limit (default is `4`).
   - `--option KEY=VALUE`: optional repeatable runtime options.
   - `--desc "<text>"`: clear routing description for future task dispatch.
   - `--instructions "<text>"`: focused role prompt and rules for the worker.
5. Run `solax agent add ...` immediately. Report the exact agent name, machine, runtime, and configured options back to the user.
