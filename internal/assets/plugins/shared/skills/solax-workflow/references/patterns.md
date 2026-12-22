# Workflow patterns

Use bot IDs from `solax bot list` or direct targets such as `{ runtime: "codex", machine: "mac" }`. Select a target on the project machine for each task.

## Fan out, then review (pipeline)

Each package goes through code and then review, with no wait between stages.

```ts
export const meta = {
  name: "update-and-review",
  description: "Update each package and review each change",
  phases: [{ title: "Code" }, { title: "Review" }],
};

const VERDICT = {
  type: "object",
  properties: { pass: { type: "boolean" }, issues: { type: "array", items: { type: "string" } } },
  required: ["pass", "issues"],
};

export async function run(wf: Workflow, args: { pkgs: string[]; goal: string; project: string }) {
  const results = await wf.pipeline(
    args.pkgs,
    (pkg: string) => wf.task({ runtime: "codex" }, `In ${pkg}: ${args.goal}. Run its tests. Say which files you changed.`, { project: args.project, phase: "Code", label: pkg }),
    (change: TaskOutcome, pkg: string) =>
      wf.task("reviewer", `Review the change in ${pkg}:\n${change.result}`, { project: change.project, schema: VERDICT, phase: "Review", label: pkg }),
  );
  return results.map((r, i) => ({ pkg: args.pkgs[i], pass: r?.data.pass ?? false, issues: r?.data.issues ?? ["failed"] }));
}
```

Use `wf.parallel` instead when the next step needs **all** results at once (for example, to remove duplicates).

## Repeat a review with two bots until a check passes

The coder and the reviewer each keep one session (`wf.reply`), so they remember the earlier rounds. The user decides what to do at the end of the loop. `wf.round` marks each round, so the user sees "round 2 of 5" while it runs. `wf.round(null)` ends the loop before the question.

```ts
export const meta = {
  name: "fix-until-pass",
  description: "Fix and review changes until they pass",
  phases: [{ title: "Fix", detail: "Up to five rounds" }],
};

const VERDICT = {
  type: "object",
  properties: { pass: { type: "boolean" }, issues: { type: "array", items: { type: "string" } } },
  required: ["pass", "issues"],
};

export async function run(wf: Workflow, args: { goal: string; project: string }) {
  const max = 5;
  wf.phase("Fix");
  wf.round("fix", 1, max);
  let code = await wf.task("coder", args.goal, { project: args.project });
  let review = await wf.task("reviewer", `Review the changes for this goal.\n${args.goal}`, { project: code.project, schema: VERDICT });

  for (let round = 2; !review.data.pass && round <= max; round++) {
    wf.round("fix", round, max);
    wf.log(`round ${round}: ${review.data.issues.length} issues`);
    code = await wf.reply(code.id, "Fix these review issues:\n- " + review.data.issues.join("\n- "));
    review = await wf.reply(review.id, "Review the updated files again.", { schema: VERDICT });
  }
  wf.round(null);
  if (!review.data.pass) {
    const a = await wf.ask(`The review still fails after ${max} rounds:\n${review.data.issues.join("\n")}`, ["keep", "drop"]);
    return { pass: false, choice: a.choice };
  }
  return { pass: true, summary: code.result };
}
```

## Plan with structured data, then fan out

```ts
export const meta = {
  name: "plan-and-build",
  description: "An architect splits the work into parts for parallel tasks",
  phases: [{ title: "Plan" }, { title: "Build", detail: "one coder per part" }],
};

const PLAN = {
  type: "object",
  properties: { items: { type: "array", items: { type: "string" } } },
  required: ["items"],
};

export async function run(wf: Workflow, args: { goal: string; project: string }) {
  wf.phase("Plan");
  const plan = await wf.task("architect", `Split this work into independent parts: ${args.goal}`, { project: args.project, schema: PLAN });
  wf.phase("Build");
  const items: string[] = plan.data.items;
  const done = await wf.parallel(items.map((item) => () => wf.task("coder", item, { project: plan.project })));
  const failed = done.filter((d) => d === null).length;
  if (failed > 0) wf.log(`${failed} parts failed`);
  return done.filter(Boolean).map((d) => d!.result);
}
```

## Ask before a full test run

```ts
export const meta = {
  name: "confirm-tests",
  description: "Run the full test suite after approval",
  phases: [{ title: "Confirm" }, { title: "Test" }],
};

export async function run(wf: Workflow, args: { project: string; machineId: string }) {
  wf.phase("Confirm");
  const bots = await wf.bots();
  const tester = bots.find((b) => b.machineId === args.machineId && b.name === "tester" && b.online);
  if (!tester) throw new Error("No tester bot is ready on the project machine");
  const answer = await wf.ask("Run the full test suite?", ["run", "stop"]);
  if (answer.choice === "stop") return "stopped by the user";
  wf.phase("Test");
  const task = await wf.task(tester.id, "Run the full test suite and report failures.", { project: args.project });
  return task.result;
}
```
