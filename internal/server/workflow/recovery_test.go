package workflow

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/internal/server/service"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

type recoveryTest struct {
	path    string
	actor   model.Actor
	machine string
	run     model.Workflow
}

func newRecoveryTest(t *testing.T, source string, age time.Duration) recoveryTest {
	t.Helper()
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "solax.db")
	if err := model.Open(ctx, path); err != nil {
		t.Fatal(err)
	}
	publish, wake := service.Publish, service.WakeWorkflow
	t.Cleanup(func() {
		service.Publish, service.WakeWorkflow = publish, wake
		model.Close()
	})
	owner, err := service.InitOwner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	actor := model.Actor{Kind: model.AuthorHuman, OwnerID: owner.ID}
	m, err := service.RegisterMachine(ctx, actor, "mac", strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.CreateAgent(ctx, actor, service.AgentSpec{Machine: m.ID, Name: "coder", Runtime: protocol.KindClaude}); err != nil {
		t.Fatal(err)
	}
	created := time.Now().UTC().Add(-age).Truncate(time.Millisecond)
	w := model.Workflow{
		ID: "run", OwnerID: owner.ID, RequestedBy: actor.Kind, Source: source, ArgsJSON: "null",
		State: model.WorkflowRunning, CreatedAt: created, UpdatedAt: created,
	}
	if err := model.Write.SaveWorkflow(ctx, model.SaveWorkflowParams(w)); err != nil {
		t.Fatal(err)
	}
	return recoveryTest{path: path, actor: actor, machine: m.ID, run: w}
}

func recoveryRunner(t *testing.T) *Runner {
	t.Helper()
	r := New(slog.Default())
	t.Cleanup(r.Close)
	service.WakeWorkflow = r.Wake
	return r
}

func (f recoveryTest) wait(t *testing.T, ready func(model.Workflow, []model.WorkflowStep) bool) (model.Workflow, []model.WorkflowStep) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		w, steps, err := service.WorkflowRun(t.Context(), f.actor, f.run.ID)
		if err != nil {
			t.Fatal(err)
		}
		if ready(w, steps) {
			return w, steps
		}
		if t.Failed() || !w.State.Active() || time.Now().After(deadline) {
			t.Fatalf("run = %+v, steps = %+v", w, steps)
		}
		<-tick.C
	}
}

func (f recoveryTest) turn(t *testing.T, step model.WorkflowStep, answer string) {
	t.Helper()
	ctx := t.Context()
	task, err := model.Read.GetTask(ctx, step.TargetID)
	if err != nil {
		t.Fatal(err)
	}
	inputs, err := model.Read.ListPendingInputs(ctx, task.SessionID)
	if err != nil || len(inputs) != 1 || inputs[0].ID != step.InputID {
		t.Fatalf("pending inputs = %+v, %v, want only %s", inputs, err, step.InputID)
	}
	ids := []string{step.InputID}
	if n, err := model.Write.ClaimInputs(ctx, step.InputID, ids); err != nil || n != 1 {
		t.Fatalf("claimed %d inputs, %v", n, err)
	}
	if err := model.Write.MarkInputsSent(ctx, ids); err != nil {
		t.Fatal(err)
	}
	for i, update := range []acp.SessionUpdate{protocol.Running(protocol.CauseInput), protocol.EndTurn(answer, nil)} {
		ev := protocol.NewEvent(step.InputID, update)
		ev.SessionID, ev.Seq = acp.SessionID(task.SessionID), uint64(2*step.Attempts)+uint64(i+1)
		if err := service.SessionEvent(ctx, f.machine, ev); err != nil {
			t.Fatal(err)
		}
	}
}

func checkRecoveryTranscript(t *testing.T, w model.Workflow, questions int) {
	t.Helper()
	events, err := model.Read.ListPublicEvents(t.Context(), w.OwnerID, protocol.PublicSessionID("workflow", w.ID), 0)
	if err != nil {
		t.Fatal(err)
	}
	asked, ended := 0, 0
	for _, e := range events {
		switch u := e.Payload.Event.Update.(type) {
		case acp.SessionUpdateToolCallUpdate:
			key, ok, err := u.Meta.Or(nil).Get[struct {
				Kind string `json:"kind"`
			}](protocol.ACPQuestionKey)
			if err != nil {
				t.Fatal(err)
			}
			if ok && key.Kind == "ask" && u.Status.Or("") == acp.ToolCallStatusInProgress {
				asked++
			}
		case acp.SessionUpdateAgentMessage:
			want := w.Result
			if w.Error != "" {
				want = w.Error
			}
			if got := protocol.Text(u.Content.Or(nil)); got != want {
				t.Fatalf("workflow result = %s, want %s", got, want)
			}
			ended++
		}
	}
	if asked != questions || ended != 1 {
		t.Fatalf("recovered %d questions and %d results, want %d and 1", asked, ended, questions)
	}
	if msgs, err := model.Read.ListMessages(t.Context(), w.OwnerID, 0, 10); err != nil || len(msgs) != 0 {
		t.Fatalf("standalone run published to a chat: %+v, %v", msgs, err)
	}
}

func TestCrashBeforeDispatchReceiptReplaysRace(t *testing.T) {
	ctx := t.Context()
	f := newRecoveryTest(t, `
export async function run(wf) {
  const a = wf.ask("First?");
  const b = wf.ask("Second?");
  const winner = await Promise.race([a, b]);
  wf.log(winner.text);
  await Promise.all([a, b]);
  const c = await wf.task("coder", "Check " + winner.text, {stepKey: "c"});
  return [winner.text, c.id, c.result];
}`, 0)
	r := recoveryRunner(t)
	type dispatch struct {
		protocol.Task
		inputID string
	}
	committed := make(chan dispatch, 1)
	var crash sync.Once
	service.Publish = func(_ context.Context, _, event string, data any) {
		if event != service.PushTask {
			return
		}
		crash.Do(func() {
			task := data.(protocol.Task)
			step, err := model.Read.GetStep(ctx, f.run.ID, "c")
			if err != nil || step.TargetID != task.ID || step.InputID == "" || step.State != model.StepPending {
				t.Errorf("dispatch before commit: %+v, %v", step, err)
				return
			}
			r.mu.Lock()
			rn := r.runs[f.run.ID]
			r.mu.Unlock()
			if rn == nil || task.WorkflowID != f.run.ID {
				t.Errorf("unexpected task dispatch: %+v", task)
				return
			}
			rn.mu.Lock()
			child := rn.child
			rn.mu.Unlock()
			if child == nil {
				t.Error("no child at task dispatch")
				return
			}
			if err := child.cmd.Process.Kill(); err != nil {
				t.Errorf("kill runner: %v", err)
			}
			committed <- dispatch{task, step.InputID}
		})
	}
	r.Start(f.run.ID)
	_, questions := f.wait(t, func(_ model.Workflow, s []model.WorkflowStep) bool { return len(s) == 2 })
	answer := func(i int, text string) {
		t.Helper()
		if _, err := service.AnswerWorkflow(ctx, f.actor, f.run.ID, protocol.AnswerRequest{StepKey: questions[i].Key, Text: text}); err != nil {
			t.Fatal(err)
		}
	}
	answer(1, "B")
	f.wait(t, func(w model.Workflow, _ []model.WorkflowStep) bool { return w.Logs == "B" })
	answer(0, "A")
	_, replay := f.wait(t, func(w model.Workflow, _ []model.WorkflowStep) bool { return w.Generation == 2 })
	var task dispatch
	select {
	case task = <-committed:
	default:
		t.Fatal("runner restarted before the task commit")
	}
	if len(replay) != 3 || replay[0].ReleaseOrder != 2 || replay[1].ReleaseOrder != 1 || replay[2].ReleaseOrder != 0 ||
		replay[2].TargetID != task.ID || replay[2].InputID != task.inputID || task.Prompt != "Check B" {
		t.Fatalf("task = %+v, steps = %+v", task, replay)
	}
	f.turn(t, replay[2], "ok")
	w, steps := f.wait(t, func(w model.Workflow, _ []model.WorkflowStep) bool { return w.State == model.WorkflowDone })
	if w.Result != `["B","`+task.ID+`","ok"]` || w.Generation != 2 || w.Logs != "B" || len(steps) != 3 ||
		steps[2].ReleaseOrder != 3 || steps[2].InputID != task.inputID {
		t.Fatalf("recovered run = %+v, steps = %+v", w, steps)
	}
	if tasks, err := model.Read.ListWorkflowTasks(ctx, w.ID); err != nil || len(tasks) != 1 || tasks[0].ID != task.ID {
		t.Fatalf("tasks = %+v, %v", tasks, err)
	}
	if projects, err := model.Read.ListAllProjects(ctx, w.OwnerID); err != nil || len(projects) != 1 || projects[0].ID != task.ProjectID {
		t.Fatalf("projects = %+v, %v", projects, err)
	}
	if inputs, err := model.Read.ListPendingInputs(ctx, task.SessionID); err != nil || len(inputs) != 0 {
		t.Fatalf("extra inputs = %+v, %v", inputs, err)
	}
	checkRecoveryTranscript(t, w, 2)
}

func TestResumePendingWorkflow(t *testing.T) {
	ctx := t.Context()
	f := newRecoveryTest(t, `
export async function run(wf) {
  const review = wf.task("coder", "Review", {stepKey: "review", schema: {type: "object"}, failOnError: false});
  const answer = wf.ask("Ship?", ["yes", "no"]);
  const workers = await wf.agents();
  await wf.sleep(1000);
  wf.log("awake");
  return [(await review).state, (await answer).choice, workers.length];
}`, time.Hour)
	first := recoveryRunner(t)
	first.Start(f.run.ID)
	_, before := f.wait(t, func(_ model.Workflow, s []model.WorkflowStep) bool { return len(s) == 4 })
	f.turn(t, before[0], "invalid")
	first.Close()
	stopped, err := model.Read.ListSteps(ctx, f.run.ID)
	if err != nil || len(stopped) != 4 || stopped[1].State != model.StepPending || stopped[3].State != model.StepPending {
		t.Fatalf("steps after shutdown = %+v, %v", stopped, err)
	}
	repair := stopped[0]
	if repair.Attempts != 1 || repair.InputID == before[0].InputID {
		t.Fatalf("first repair = %+v", repair)
	}
	if err := model.Close(); err != nil {
		t.Fatal(err)
	}
	if err := model.Open(ctx, f.path); err != nil {
		t.Fatal(err)
	}
	if _, err := service.CreateAgent(ctx, f.actor, service.AgentSpec{Machine: f.machine, Name: "reviewer", Runtime: protocol.KindClaude}); err != nil {
		t.Fatal(err)
	}
	if err := recoveryRunner(t).Resume(ctx); err != nil {
		t.Fatal(err)
	}
	w, resumed := f.wait(t, func(w model.Workflow, _ []model.WorkflowStep) bool { return w.Logs == "awake" })
	if w.Generation != 2 || !w.CreatedAt.Equal(f.run.CreatedAt) || w.State != model.WorkflowWaiting {
		t.Fatalf("resumed run = %+v", w)
	}
	if len(resumed) != 4 || resumed[0].Attempts != 1 || resumed[0].InputID != repair.InputID ||
		resumed[1].State != model.StepPending || resumed[2].OutputJSON != before[2].OutputJSON {
		t.Fatalf("before = %+v, resumed = %+v", before, resumed)
	}
	wake, timer := before[3].WakeAt, resumed[3]
	if !wake.Valid || timer.State != model.StepDone || timer.WakeAt != wake || timer.UpdatedAt.Before(wake.Time) {
		t.Fatalf("timer = %+v, want wake at %v", timer, wake.Time)
	}
	if _, err := service.AnswerWorkflow(ctx, f.actor, f.run.ID, protocol.AnswerRequest{StepKey: before[1].Key, Choice: "yes"}); err != nil {
		t.Fatal(err)
	}
	f.turn(t, repair, "invalid")
	last, err := model.Read.GetStep(ctx, f.run.ID, "review")
	if err != nil || last.Attempts != 2 || last.InputID == repair.InputID {
		t.Fatalf("second repair = %+v, %v", last, err)
	}
	f.turn(t, last, "invalid")
	done, steps := f.wait(t, func(w model.Workflow, _ []model.WorkflowStep) bool { return w.State == model.WorkflowDone })
	if done.Result != `["failed","yes",1]` || steps[0].Attempts != 2 {
		t.Fatalf("result = %s, review = %+v", done.Result, steps[0])
	}
	checkRecoveryTranscript(t, done, 1)
}

func TestResumeExpiredWorkflow(t *testing.T) {
	f := newRecoveryTest(t, `export async function run(wf) { return wf.ask("Ship?"); }`, maxWall+time.Minute)
	if err := recoveryRunner(t).Resume(t.Context()); err != nil {
		t.Fatal(err)
	}
	w, steps := f.wait(t, func(w model.Workflow, _ []model.WorkflowStep) bool { return w.State == model.WorkflowFailed })
	if w.Error != service.ErrWorkflowTimeout.Error() || len(steps) != 0 {
		t.Fatalf("error = %q, steps = %+v", w.Error, steps)
	}
}

func (f recoveryTest) kill(t *testing.T, r *Runner, generation int64) {
	t.Helper()
	var process *os.Process
	f.wait(t, func(w model.Workflow, steps []model.WorkflowStep) bool {
		if w.Generation != generation || len(steps) == 0 {
			return false
		}
		r.mu.Lock()
		rn := r.runs[w.ID]
		r.mu.Unlock()
		if rn == nil {
			return false
		}
		rn.mu.Lock()
		defer rn.mu.Unlock()
		if rn.child == nil || rn.w.Generation != generation {
			return false
		}
		process = rn.child.cmd.Process
		return true
	})
	if err := process.Kill(); err != nil {
		t.Fatal(err)
	}
}

func TestCrashBudget(t *testing.T) {
	f := newRecoveryTest(t, `export async function run(wf) { return await wf.ask("Continue?"); }`, 0)
	r := recoveryRunner(t)
	r.Start(f.run.ID)
	for i := int64(1); i <= maxReplacements+1; i++ {
		f.kill(t, r, i)
	}
	w, steps := f.wait(t, func(w model.Workflow, _ []model.WorkflowStep) bool { return w.State == model.WorkflowFailed })
	if w.Generation != maxReplacements+1 || !strings.Contains(w.Error, "replacements") || len(steps) != 1 || steps[0].State != model.StepFailed {
		t.Fatalf("workflow after repeated crashes: %+v, steps: %+v", w, steps)
	}
	checkRecoveryTranscript(t, w, 1)
}

func TestCancelAfterRunnerCrash(t *testing.T) {
	f := newRecoveryTest(t, `export async function run(wf) { await wf.sleep(60000); }`, 0)
	r := recoveryRunner(t)
	oldStop := service.StopWorkflow
	t.Cleanup(func() { service.StopWorkflow = oldStop })
	service.StopWorkflow = r.Stop
	r.Start(f.run.ID)
	f.kill(t, r, 1)
	if _, err := service.CancelWorkflow(t.Context(), f.actor, f.run.ID); err != nil {
		t.Fatal(err)
	}
	r.wg.Wait()
	w, steps, err := service.WorkflowRun(t.Context(), f.actor, f.run.ID)
	if err != nil || w.State != model.WorkflowCancelled || w.Generation != 1 || len(steps) != 1 || steps[0].State != model.StepFailed {
		t.Fatalf("cancelled run = %+v, steps = %+v, %v", w, steps, err)
	}
}

func TestScriptFailureDoesNotRestart(t *testing.T) {
	f := newRecoveryTest(t, `export async function run() { throw new Error("EOF"); }`, 0)
	r := recoveryRunner(t)
	r.Start(f.run.ID)
	w, _ := f.wait(t, func(w model.Workflow, _ []model.WorkflowStep) bool { return w.State == model.WorkflowFailed })
	if w.Generation != 1 || !strings.Contains(w.Error, "EOF") {
		t.Fatalf("workflow = %+v", w)
	}
}

func TestLegacyRunWithUnknownOrderStopsBeforeExecution(t *testing.T) {
	f := newRecoveryTest(t, `export async function run(wf) { return await wf.task("coder","unexpected"); }`, 0)
	ctx := t.Context()
	if _, err := model.Write.ClaimStep(ctx, model.ClaimStepParams{
		WorkflowID: f.run.ID, Key: "prior", Seq: 1, State: model.StepDone, Kind: "agents", OutputJSON: "[]", ReleaseOrder: -1,
	}); err != nil {
		t.Fatal(err)
	}
	r := recoveryRunner(t)
	if err := r.Resume(ctx); err != nil {
		t.Fatal(err)
	}
	w, _ := f.wait(t, func(w model.Workflow, _ []model.WorkflowStep) bool { return w.State == model.WorkflowFailed })
	if !strings.Contains(w.Error, "cannot recover result order") {
		t.Fatal(w.Error)
	}
	if tasks, err := model.Read.ListWorkflowTasks(ctx, f.run.ID); err != nil || len(tasks) != 0 {
		t.Fatalf("tasks = %+v, %v", tasks, err)
	}
}
