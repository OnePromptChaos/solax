---
name: solax-workflow
description: Propose Solax workflow scripts from a project session. Use for dependent tasks, parallel work, or a review loop that requires user approval.
---

# Solax workflows

Only a project session can propose a workflow to the user. In a child task, do the assigned work directly. Do not delegate or run workflow commands.

Use a workflow for dependent tasks, parallel tasks, or a loop. The server runs your TypeScript script in a separate process with an embedded engine. It stores each step and resumes active runs after a restart.

For one task, use `solax task send --runtime <runtime> "<prompt>"` or `solax task send <bot-id> "<prompt>"`. The task uses the parent project by default. Add `--project <project-id>` to select another project.

## Select a workflow target

Call `wf.task(target, prompt, opts)` to start a new session and wait for its first turn to end.

- **Direct runtime**. Use `solax machine list` to check which coding runtimes are ready. Pass `{ runtime: "codex" }` with `{ project: "demo" }` as the options. For a managed project on a specific machine, pass `{ runtime: "codex", machine: "mac" }`.
- **Bot**. Pass a bot ID, a unique bot name, or `{ bot: "reviewer" }`. Omit `runtime` and `machine` for a bot. Use `solax bot list` before writing the script. In the script, `await wf.bots()` returns a `BotInfo[]` with each bot's ID, name, machine ID, machine name, runtime, online status, and description. If a name occurs on several machines, select the bot by machine and name and pass its ID.
- The target and the project must use the same machine. Without `opts.project`, the task gets a new managed project. To share files between steps, pass `{ project: outcome.project }` to the next task. Keep concurrent edits separate.

The result is a `TaskOutcome`. It includes `id`, `sessionId`, `project`, `state`, and `result`. The optional fields `targetKind` (`"direct"` or `"bot"`), `bot`, and `runtime` identify the target. Read `data` for validated JSON and `error` for a failure. Use `wf.reply(outcome.id, text)` after a turn ends to continue the same session.

Use `wf.recall(type, id)` for an object summary and related IDs. The allowed values of `RecalledObject.type` are `"bot" | "machine" | "project" | "message"`.

## Propose a run

1. Check `solax workflow list` for a saved workflow. Inspect it with `solax workflow list <name>`. If it fits, run `solax workflow run --name <name> --args '<json>'`.
2. Otherwise, read the [script API](references/workflow.d.ts) and [patterns](references/patterns.md). Supply the script on standard input. Keep it out of the project files.

   ```sh
   solax workflow run - --args '{"project":"demo","pkgs":["internal/auth"]}' <<'EOF'
   export const meta = {
     name: "update-and-review",
     description: "Update packages and review the changes",
     phases: [{ title: "Update", detail: "One task per package" }, { title: "Review" }],
   };
   export async function run(wf, args) {
     const opts = { project: args.project };
     wf.phase("Update");
     const changes = await wf.parallel(args.pkgs.map((pkg) => () =>
       wf.task({ runtime: "codex" }, "Update only " + pkg + ". Run its tests.", opts)
     ));
     if (changes.some((c) => c === null)) throw new Error("A package update failed");
     wf.phase("Review");
     const summary = changes.map((c) => c.result).join("\n\n");
     const review = await wf.task("reviewer", "Review the changes.\n" + summary, opts);
     return review.result;
   }
   EOF
   ```

3. Fix any syntax error and submit the corrected script. Give the user the run ID (`wfl_...`) and explain the plan. The run stays `pending` until the user selects **Approve** in Desktop. End your turn. Do not poll or sleep. Solax sends a message when the run ends.
4. If the script calls `wf.ask`, get the step key from the reminder or `solax workflow list <wfl_id>`. Use `solax workflow answer <wfl_id> --step <key> --text "<answer>"` for text or `solax workflow answer <wfl_id> --step <key> "<choice>" [--text "<note>"]` for a choice.

## Manage a run

Inspect, answer, cancel, or resume only runs that belong to your session. Use `solax workflow list <wfl_id>` for steps, logs, and results. Use `solax workflow cancel <wfl_id>` to stop a run and its tasks. Only the user can save or change a workflow. A saved script needs `meta.name` and `meta.description`.

Use `solax workflow run --resume <wfl_id>` to start a new run from the run that did the work. The new run uses the same script and arguments unless you supply a new script on stdin with `-` or replace the arguments with `--args`. It reuses matching successful task and reply results. Questions and timers start again. A new reply can target only a task from the current run. Give a task a new `stepKey` if it needs a fresh turn.

## Script rules

- Export `async function run(wf, args)`. The CLI reads `args` from `--args` as JSON. Return a JSON value.
- Export `const meta = { name, description, phases }` as plain data. List phases in order. Call `wf.phase(title)` at the start of each phase. Keep a loop in one phase and specify its limit in `detail`.
- Give each task the goal, context, files, checks, and required output. A task cannot see other conversations. For structured output, pass `{ schema }` and read `outcome.data`.
- Use only `wf` to interact with the server. Scripts cannot read files, use the network, or import modules. Replay must follow the same path. Pass time values in `args` and wait with `wf.sleep(ms)`. Calls to `Date.now()`, `new Date()`, `Math.random()`, and timers throw errors.
- Limit each loop and use `wf.ask` if the work needs more rounds.
- A failed task throws. Catch the error or pass `{ failOnError: false }` and check `outcome.state`. Both `wf.parallel` and `wf.pipeline` return `null` for a failed item.
- A run can have up to 8 active task turns, 200 steps, and 6 hours of execution.
