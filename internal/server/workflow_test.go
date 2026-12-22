package server_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/austiecodes/solax/internal/agent"
	"github.com/austiecodes/solax/internal/agent/agenttest"
	"github.com/austiecodes/solax/internal/server/service"
	"github.com/austiecodes/solax/internal/server/workflow"
	"github.com/austiecodes/solax/internal/workflowrunner"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestMain(m *testing.M) {
	if workflowrunner.RunCommand() {
		return
	}
	m.Run()
}

func workers(t *testing.T) (func(r *rig, spec agent.SessionSpec, text string) string, func() []string) {
	var mu sync.Mutex
	var prompts []string
	reply := func(_ *rig, spec agent.SessionSpec, text string) string {
		mu.Lock()
		prompts = append(prompts, text)
		mu.Unlock()
		switch {
		case strings.HasPrefix(text, "update "):
			return "updated " + strings.TrimPrefix(text, "update ")
		case strings.HasPrefix(text, "review "):
			return "Looks fine to me."
		case strings.HasPrefix(text, "Your answer did not match"):
			return "Sorry.\n```json\n{\"pass\": true, \"issues\": []}\n```"
		case strings.HasPrefix(text, "fail "):
			return "cannot"
		}
		return "ok: " + text
	}
	return reply, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), prompts...)
	}
}

const fanOutReview = `
export const meta = {
  name: "fanout-review",
  description: "Update packages in parallel, then review them",
  phases: [{ title: "Code" }, { title: "Review" }],
};

const VERDICT = {
  type: "object",
  properties: { pass: { type: "boolean" }, issues: { type: "array", items: { type: "string" } } },
  required: ["pass", "issues"],
};

interface Args { pkgs: string[] }

export async function run(wf: any, args: Args) {
  wf.phase("Code");
  const changes = await wf.parallel(args.pkgs.map((p: string) => () => wf.task("coder", "update " + p)));
  wf.log("updated " + changes.length + " packages");
  wf.phase("Review");
  const review = await wf.task("reviewer", "review " + changes.map((c: any) => c.result).join("; "), { schema: VERDICT });
  return { changed: changes.length, pass: review.data.pass, results: changes.map((c: any) => c.result) };
}
`

func waitWorkflow(t *testing.T, r *rig, id string, state protocol.WorkflowState) protocol.Workflow {
	t.Helper()
	var w protocol.Workflow
	waitFor(t, "workflow "+id+" "+string(state), func() bool {
		item, err := r.client.Workflow(context.Background(), id)
		if err != nil || item.Run == nil {
			return false
		}
		w = *item.Run
		return w.State == state
	})
	return w
}

func TestWorkflowFanOutSurvivesRestart(t *testing.T) {
	reply, prompts := workers(t)
	r := newRig(t, reply, func(f *agenttest.FakeRuntime) { f.TurnDelay = 300 * time.Millisecond })
	r.addBot(t, "coder")
	r.addBot(t, "reviewer")
	ctx := context.Background()

	w, err := r.client.StartWorkflow(ctx, protocol.StartWorkflowRequest{
		Source: fanOutReview, Args: json.RawMessage(`{"pkgs": ["auth", "server"]}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if w.Title != "fanout-review" || w.State != "running" {
		t.Fatalf("started = %+v", w)
	}

	waitFor(t, "two coder tasks", func() bool {
		ts, _ := r.client.Tasks(ctx, 10)
		return len(ts) == 2
	})
	service.StopWorkflow(w.ID)
	time.Sleep(50 * time.Millisecond)
	next := workflow.New(slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(next.Close)
	service.CheckWorkflow = next.Check
	service.RunWorkflow, service.StopWorkflow, service.WakeWorkflow = next.Start, next.Stop, next.Wake
	if err := next.Resume(ctx); err != nil {
		t.Fatal(err)
	}

	done := waitWorkflow(t, r, w.ID, "done")
	var res struct {
		Changed int
		Pass    bool
		Results []string
	}
	if err := json.Unmarshal(done.Result, &res); err != nil {
		t.Fatalf("result %s: %v", done.Result, err)
	}
	if res.Changed != 2 || !res.Pass || strings.Join(res.Results, ",") != "updated auth,updated server" {
		t.Fatalf("result = %+v", res)
	}
	ts, _ := r.client.Tasks(ctx, 10)
	if len(ts) != 3 {
		t.Fatalf("tasks = %d, want 3 (no task started twice)", len(ts))
	}
	retries := 0
	for _, p := range prompts() {
		if strings.HasPrefix(p, "Your answer did not match") {
			retries++
		}
	}
	if retries != 1 {
		t.Fatalf("schema follow-ups = %d, want 1", retries)
	}
	if len(done.Steps) != 3 || done.Steps[2].Phase != "Review" || done.Steps[0].Phase != "Code" {
		t.Fatalf("steps = %+v", done.Steps)
	}
	if ph := done.Meta.Phases; len(ph) != 2 || ph[0].Title != "Code" || ph[1].Title != "Review" {
		t.Fatalf("meta phases = %+v, want the plan of the unsaved script", ph)
	}
	if !strings.Contains(done.Logs, "updated 2 packages") || strings.Count(done.Logs, "phase: Code") != 1 {
		t.Fatalf("logs = %q, want each line once", done.Logs)
	}
	id := acp.SessionID(protocol.PublicSessionID("workflow", w.ID))
	events, err := r.replay(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range events {
		if msg, ok := e.Update.(acp.SessionUpdateAgentMessage); ok && e.SessionID == id && protocol.Text(msg.Content.Or(nil)) == string(done.Result) {
			return
		}
	}
	t.Fatal("missing workflow result in replay")
}

func TestWorkflowRecall(t *testing.T) {
	reply, _ := workers(t)
	r := newRig(t, reply)
	r.addBot(t, "coder")
	ctx := t.Context()
	bots, err := r.client.Bots(ctx)
	if err != nil || len(bots) != 1 {
		t.Fatalf("bots = %+v, %v", bots, err)
	}
	args, err := json.Marshal(bots[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	w, err := r.client.StartWorkflow(ctx, protocol.StartWorkflowRequest{Args: args, Source: `
export async function run(wf: any, id: string) {
  const bot = await wf.recall("bot", id);
  const machine = await wf.recall("machine", bot.links.machine);
  return [bot.type, machine.type];
}`})
	if err != nil {
		t.Fatal(err)
	}
	done := waitWorkflow(t, r, w.ID, "done")
	if string(done.Result) != `["bot","machine"]` {
		t.Fatalf("result = %s", done.Result)
	}
}

func TestWorkflowAskAndAnswer(t *testing.T) {
	reply, _ := workers(t)
	r := newRig(t, reply)
	ctx := context.Background()
	w, err := r.client.StartWorkflow(ctx, protocol.StartWorkflowRequest{Source: `
export async function run(wf: any) {
  const a = await wf.ask("Ship it?", ["yes", "no"]);
  return a.choice + ":" + a.text;
}`})
	if err != nil {
		t.Fatal(err)
	}
	wait := waitWorkflow(t, r, w.ID, "waiting")
	key := wait.Steps[0].Key
	if _, err := r.client.AnswerWorkflow(ctx, w.ID, protocol.AnswerRequest{StepKey: key, Choice: "maybe"}); err == nil {
		t.Fatal("answer outside the options: want an error")
	}
	if _, err := r.client.AnswerWorkflow(ctx, w.ID, protocol.AnswerRequest{StepKey: key, Choice: "yes", Text: "after lunch"}); err != nil {
		t.Fatal(err)
	}
	done := waitWorkflow(t, r, w.ID, "done")
	if string(done.Result) != `"yes:after lunch"` {
		t.Fatalf("result = %s", done.Result)
	}
}

func TestWorkflowRounds(t *testing.T) {
	reply, _ := workers(t)
	r := newRig(t, reply)
	r.addBot(t, "coder")
	ctx := context.Background()
	w, err := r.client.StartWorkflow(ctx, protocol.StartWorkflowRequest{Source: `
export async function run(wf: any) {
  wf.phase("Fix");
  for (let n = 1; n <= 2; n++) {
    wf.round("fix", n, 2);
    await wf.task("coder", "update round " + n);
  }
  wf.round(null);
  const a = await wf.ask("Ship it?", ["yes", "no"]);
  return a.choice;
}`})
	if err != nil {
		t.Fatal(err)
	}
	wait := waitWorkflow(t, r, w.ID, "waiting")
	if len(wait.Steps) != 3 {
		t.Fatalf("steps = %+v", wait.Steps)
	}
	for i, st := range wait.Steps[:2] {
		if st.Loop != "fix" || st.Round != i+1 || st.MaxRounds != 2 || st.Phase != "Fix" {
			t.Errorf("step %d = %+v, want round %d/2 of fix in Fix", i, st, i+1)
		}
		if st.CreatedAt.IsZero() || st.UpdatedAt.Before(st.CreatedAt) {
			t.Errorf("step %d times = %v .. %v", i, st.CreatedAt, st.UpdatedAt)
		}
	}
	ask := wait.Steps[2]
	if ask.Kind != "ask" || ask.Loop != "" || ask.Round != 0 || ask.Phase != "Fix" || ask.State != "pending" {
		t.Errorf("ask = %+v, want a pending ask in Fix, out of the loop", ask)
	}
	if !(wait.Steps[0].Seq < wait.Steps[1].Seq && wait.Steps[1].Seq < ask.Seq) {
		t.Errorf("seqs = %d %d %d, want call order", wait.Steps[0].Seq, wait.Steps[1].Seq, ask.Seq)
	}
	if !strings.Contains(wait.Logs, "round: fix 2/2") {
		t.Errorf("logs = %q", wait.Logs)
	}
	if _, err := r.client.AnswerWorkflow(ctx, w.ID, protocol.AnswerRequest{StepKey: ask.Key, Choice: "yes"}); err != nil {
		t.Fatal(err)
	}
	waitWorkflow(t, r, w.ID, "done")
}

func TestWorkflowBadRound(t *testing.T) {
	reply, _ := workers(t)
	r := newRig(t, reply)
	w, err := r.client.StartWorkflow(context.Background(), protocol.StartWorkflowRequest{Source: `
export async function run(wf: any) { wf.round("fix", 0); }`})
	if err != nil {
		t.Fatal(err)
	}
	if f := waitWorkflow(t, r, w.ID, "failed"); !strings.Contains(f.Error, "round must be a number from 1") {
		t.Fatalf("error = %q", f.Error)
	}
}

func TestWorkflowResumeEditedScript(t *testing.T) {
	reply, prompts := workers(t)
	r := newRig(t, reply)
	r.addBot(t, "coder")
	ctx := context.Background()
	broken := `
export async function run(wf: any) {
  const a = await wf.task("coder", "update auth");
  const n: number = a.result.lenght.toFixed(); // typo
  return n;
}`
	w, err := r.client.StartWorkflow(ctx, protocol.StartWorkflowRequest{Source: broken})
	if err != nil {
		t.Fatal(err)
	}
	failed := waitWorkflow(t, r, w.ID, "failed")
	if !strings.Contains(failed.Error, "script.ts:4") {
		t.Fatalf("error = %q, want the script line", failed.Error)
	}
	fixed := strings.Replace(broken, "a.result.lenght.toFixed()", "a.result.length", 1)
	w2, err := r.client.StartWorkflow(ctx, protocol.StartWorkflowRequest{Source: fixed, Resume: w.ID})
	if err != nil {
		t.Fatal(err)
	}
	done := waitWorkflow(t, r, w2.ID, "done")
	if string(done.Result) != "12" {
		t.Fatalf("result = %s", done.Result)
	}
	n := 0
	for _, p := range prompts() {
		if p == "update auth" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("the coder got the prompt %d times, want 1", n)
	}
}

func TestWorkflowResumeAfterFailedTask(t *testing.T) {
	reply, prompts := workers(t)
	var outage atomic.Bool
	outage.Store(true)
	r := newRig(t, reply, func(f *agenttest.FakeRuntime) {
		f.RefuseTurn = true
		f.Reject = func(in protocol.Input) error {
			if outage.Load() && strings.HasPrefix(in.Text(), "fix ") {
				return errors.New("API Error: the model can't help with this")
			}
			return nil
		}
	})
	r.addBot(t, "coder")
	ctx := context.Background()
	w, err := r.client.StartWorkflow(ctx, protocol.StartWorkflowRequest{Source: `
export async function run(wf: any, args: { groups: { card: string }[] }) {
  const a = await wf.task("coder", "update " + args.groups[0].card);
  const b = await wf.task("coder", "fix " + a.result);
  return b.result;
}`, Args: json.RawMessage(`{"groups":[{"card":"auth"}]}`)})
	if err != nil {
		t.Fatal(err)
	}
	failed := waitWorkflow(t, r, w.ID, "failed")
	if !strings.Contains(failed.Error, "API Error") {
		t.Fatalf("error = %q, want the task error", failed.Error)
	}

	outage.Store(false)
	w2, err := r.client.StartWorkflow(ctx, protocol.StartWorkflowRequest{Resume: w.ID})
	if err != nil {
		t.Fatal(err)
	}
	done := waitWorkflow(t, r, w2.ID, "done")
	if done.ResumeFrom != w.ID || string(done.Result) != `"ok: fix updated auth"` {
		t.Fatalf("resumed run = %+v, want the result of the fix task", done)
	}
	n := 0
	for _, p := range prompts() {
		if p == "update auth" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("the coder got %q %d times, want 1: a successful step is reused", "update auth", n)
	}
	ts, _ := r.client.Tasks(ctx, 10)
	if len(ts) != 3 {
		t.Fatalf("tasks = %d, want 3: update, the failed fix, and the fix again", len(ts))
	}
}

func TestWorkflowScriptErrors(t *testing.T) {
	r := newRig(t, func(*rig, agent.SessionSpec, string) string { return "ok" })
	ctx := context.Background()
	_, err := r.client.StartWorkflow(ctx, protocol.StartWorkflowRequest{Source: "export async function run(wf) {\n  return (;\n}"})
	if err == nil || !strings.Contains(err.Error(), "script.ts:2") {
		t.Fatalf("err = %v, want script.ts:2", err)
	}
	if _, err := r.client.SaveWorkflow(ctx, "export async function run() {}"); err == nil {
		t.Fatal("save without meta: want an error")
	}
	w, err := r.client.StartWorkflow(ctx, protocol.StartWorkflowRequest{Source: "export const x = 1;"})
	if err != nil {
		t.Fatal(err)
	}
	failed := waitWorkflow(t, r, w.ID, "failed")
	if !strings.Contains(failed.Error, "must export") {
		t.Fatalf("error = %q", failed.Error)
	}
}

func TestWorkflowSavedAndCancel(t *testing.T) {
	r := newRig(t, func(*rig, agent.SessionSpec, string) string { return "ok" },
		func(f *agenttest.FakeRuntime) { f.TurnDelay = 2 * time.Second })
	r.addBot(t, "coder")
	ctx := context.Background()
	sw, err := r.client.SaveWorkflow(ctx, `
export const meta = { name: "one-task", description: "Give one task to a bot" };
export async function run(wf: any, args: { bot: string; prompt: string }) {
  return (await wf.task(args.bot, args.prompt)).result;
}`)
	if err != nil || sw.Name != "one-task" {
		t.Fatalf("save = %+v, %v", sw, err)
	}
	w, err := r.client.StartWorkflow(ctx, protocol.StartWorkflowRequest{Name: "one-task", Args: json.RawMessage(`{"bot":"coder","prompt":"slow work"}`)})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the task", func() bool {
		ts, _ := r.client.Tasks(ctx, 10)
		return len(ts) == 1
	})
	c, err := r.client.CancelWorkflow(ctx, w.ID)
	if err != nil || c.State != "cancelled" {
		t.Fatalf("cancel = %+v, %v", c, err)
	}
	ts, _ := r.client.Tasks(ctx, 10)
	if ts[0].State != "cancelled" {
		t.Fatalf("task = %s, want cancelled", ts[0].State)
	}
	l, err := r.client.Workflows(ctx)
	if err != nil || len(l.Saved) != 1 || len(l.Runs) != 1 || l.Runs[0].State != "cancelled" {
		t.Fatalf("list = %+v, %v", l, err)
	}
}

func TestWorkflowParallelAnswers(t *testing.T) {
	r := newRig(t, func(*rig, agent.SessionSpec, string) string { return "ok" })
	ctx := t.Context()
	w, err := r.client.StartWorkflow(ctx, protocol.StartWorkflowRequest{Source: `
export async function run(wf) {
  return Promise.all([wf.ask("Which version?"), wf.ask("Ship?", ["yes", "no"])]);
}`})
	if err != nil {
		t.Fatal(err)
	}
	var steps []protocol.WorkflowStep
	waitFor(t, "two pending questions", func() bool {
		item, err := r.client.Workflow(ctx, w.ID)
		if err != nil || item.Run == nil {
			return false
		}
		steps = item.Run.Steps
		return len(steps) == 2
	})
	if steps[0].Question == nil || steps[0].Question.Prompt != "Which version?" || steps[1].Question == nil || steps[1].Question.Prompt != "Ship?" {
		t.Fatalf("questions = %+v", steps)
	}
	first, second := steps[0].Key, steps[1].Key
	for _, bad := range []protocol.AnswerRequest{{Text: "missing key"}, {StepKey: "unknown", Text: "x"}, {StepKey: first, Choice: "yes"}, {StepKey: first, Text: "  "}, {StepKey: second, Choice: "maybe"}} {
		if _, err := r.client.AnswerWorkflow(ctx, w.ID, bad); err == nil {
			t.Fatalf("accepted invalid answer %+v", bad)
		}
	}
	results := make(chan error, 2)
	for range 2 {
		go func() {
			_, err := r.client.AnswerWorkflow(ctx, w.ID, protocol.AnswerRequest{StepKey: second, Choice: "yes"})
			results <- err
		}()
	}
	if a, b := <-results, <-results; (a == nil) == (b == nil) {
		t.Fatalf("concurrent answers: %v and %v", a, b)
	}
	wait := waitWorkflow(t, r, w.ID, protocol.WorkflowWaiting)
	if wait.Steps[0].State != protocol.StepPending || wait.Steps[1].State != protocol.StepDone {
		t.Fatalf("after answer: %+v", wait.Steps)
	}
	if _, err := r.client.AnswerWorkflow(ctx, w.ID, protocol.AnswerRequest{StepKey: second, Text: "stale"}); err == nil {
		t.Fatal("accepted a late answer")
	}
	if _, err := r.client.AnswerWorkflow(ctx, w.ID, protocol.AnswerRequest{StepKey: first, Text: " v2 "}); err != nil {
		t.Fatal(err)
	}
	done := waitWorkflow(t, r, w.ID, protocol.WorkflowDone)
	var got []struct{ Choice, Text string }
	if err := json.Unmarshal(done.Result, &got); err != nil || len(got) != 2 || got[0].Text != "v2" || got[0].Choice != "" || got[1].Choice != "yes" || got[1].Text != "" {
		t.Fatalf("answers = %s, %v", done.Result, err)
	}
	next, err := r.client.StartWorkflow(ctx, protocol.StartWorkflowRequest{Resume: w.ID})
	if err != nil {
		t.Fatal(err)
	}
	waitWorkflow(t, r, next.ID, protocol.WorkflowWaiting)
	if _, err := r.client.CancelWorkflow(ctx, next.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := r.client.AnswerWorkflow(ctx, next.ID, protocol.AnswerRequest{StepKey: first, Text: "late"}); err == nil {
		t.Fatal("accepted an answer after cancellation")
	}
}

func TestWorkflowProjectAndReplyScope(t *testing.T) {
	reply, prompts := workers(t)
	r := newRig(t, reply)
	r.addBot(t, "coder")
	ctx := t.Context()
	for _, name := range []string{"alpha", "beta"} {
		if _, err := r.client.CreateProject(ctx, protocol.CreateProjectRequest{Name: name, Machine: "mac", Path: t.TempDir()}); err != nil {
			t.Fatal(err)
		}
	}
	const source = `
export async function run(wf, args) {
  const task = await wf.task("coder", "update app", {stepKey: "unit", project: args.project});
  if (args.reply) return wf.reply(task.id, "new instruction");
  return task.project;
}`
	start := func(resume, args string) protocol.Workflow {
		t.Helper()
		w, err := r.client.StartWorkflow(ctx, protocol.StartWorkflowRequest{Source: source, Args: json.RawMessage(args), Resume: resume})
		if err != nil {
			t.Fatal(err)
		}
		return w
	}
	a := start("", `{"project":"alpha"}`)
	first := waitWorkflow(t, r, a.ID, protocol.WorkflowDone)
	b := start(a.ID, `{"project":"beta"}`)
	second := waitWorkflow(t, r, b.ID, protocol.WorkflowDone)
	if string(first.Result) != `"alpha"` || string(second.Result) != `"beta"` || first.Steps[0].Target == second.Steps[0].Target {
		t.Fatalf("results: %s, %s", first.Result, second.Result)
	}
	c := start(b.ID, `{"project":"beta","reply":true}`)
	failed := waitWorkflow(t, r, c.ID, protocol.WorkflowFailed)
	if !strings.Contains(failed.Error, "does not belong") || len(prompts()) != 2 {
		t.Fatalf("resumed: %s, prompts %q", failed.Error, prompts())
	}
}

func TestWorkflowSchemaRetryLimit(t *testing.T) {
	var count atomic.Int32
	r := newRig(t, func(*rig, agent.SessionSpec, string) string { count.Add(1); return "invalid" })
	r.addBot(t, "coder")
	ctx := t.Context()
	w, err := r.client.StartWorkflow(ctx, protocol.StartWorkflowRequest{Source: `
export async function run(wf) {
  const result = await wf.task("coder", "review", {schema:{type:"object"},failOnError:false});
  return result.state;
}`})
	if err != nil {
		t.Fatal(err)
	}
	done := waitWorkflow(t, r, w.ID, protocol.WorkflowDone)
	if count.Load() != 3 || string(done.Result) != `"failed"` {
		t.Fatalf("attempts %d, result %s", count.Load(), done.Result)
	}
}

func TestWorkflowDuplicateKey(t *testing.T) {
	reply, prompts := workers(t)
	r := newRig(t, reply)
	r.addBot(t, "coder")
	w, err := r.client.StartWorkflow(t.Context(), protocol.StartWorkflowRequest{Source: `
export async function run(wf) {
  for (let i = 0; i < 2; i++) await wf.task("coder", "update app", {stepKey: "same"});
}`})
	if err != nil {
		t.Fatal(err)
	}
	failed := waitWorkflow(t, r, w.ID, protocol.WorkflowFailed)
	if !strings.Contains(failed.Error, "duplicate stepKey") || len(prompts()) != 1 {
		t.Fatalf("error %q, prompts %q", failed.Error, prompts())
	}
}

func TestWorkflowReplyAfterSleep(t *testing.T) {
	reply, prompts := workers(t)
	r := newRig(t, reply)
	r.addBot(t, "coder")
	ctx := t.Context()
	w, err := r.client.StartWorkflow(ctx, protocol.StartWorkflowRequest{Source: `
export async function run(wf) {
  const first = await wf.task("coder", "update one");
  await wf.sleep(10);
  const second = await wf.reply(first.id, "update two");
  return [first.result, second.result];
}`})
	if err != nil {
		t.Fatal(err)
	}
	done := waitWorkflow(t, r, w.ID, protocol.WorkflowDone)
	if string(done.Result) != `["updated one","updated two"]` || len(prompts()) != 2 || len(done.Steps) != 3 {
		t.Fatalf("run = %+v, prompts = %q", done, prompts())
	}
	if done.Steps[0].Target != done.Steps[2].Target || done.Steps[1].State != protocol.StepDone || done.Steps[1].Target != "" {
		t.Fatalf("steps = %+v", done.Steps)
	}
	next, err := r.client.StartWorkflow(ctx, protocol.StartWorkflowRequest{Resume: w.ID})
	if err != nil {
		t.Fatal(err)
	}
	resumed := waitWorkflow(t, r, next.ID, protocol.WorkflowDone)
	if string(resumed.Result) != string(done.Result) || len(prompts()) != 2 {
		t.Fatalf("resumed = %s, prompts = %q", resumed.Result, prompts())
	}
}

func TestWorkflowTasksBeyondSlotLimit(t *testing.T) {
	reply, prompts := workers(t)
	r := newRig(t, reply)
	r.addBot(t, "coder")
	w, err := r.client.StartWorkflow(t.Context(), protocol.StartWorkflowRequest{Source: `
export async function run(wf) {
  const bots = await wf.bots();
  const tasks = await wf.parallel(Array.from({length: 10}, (_, i) =>
    () => wf.task(bots[0].id, "update item " + i)));
  return tasks.map(task => task.sessionId);
}`})
	if err != nil {
		t.Fatal(err)
	}
	done := waitWorkflow(t, r, w.ID, protocol.WorkflowDone)
	var sessions []string
	if err := json.Unmarshal(done.Result, &sessions); err != nil || len(sessions) != 10 || len(done.Steps) != 11 || len(prompts()) != 10 {
		t.Fatalf("sessions %s, steps %d, prompts %d, error %v", done.Result, len(done.Steps), len(prompts()), err)
	}
	for i, id := range sessions {
		if want := "task/" + done.Steps[i+1].Target; id != want {
			t.Errorf("session %d = %q, want %q", i, id, want)
		}
	}
}

func TestWorkflowEmptySchemaResult(t *testing.T) {
	r := newRig(t, func(*rig, agent.SessionSpec, string) string { return "{}" })
	r.addBot(t, "coder")
	w, err := r.client.StartWorkflow(t.Context(), protocol.StartWorkflowRequest{Source: `
export async function run(wf) {
  const result = await wf.task("coder", "review", {schema: {type: "object"}});
  return result.data;
}`})
	if err != nil {
		t.Fatal(err)
	}
	if done := waitWorkflow(t, r, w.ID, protocol.WorkflowDone); string(done.Result) != "{}" {
		t.Fatalf("expected an empty object, got %s", done.Result)
	}
}

func TestWorkflowPreviewApproveAndReject(t *testing.T) {
	ctx := t.Context()
	r := newRig(t, func(_ *rig, _ agent.SessionSpec, text string) string { return "did: " + userText(text) })
	r.addBot(t, "coder")

	// Preview flag holds the run in pending state without executing until approved.
	w, err := r.client.StartWorkflow(ctx, protocol.StartWorkflowRequest{
		Preview: true,
		Args:    json.RawMessage(`{"goal":"initial"}`),
		Source:  `export async function run(wf, args) { return (await wf.task("coder", args.goal)).result; }`,
	})
	if err != nil {
		t.Fatal(err)
	}
	if w.State != protocol.WorkflowPending {
		t.Fatalf("state = %q, want pending", w.State)
	}
	item, err := r.client.Workflow(ctx, w.ID)
	if err != nil || item.Run == nil || string(item.Run.Args) != `{"goal":"initial"}` || len(item.Run.Steps) != 0 {
		t.Fatalf("pending item = %+v, err = %v", item, err)
	}

	// Approving with overridden args starts execution with the new args.
	started, err := r.client.ApproveWorkflow(ctx, w.ID, protocol.ApproveWorkflowRequest{
		Args: json.RawMessage(`{"goal":"edited"}`),
	})
	if err != nil || started.State != protocol.WorkflowRunning {
		t.Fatalf("approve = %+v, err = %v", started, err)
	}
	done := waitWorkflow(t, r, w.ID, protocol.WorkflowDone)
	if got := string(done.Result); got != `"did: edited"` {
		t.Fatalf("result = %s, want %q", got, `"did: edited"`)
	}
	// Approving an already-started run fails with conflict.
	if _, err := r.client.ApproveWorkflow(ctx, w.ID, protocol.ApproveWorkflowRequest{}); err == nil {
		t.Fatal("expected conflict on second approve")
	}

	// Rejecting a pending run transitions it to cancelled.
	w2, err := r.client.StartWorkflow(ctx, protocol.StartWorkflowRequest{
		Preview: true,
		Source:  `export async function run(wf) { return (await wf.task("coder", "never")).result; }`,
	})
	if err != nil || w2.State != protocol.WorkflowPending {
		t.Fatalf("second preview = %+v, err = %v", w2, err)
	}
	cancelled, err := r.client.CancelWorkflow(ctx, w2.ID)
	if err != nil || cancelled.State != protocol.WorkflowCancelled {
		t.Fatalf("reject pending = %+v, err = %v", cancelled, err)
	}
}

func TestWorkflowBotAndDirectRuntime(t *testing.T) {
	ctx := t.Context()
	r := newRig(t, func(_ *rig, _ agent.SessionSpec, text string) string { return text })
	r.addBot(t, "coder")
	if _, err := r.client.CreateProject(ctx, protocol.CreateProjectRequest{Name: "app", Machine: "mac", Path: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	w, err := r.client.StartWorkflow(ctx, protocol.StartWorkflowRequest{Source: `
export async function run(wf) {
  const bots = await wf.bots();
  const first = await wf.task({ runtime: "claude" }, "test", { project: "app" });
  const next = await wf.reply(first.id, "continue");
  const named = await wf.task({ bot: bots[0].id }, "review", { project: "app" });
  const managed = await wf.task({ machine: "mac", runtime: "claude" }, "build");
  return [bots[0].name, first.targetKind, first.bot, first.runtime, first.project,
          next.targetKind, next.result, named.targetKind, named.bot, named.runtime, managed.targetKind];
}`})
	if err != nil {
		t.Fatal(err)
	}
	var run *protocol.Workflow
	waitFor(t, "workflow to finish", func() bool {
		item, err := r.client.Workflow(ctx, w.ID)
		run = item.Run
		return err == nil && run != nil && run.State.Terminal()
	})
	if run.State != protocol.WorkflowDone || string(run.Result) != `["coder","direct","","claude","app","direct","continue","bot","coder","claude","direct"]` {
		t.Fatalf("workflow state = %s, error = %s, result = %s", run.State, run.Error, run.Result)
	}
	if len(run.Steps) != 5 || run.Steps[0].Kind != "bots" {
		t.Fatalf("steps = %+v", run.Steps)
	}
}
