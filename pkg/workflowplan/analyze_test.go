package workflowplan

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/austiecodes/solax/pkg/protocol"
)

func TestAnalyzeFixUntilPassPattern(t *testing.T) {
	src := `
export const meta = {
  name: "fix-until-pass",
  description: "Coder fixes, reviewer checks, until the review passes",
};

const VERDICT = {
  type: "object",
  properties: { pass: { type: "boolean" }, issues: { type: "array", items: { type: "string" } } },
  required: ["pass", "issues"],
};

export async function run(wf: Workflow, args: { goal: string; branch: string; maxRounds?: number }) {
  const max = args.maxRounds ?? 5;
  wf.round("fix", 1, max);
  let code = await wf.task("coder", ` + "`${args.goal}\\nCommit to the branch ${args.branch} and push it.`" + `);
  let review = await wf.task("reviewer", ` + "`Review the branch ${args.branch} for: ${args.goal}`" + `, { schema: VERDICT });

  for (let round = 2; !review.data.pass && round <= max; round++) {
    wf.round("fix", round, max);
    wf.log(` + "`round ${round}: ${review.data.issues.length} issues`" + `);
    code = await wf.reply(code.id, "Fix these review issues:\n- " + review.data.issues.join("\n- "));
    review = await wf.reply(review.id, "The coder pushed fixes. Review the branch again.", { schema: VERDICT });
  }
  wf.round(null);
  if (!review.data.pass) {
    const a = await wf.ask(` + "`The review still fails after ${max} rounds:\\n${review.data.issues.join(\"\\n\")}`" + `, ["keep", "drop"]);
    return { pass: false, choice: a.choice };
  }
  return { pass: true, summary: code.result };
}`

	plan := Analyze(protocol.WorkflowMeta{
		Name:        "fix-until-pass",
		Description: "Coder fixes, reviewer checks, until the review passes",
	}, src)

	if len(plan.Steps) != 5 {
		t.Fatalf("steps = %d, want 5: %+v", len(plan.Steps), plan.Steps)
	}
	// Task 1: coder
	if plan.Steps[0].Kind != KindTask || plan.Steps[0].Bot != "coder" || plan.Steps[0].LoopID == "" {
		t.Errorf("step[0] = %+v", plan.Steps[0])
	}
	// Task 2: reviewer with VERDICT schema
	if plan.Steps[1].Kind != KindTask || plan.Steps[1].Bot != "reviewer" || plan.Steps[1].SchemaName != "VERDICT" ||
		!slices.Equal(plan.Steps[1].SchemaFields, []string{"pass", "issues"}) {
		t.Errorf("step[1] = %+v", plan.Steps[1])
	}
	// Reply 1: inherits coder from code.id
	if plan.Steps[2].Kind != KindReply || plan.Steps[2].Bot != "coder" || plan.Steps[2].ReplyTo != plan.Steps[0].ID {
		t.Errorf("step[2] = %+v", plan.Steps[2])
	}
	// Reply 2: inherits reviewer from review.id and VERDICT schema
	if plan.Steps[3].Kind != KindReply || plan.Steps[3].Bot != "reviewer" || plan.Steps[3].ReplyTo != plan.Steps[1].ID || plan.Steps[3].SchemaName != "VERDICT" {
		t.Errorf("step[3] = %+v", plan.Steps[3])
	}
	// Ask gate: conditional with ["keep", "drop"]
	ask := plan.Steps[4]
	if ask.Kind != KindAsk || !ask.Conditional || ask.CondLabel != "!review.data.pass" ||
		!slices.Equal(ask.Options, []string{"keep", "drop"}) || ask.LoopID != "" {
		t.Errorf("step[4] = %+v", ask)
	}

	// Single merged loop "fix" with maxRounds = 5
	if len(plan.Loops) != 1 {
		t.Fatalf("loops = %+v, want 1", plan.Loops)
	}
	loop := plan.Loops[0]
	if loop.Name != "fix" || loop.MaxRounds != 5 || len(loop.StepIDs) != 4 || loop.ReentryID != plan.Steps[2].ID {
		t.Errorf("loop = %+v", loop)
	}

	// Crew roster: coder (1 task, 1 reply), reviewer (1 task, 1 reply)
	if len(plan.Crew) != 2 || plan.Crew[0].Bot != "coder" || plan.Crew[0].TaskCount != 1 || plan.Crew[0].Replies != 1 ||
		plan.Crew[1].Bot != "reviewer" || plan.Crew[1].TaskCount != 1 || plan.Crew[1].Replies != 1 {
		t.Errorf("crew = %+v", plan.Crew)
	}

	// Typed args with default extracted from `args.maxRounds ?? 5`
	if len(plan.Args) != 3 {
		t.Fatalf("args = %+v, want 3", plan.Args)
	}
	if plan.Args[0] != (ArgField{Name: "goal", Type: "string"}) ||
		plan.Args[1] != (ArgField{Name: "branch", Type: "string"}) ||
		plan.Args[2] != (ArgField{Name: "maxRounds", Type: "number", Optional: true, Default: "5"}) {
		t.Errorf("args = %+v", plan.Args)
	}

	// Stats
	if plan.Stats.Steps != 5 || plan.Stats.Tasks != 2 || plan.Stats.Loops != 1 || plan.Stats.Gates != 1 || plan.Stats.SchemaSteps != 2 {
		t.Errorf("stats = %+v", plan.Stats)
	}

	// Loop-back edge exists
	hasLoopBack := false
	for _, e := range plan.Edges {
		if e.Kind == EdgeLoopBack && e.From == plan.Steps[3].ID && e.To == plan.Steps[2].ID {
			hasLoopBack = true
		}
	}
	if !hasLoopBack {
		t.Errorf("missing loop-back edge in %+v", plan.Edges)
	}
}

func TestAnalyzePipelinePattern(t *testing.T) {
	src := `
const VERDICT = {
  type: "object",
  properties: { pass: { type: "boolean" }, issues: { type: "array", items: { type: "string" } } },
  required: ["pass", "issues"],
};

export async function run(wf: Workflow, args: { pkgs: string[]; goal: string }) {
  const results = await wf.pipeline(
    args.pkgs,
    (pkg: string) => wf.task("coder", ` + "`In ${pkg}: ${args.goal}. Run its tests.`" + `, { phase: "Code", label: pkg }),
    (change: TaskOutcome, pkg: string) =>
      wf.task("reviewer", ` + "`Review the change in ${pkg}:\\n${change.result}`" + `, { schema: VERDICT, phase: "Review", label: pkg }),
  );
  return results;
}`

	plan := Analyze(protocol.WorkflowMeta{Name: "update-and-review"}, src)
	if len(plan.Steps) != 2 {
		t.Fatalf("steps = %+v, want 2", plan.Steps)
	}
	if plan.Steps[0].ParallelKind != "pipeline" || !plan.Steps[0].FanOut || plan.Steps[0].FanOutOver != "args.pkgs" ||
		plan.Steps[0].Phase != "Code" || plan.Steps[0].StageIndex != 0 {
		t.Errorf("stage 0 = %+v", plan.Steps[0])
	}
	if plan.Steps[1].ParallelKind != "pipeline" || plan.Steps[1].Phase != "Review" || plan.Steps[1].StageIndex != 1 ||
		plan.Steps[1].SchemaName != "VERDICT" {
		t.Errorf("stage 1 = %+v", plan.Steps[1])
	}
	if len(plan.Edges) != 1 || plan.Edges[0].From != plan.Steps[0].ID || plan.Edges[0].To != plan.Steps[1].ID {
		t.Errorf("edges = %+v", plan.Edges)
	}
	if len(plan.Phases) != 2 || plan.Phases[0].Title != "Code" || plan.Phases[1].Title != "Review" {
		t.Errorf("phases = %+v", plan.Phases)
	}
	if len(plan.Args) != 2 || plan.Args[0].Name != "pkgs" || plan.Args[0].Type != "string[]" {
		t.Errorf("args = %+v", plan.Args)
	}
}

func TestAnalyzePlanAndParallelFanOut(t *testing.T) {
	src := `
export const meta = {
  name: "plan-and-build",
  description: "An architect splits the work; coders build the parts at once",
  phases: [{ title: "Plan" }, { title: "Build", detail: "one coder per part" }],
};

const PLAN = {
  type: "object",
  properties: { items: { type: "array", items: { type: "string" } } },
  required: ["items"],
};

export async function run(wf: Workflow, args: { goal: string }) {
  wf.phase("Plan");
  const plan = await wf.task("architect", ` + "`Split this work into independent parts: ${args.goal}`" + `, { schema: PLAN });
  wf.phase("Build");
  const done = await wf.parallel(plan.data.items.map((item: string) => () => wf.task("coder", item)));
  return done;
}`

	plan := Analyze(protocol.WorkflowMeta{
		Name: "plan-and-build",
		Phases: []protocol.WorkflowPhase{
			{Title: "Plan"},
			{Title: "Build", Detail: "one coder per part"},
		},
	}, src)

	if len(plan.Steps) != 2 {
		t.Fatalf("steps = %+v, want 2", plan.Steps)
	}
	if plan.Steps[0].Bot != "architect" || plan.Steps[0].Phase != "Plan" || !slices.Equal(plan.Steps[0].SchemaFields, []string{"items"}) {
		t.Errorf("step[0] = %+v", plan.Steps[0])
	}
	if plan.Steps[1].Bot != "coder" || plan.Steps[1].Phase != "Build" || !plan.Steps[1].FanOut || plan.Steps[1].FanOutOver != "plan.data.items" {
		t.Errorf("step[1] = %+v", plan.Steps[1])
	}
	if len(plan.Phases) != 2 || plan.Phases[1].Detail != "one coder per part" {
		t.Errorf("phases = %+v", plan.Phases)
	}
}

func TestAnalyzeStaticParallelAndMiscSteps(t *testing.T) {
	src := `
// Comment with fake wf.task("ignored", "nope")
/* Block comment wf.ask("ignored") */
export async function run(wf, args) {
  const re = /"not a string"\/wf\.task/;
  const at = { project: args.project };
  wf.phase("Gather");
  await wf.bots();
  const [a, b] = await wf.parallel([
    () => wf.task("frontend", "Audit UI", { ...at, failOnError: false }),
    () => wf.task("backend", "Audit API", at),
  ]);
  wf.phase("Finalize");
  await wf.sleep(5 * 60 * 1000);
  await wf.task(args.leadBot, "Merge findings", { schema: { type: "object", properties: { summary: { type: "string" } } } });
}`

	plan := Analyze(protocol.WorkflowMeta{Name: "audit"}, src)
	if len(plan.Steps) != 5 {
		t.Fatalf("steps = %d (%+v), want 5", len(plan.Steps), plan.Steps)
	}
	if plan.Steps[0].Kind != KindBots {
		t.Errorf("step[0] = %+v", plan.Steps[0])
	}
	if plan.Steps[1].Bot != "frontend" || plan.Steps[1].Project != "args.project" || plan.Steps[1].FailOnError == nil || *plan.Steps[1].FailOnError {
		t.Errorf("step[1] = %+v", plan.Steps[1])
	}
	if plan.Steps[2].Bot != "backend" || plan.Steps[2].Project != "args.project" || plan.Steps[2].ParallelID != plan.Steps[1].ParallelID {
		t.Errorf("step[2] = %+v", plan.Steps[2])
	}
	if plan.Steps[3].Kind != KindSleep || plan.Steps[3].DurationMs != 300000 || plan.Steps[3].Duration != "5m" {
		t.Errorf("step[3] = %+v", plan.Steps[3])
	}
	if plan.Steps[4].Bot != "args.leadBot" || !plan.Steps[4].DynamicBot || !slices.Equal(plan.Steps[4].SchemaFields, []string{"summary"}) {
		t.Errorf("step[4] = %+v", plan.Steps[4])
	}

	// Verify fan-out / fan-in edges: step_1 -> step_2, step_1 -> step_3, step_2 -> step_4, step_3 -> step_4, step_4 -> step_5
	wantEdges := [][2]string{
		{"step_1", "step_2"},
		{"step_1", "step_3"},
		{"step_2", "step_4"},
		{"step_3", "step_4"},
		{"step_4", "step_5"},
	}
	if len(plan.Edges) != len(wantEdges) {
		t.Fatalf("edges = %+v, want %d", plan.Edges, len(wantEdges))
	}
	for i, w := range wantEdges {
		if plan.Edges[i].From != w[0] || plan.Edges[i].To != w[1] {
			t.Errorf("edge[%d] = %s->%s, want %s->%s", i, plan.Edges[i].From, plan.Edges[i].To, w[0], w[1])
		}
	}

	// ConnectedPath for step_2 includes step_1 (upstream), step_2, step_4, step_5 (downstream), NOT step_3.
	pathSteps, _ := plan.ConnectedPath("step_2")
	if !pathSteps["step_1"] || !pathSteps["step_2"] || !pathSteps["step_4"] || !pathSteps["step_5"] || pathSteps["step_3"] {
		t.Errorf("ConnectedPath(step_2) = %v", pathSteps)
	}
}

func TestAnalyzeFallbackMetaPhasesOnly(t *testing.T) {
	plan := Analyze(protocol.WorkflowMeta{
		Name: "planned-only",
		Phases: []protocol.WorkflowPhase{
			{Title: "Plan", Detail: "Design approach"},
			{Title: "Ship", Detail: "Open PR"},
		},
	}, "")

	if len(plan.Phases) != 2 || len(plan.Steps) != 2 {
		t.Fatalf("fallback plan = %+v", plan)
	}
	if plan.Steps[0].Kind != KindPhase || plan.Steps[0].Label != "Plan" || !plan.Phases[0].Planned {
		t.Errorf("step[0] = %+v, phase[0] = %+v", plan.Steps[0], plan.Phases[0])
	}
	if len(plan.Edges) != 1 || plan.Edges[0].From != plan.Steps[0].ID || plan.Edges[0].To != plan.Steps[1].ID {
		t.Errorf("edges = %+v", plan.Edges)
	}
}

func TestArgsRoundTrip(t *testing.T) {
	fields := []ArgField{
		{Name: "goal", Type: "string"},
		{Name: "maxRounds", Type: "number", Optional: true, Default: "5"},
		{Name: "dryRun", Type: "boolean", Optional: true, Default: "false"},
		{Name: "pkgs", Type: "string[]"},
	}

	defaults := ParseArgs(fields, nil)
	if defaults["maxRounds"] != "5" || defaults["dryRun"] != "false" {
		t.Fatalf("defaults = %v", defaults)
	}

	raw, err := MarshalArgs(fields, map[string]string{
		"goal":      "add tests",
		"maxRounds": "3",
		"dryRun":    "true",
		"pkgs":      "internal/auth, pkg/client",
	})
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal %s: %v", raw, err)
	}
	if decoded["goal"] != "add tests" || decoded["maxRounds"] != float64(3) || decoded["dryRun"] != true {
		t.Fatalf("decoded = %+v", decoded)
	}
	parsed := ParseArgs(fields, raw)
	if parsed["goal"] != "add tests" || parsed["maxRounds"] != "3" || parsed["dryRun"] != "true" || parsed["pkgs"] != "internal/auth, pkg/client" {
		t.Fatalf("round-trip parsed = %v", parsed)
	}

	if _, err := MarshalArgs(fields, map[string]string{"maxRounds": "abc"}); err == nil {
		t.Fatal("expected error for invalid number")
	}
}

func TestAnalyzeSkillExample(t *testing.T) {
	src := `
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
}`
	plan := Analyze(protocol.WorkflowMeta{
		Name:        "update-and-review",
		Description: "Update packages, then review them",
		Phases: []protocol.WorkflowPhase{
			{Title: "Update", Detail: "one coder per package"},
			{Title: "Review"},
		},
	}, src)

	if len(plan.Phases) != 2 || plan.Phases[0].Planned || plan.Phases[1].Planned {
		t.Fatalf("phases = %+v", plan.Phases)
	}
	if len(plan.Steps) != 2 || !plan.Steps[0].FanOut || plan.Steps[0].FanOutOver != "args.pkgs" || plan.Steps[0].Project != "args.project" {
		t.Fatalf("steps = %+v", plan.Steps)
	}
	if len(plan.Args) != 2 || plan.Args[0].Name != "project" || plan.Args[1].Name != "pkgs" || plan.Args[1].Type != "string[]" {
		t.Fatalf("args = %+v", plan.Args)
	}
}

func TestTaskTargets(t *testing.T) {
	p := Analyze(protocol.WorkflowMeta{}, `export async function run(wf, args) {
  const list = await wf.bots();
  const named = await wf.task({ bot: "coder" }, "one");
  const direct = await wf.task({ runtime: "claude" }, "two", { project: "app" });
  await wf.reply(direct.id, "three");
  const target = { runtime: args.runtime, machine: "dev" };
  await wf.task(target, "four");
  await wf.task({ bot: list[0].id }, "five");
}`)
	if len(p.Steps) != 6 || p.Steps[0].Kind != KindBots || p.Steps[1].Bot != "coder" || p.Steps[1].DynamicBot {
		t.Fatalf("steps: %+v", p.Steps)
	}
	for _, s := range p.Steps[2:4] {
		if s.Bot != "" || s.Runtime != "claude" || s.Project != "app" || s.TargetLabel() != "claude" {
			t.Errorf("direct step: %+v", s)
		}
	}
	if s := p.Steps[4]; s.Runtime != "args.runtime" || s.Machine != "dev" || !s.DynamicRuntime || s.DynamicMachine {
		t.Errorf("runtime target: %+v", s)
	}
	if !p.Steps[5].DynamicBot || len(p.Crew) != 4 || p.Crew[1].Runtime != "claude" || p.Crew[1].Replies != 1 {
		t.Fatalf("crew: %+v", p.Crew)
	}
}
