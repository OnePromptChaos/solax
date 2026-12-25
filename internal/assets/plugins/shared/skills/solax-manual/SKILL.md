---
name: solax-manual
description: Select projects, coding runtimes, and bots in Solax. Explain project sessions, delegation, machines, models, concurrency, and CLI settings.
---

# Solax manual

## Start a project session

A project is a folder on one machine. The user can open a session with any ready coding runtime on that machine. A bot is optional. It saves a runtime, instructions, and other settings for reuse.

```sh
solax machine list
solax project add demo ~/src/demo
solax chat --project demo
solax chat --project demo --runtime codex
```

The first chat command selects the first ready runtime. The second selects Codex. To use a bot, the user can open **Settings → Bots** in Desktop or run these commands.

```sh
solax bot add reviewer --runtime claude --desc "Reviews code"
solax chat --project demo --bot reviewer
```

## Session permissions

- In a **project session**, work directly in the project folder. You can delegate work and manage the child tasks and workflow runs of this session.
- In a **child session**, complete the assigned work directly. Do not delegate, run workflows, or manage other sessions.

Keep the credentials that the daemon provides. Do not read or replace tokens. Only the user can change Solax settings, machine, bot, or project registrations, and saved workflows. Show the user the setup command or Desktop page when a change is necessary.

## Delegate from a project session

1. Use `solax project list` to check the project machine. For a direct task, find a ready runtime with `solax machine list` and run `solax task send --runtime <runtime> "<prompt>"`. For a bot, use `solax bot list` and run `solax task send <bot-id> "<prompt>"`. Bot names can repeat across machines.
2. A child on the same machine uses your project by default. For another project, add `--project <project-id>` and choose a target on that machine.
3. Include the goal, paths, constraints, and checks. Sessions in the same project share files. Keep concurrent edits separate.
4. Tell the user the task ID. Continue independent work or end your turn. Solax returns the result to this session.

Use `solax task list` and `solax task show <task-id>` to inspect your tasks. Use `solax task reply <task-id> "<text>"` for a follow-up. Add `--steer` to guide a running turn. Use `solax task cancel <task-id>` to stop a child. Read the `solax-workflow` skill for runs that need several steps and user approval.

## Setup references

- [Bots](references/bots.md) covers names, runtimes, models, effort, concurrency, and instructions.
- [Projects](references/projects.md) covers local folders, managed projects, and machine selection.
- [Machines](references/machines.md) covers installation, pairing, approval, and Claude-compatible runtimes.
- [Settings](references/config.md) covers local files, environment variables, slash commands, and Desktop settings.
