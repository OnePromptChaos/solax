---
name: solax-workflow
description: Write and run Solax workflow scripts — TypeScript that starts tasks on agents, runs them in parallel, loops between agents until a check passes, and asks the user. Use when a job needs two or more dependent tasks, parallel tasks, or a review loop; not for one task.
---

# Solax workflows

A workflow is a short TypeScript script. The server runs it in a separate process with an embedded engine. The script starts tasks on agents, waits for their results, and decides what comes next. It can run for minutes or hours while you talk with the user. The server stores each step and resumes active runs after a server restart.

## When to use a workflow

- For one task, use `solax task send <agent> --project <project> "<prompt>"`.
- Use an agent ID or a unique name for `wf.task`. Agents on different machines can have the same name. Select the worker by machine and name from `await wf.agents()` and pass its `id` to `wf.task`.
- **Two or more tasks that depend on each other, parallel tasks, or a loop** (code → review → fix until the review passes): write a workflow.

## Steps

1. **Look for a saved workflow first**: `solax workflow list`. If one fits, run it: `solax workflow run --name <name> --args '<json>'`. Read one with `solax workflow list <name>`.
2. **Else write a script** (rules below) and start it from stdin. Do not write files:

   ```bash
   solax workflow run - --args '{"project":"app","pkgs":["internal/auth"]}' <<'EOF'
   export const meta = {
     name: "update-and-review",
     description: "Update packages, then review them",
     phases: [{ title: "Update", detail: "one coder per package" }, { title: "Review" }],
   };
   export async function run(wf, args) {
     const at = { project: args.project };
     wf.phase("Update");
     const changes = await wf.parallel(args.pkgs.map((p) => () => wf.task("coder", "Update " + p + ". Run its tests.", at)));
     wf.phase("Review");
     const review = await wf.task("reviewer", "Review these changes:\n" + changes.map((c) => c.result).join("\n\n"), at);
     return review.result;
   }
   EOF
   ```

   A syntax error comes back at once with its line. Fix it and run again.
3. **Tell the user the workflow ID (`wfl_...`) and what it does in one or two sentences. End your turn.** Workflows you create start in `pending` state so the user can review the visual blueprint in the Solax desktop app and click Approve to launch them. Do not wait, poll, or sleep. You get a message `[workflow wfl_...] <name>: done` (or `failed` / `rejected by the user`) when it ends.
4. **Answer questions.** A script can call `wf.ask`. You then get `[workflow wfl_...] <name> asks: ...`. Use the key in the reminder or in `solax workflow list <wfl_id>`. For a free-text question, use `solax workflow answer <wfl_id> --step <key> --text "<answer>"`. For a choice, run `solax workflow answer <wfl_id> --step <key> "<choice>" [--text "<note>"]`.
5. **Save a useful script** for next time: put it in a file and run `solax workflow save <file>`. It needs `meta.name` and `meta.description`.

Other commands: `solax workflow list <wfl_id>` shows the steps, log, and result of a run. `solax workflow cancel <wfl_id>` stops a run and its tasks.

**Resume a failed run.** `solax workflow run --resume <wfl_id>` starts a new run with the same script and the same args. It reuses matching successful task and reply results. Questions and timers start again. A new reply can only target a task from the current run. Give the task a new `stepKey` if it needs a fresh turn in the new run. To fix the script first, give the fixed script: `solax workflow run --resume <wfl_id> - <<'EOF' ... EOF`. `--args` replaces the args. Always resume from the run that did the work, not from a run that failed before its first step.

## Script rules

- Export `async function run(wf, args)`. `args` is the JSON of `--args`. Return a JSON value: it is the result you get back.
- Always export `const meta = { name, description, phases }`. `meta` holds plain data only.
- **`meta.phases` is the plan.** Before a phase starts, the user sees it as planned; then as running, done, skipped, or not reached. List the phases in order. At the start of each phase, call `wf.phase(title)` with the same title. Put a loop in one phase and give its limit in `detail`, for example `{ title: "Fix", detail: "up to 5 rounds" }`.
- The full API is in [references/workflow.d.ts](references/workflow.d.ts). Patterns are in [references/patterns.md](references/patterns.md). Read them before your first workflow.
- `wf.task` starts a task in a **new** session of the agent, in the folder of `opts.project` (`solax project list`). Without `project`, Solax launches a new empty project for the task; `outcome.project` names it. Agents that must see each other's work need the same project: pass `{ project: outcome.project }` to the next task. `wf.reply(taskId, text)` continues the **same** session, so the agent keeps its context. Reply only to a task that has finished.
- **Make the next step depend on data, not on words.** When code must read an agent's answer, pass `{ schema }` and read `outcome.data`. The server makes the agent answer with JSON that matches the schema.
- Each task prompt must stand alone: the agents do not see this conversation or each other. Say the goal, the context, the files, and what the answer must contain. When agents must see each other's work, tell them where it is (the same folder, or a git branch).
- `Date.now()`, `new Date()`, `Math.random()`, and timers throw: a replayed script must take the same path. Pass time values in `args`; wait with `wf.sleep(ms)`.
- Always bound a loop (for example 5 rounds), then `wf.ask` the user what to do.
- The script cannot read files, use the network, or import modules. It only calls `wf`.
- A failed task throws. Catch it, or pass `{ failOnError: false }` and check `outcome.state`. `wf.parallel` and `wf.pipeline` never throw: a failed item is `null`.
- Limits: 8 tasks run at once (more wait), 200 steps, 6 hours.
