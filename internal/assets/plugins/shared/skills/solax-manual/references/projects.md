# Projects

A project is a folder on one machine. Sessions in the same project share the files in that folder. Each session has a separate conversation.

## Start or resume a session

In Desktop, select the project and choose **New session**. Select a ready coding runtime on the project machine or an optional bot from **Settings → Bots**.

```sh
solax project list
solax machine list
solax chat --project demo
solax chat --project demo --runtime pi
solax chat --project demo --bot reviewer
solax chat --session T-12
```

The user can specify a project name or ID. The CLI selects the first ready runtime on the project machine unless the user specifies `--runtime` or `--bot`. Choose only one. To resume a session that you started, use `--session` alone with the public task session ID, task ID, or task number.

## Choose a target for a task

- Use `solax machine list` for coding runtimes or `solax bot list` for bots. Choose a target on the project machine.
- In a project session, use `solax task send --runtime <runtime> "<prompt>"` or `solax task send <bot-id> "<prompt>"` to delegate in the same folder.
- For another project, pass `--project <project-id>`. The project selects the machine for a direct task. Any explicit `--machine` must match it.
- In a workflow, pass `{ project: "demo" }` as the third argument to each `wf.task` that needs this folder.

## Local projects

A user can register an existing folder, update its registration, or remove it. Removing a registration keeps the files and past tasks.

```sh
solax project add app ~/src/app --machine mac --desc "Go API and React UI"
solax project edit app --desc "New description" --folder ~/code/app --name webapp
solax project rm webapp
```

## Managed projects

When a user runs `solax task send` outside a project session without `--project`, Solax creates a folder under `~/.solax/projects/` on the target machine. A bot selects its own machine. A direct task uses `--machine` or the local machine. A workflow task without `opts.project` also gets a managed project. Its result includes `outcome.project`.
