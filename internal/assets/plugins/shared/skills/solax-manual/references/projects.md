# Projects configuration

## What a project is

A project is a folder on one machine where worker agents execute tasks. Agents and projects are separate: multiple agents on the same machine can work in the same project.

## Machine affinity rule

- Every local project belongs to a single machine.
- A task in a project MUST use an agent on the **same machine** as that project.
- If the user asks to work on a project on machine B, pick an agent on machine B (or create a worker agent on machine B with `solax agent add ... --machine <B>` if none fits).

## Local projects vs managed projects

1. **Local project** (`kind: local`): an existing folder registered by the user.
   ```bash
   solax project add app ~/src/app --machine mac --desc "Go API and React UI"
   solax project edit app --desc "New description" --folder ~/code/app --name webapp
   solax project rm app     # removes registration only; files and past tasks stay
   ```
   Only the user (client token or Desktop) can add, edit, or remove projects. The Super Agent can list them with `solax project list`.
2. **Managed project** (`kind: managed`): created automatically when `solax task send <agent> "<prompt>"` (or `wf.task`) omits `--project`.
   - Solax creates a fresh folder under `~/.solax/projects/` on the agent's machine.
   - `solax task send` prints the generated project name; `wf.task` returns it as `outcome.project`.
   - Pass that project name to subsequent tasks that must share the same files.

## Super Agent workspace

The Super Agent runs in `~/.solax/super` on its own machine. It does not share project directories with worker agents and must not edit project files directly.
