package server_test

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/austiecodes/solax/internal/agent"
	"github.com/austiecodes/solax/internal/agent/agenttest"
	"github.com/austiecodes/solax/internal/auth"
	"github.com/austiecodes/solax/internal/server/model"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/protocol"
)

type projectDelegate struct {
	*client.Client
	task protocol.Task
	root string
}

func newDelegates(t *testing.T) (*rig, projectDelegate, projectDelegate) {
	t.Helper()
	ctx := t.Context()
	r := newRig(t, func(_ *rig, _ agent.SessionSpec, text string) string {
		return "received " + text
	}, func(f *agenttest.FakeRuntime) {
		f.Silent = func(in protocol.Input) bool { return in.Text() == "hold" }
	})
	r.watch(t)
	r.addBot(t, "coder")
	r.addBot(t, "reviewer")
	p, err := r.client.CreateProject(ctx, protocol.CreateProjectRequest{Name: "app", Machine: "mac", Path: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	start := func(text string) projectDelegate {
		t.Helper()
		j, err := r.client.Dispatch(ctx, protocol.DispatchRequest{Bot: "coder", Project: p.ID, Prompt: text})
		if err != nil {
			t.Fatal(err)
		}
		waitFor(t, "idle parent "+text, func() bool {
			got, err := r.client.Task(ctx, j.ID)
			return err == nil && got.State == protocol.TaskDone
		})
		return projectDelegate{client.New(r.url, taskToken(t, r, j)), j, protocol.PublicSessionID("task", j.ID)}
	}
	return r, start("first"), start("second")
}

func taskToken(t *testing.T, r *rig, j protocol.Task) string {
	t.Helper()
	for _, spec := range slices.Backward(r.fake.Starts()) {
		if spec.SessionID == j.SessionID {
			return spec.Env["SOLAX_TOKEN"]
		}
	}
	t.Fatalf("missing runtime for task %s", j.ID)
	return ""
}

func requireDenied(t *testing.T, err error) {
	t.Helper()
	e, ok := errors.AsType[*client.Error](err)
	if !ok || (e.Status != 401 && e.Status != 403 && e.Status != 404) {
		t.Fatalf("expected an authorization or not-found error, got %v", err)
	}
}

func TestDelegationTaskRouting(t *testing.T) {
	ctx := t.Context()
	r, a, b := newDelegates(t)
	lib, err := r.client.CreateProject(ctx, protocol.CreateProjectRequest{Name: "lib", Machine: "mac", Path: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if all, err := a.Bots(ctx); err != nil || len(all) != 2 {
		t.Fatalf("bots = %+v, %v", all, err)
	}
	if all, err := a.Projects(ctx); err != nil || len(all) != 2 {
		t.Fatalf("projects = %+v, %v", all, err)
	}
	if all, err := a.Machines(ctx); err != nil || len(all) != 1 {
		t.Fatalf("machines = %+v, %v", all, err)
	}
	type result struct {
		task protocol.Task
		err  error
	}
	dispatch := func(from projectDelegate, project, text string) <-chan result {
		ch := make(chan result, 1)
		go func() {
			j, err := from.Dispatch(ctx, protocol.DispatchRequest{Bot: "reviewer", Project: project, Prompt: text})
			ch <- result{j, err}
		}()
		return ch
	}
	first, second := dispatch(a, "", "alpha"), dispatch(b, lib.ID, "beta")
	x, y := <-first, <-second
	if x.err != nil || y.err != nil {
		t.Fatalf("dispatch errors = %v, %v", x.err, y.err)
	}
	if x.task.ProjectID != a.task.ProjectID || y.task.ProjectID != lib.ID ||
		x.task.ParentSessionID != a.root || y.task.ParentSessionID != b.root || x.task.RequestedBy != "delegate" || y.task.RequestedBy != "delegate" {
		t.Fatalf("delegated tasks = %+v, %+v", x.task, y.task)
	}
	check := func(parent projectDelegate, child protocol.Task, want ...string) {
		t.Helper()
		waitFor(t, "parent reply to "+want[len(want)-1], func() bool {
			j, err := r.client.Task(ctx, parent.task.ID)
			return err == nil && j.State == protocol.TaskDone && strings.Contains(j.Result, want[len(want)-1])
		})
		waitFor(t, "live reports on "+parent.root, func() bool {
			var got []string
			for _, e := range r.live.snapshot() {
				msg, ok := e.Update.(acp.SessionUpdateSessionMessage)
				if !ok || string(e.SessionID) != parent.root {
					continue
				}
				if string(msg.SenderSessionID.Or("")) != protocol.PublicSessionID("task", child.ID) {
					t.Fatalf("wrong child in %s: %+v", parent.root, msg)
				}
				got = append(got, protocol.Text(msg.Content.Or(nil)))
			}
			if len(got) < len(want) {
				return false
			}
			if !slices.Equal(got, want) {
				t.Fatalf("reports on %s = %q, want %q", parent.root, got, want)
			}
			return true
		})
	}
	check(a, x.task, "received alpha")
	check(b, y.task, "received beta")
	if j, err := a.FollowUp(ctx, x.task.Code(), "again"); err != nil || j.ID != x.task.ID || j.TurnBy != "delegate" {
		t.Fatalf("follow-up = %+v, %v", j, err)
	}
	check(a, x.task, "received alpha", "received again")
	check(b, y.task, "received beta")
	if tasks, err := a.Tasks(ctx, 10); err != nil || len(tasks) != 1 || tasks[0].ID != x.task.ID {
		t.Fatalf("visible tasks = %+v, %v", tasks, err)
	}
	for _, ref := range []string{a.task.ID, b.task.ID, y.task.ID, y.task.Code()} {
		_, err := a.Task(ctx, ref)
		requireDenied(t, err)
	}
	_, err = a.SessionInputs(ctx, y.task.SessionID)
	requireDenied(t, err)
	if watch, err := a.DialACP(ctx, client.ACPHandlers{Watch: true}); err == nil {
		watch.Close()
		t.Fatal("delegate subscribed to the owner-wide feed")
	}
	ac, err := a.DialACP(ctx, client.ACPHandlers{})
	if err != nil {
		t.Fatal(err)
	}
	defer ac.Close()
	if list, err := ac.List(ctx, acp.ListSessionsRequest{}); err != nil || len(list.Sessions) != 1 ||
		string(list.Sessions[0].SessionID) != protocol.PublicSessionID("task", x.task.ID) {
		t.Fatalf("visible ACP sessions = %+v, %v", list, err)
	}
	if _, err := ac.Status(ctx, acp.SessionID(protocol.PublicSessionID("task", y.task.ID))); err == nil {
		t.Fatal("sibling task was visible through ACP")
	}
	token := taskToken(t, r, x.task)
	if claims, err := auth.Verify(ctx, token); err != nil || claims.Delegate {
		t.Fatalf("unexpected child claims = %+v, %v", claims, err)
	}
	if _, err := client.New(r.url, token).Dispatch(ctx, protocol.DispatchRequest{Bot: "coder", Prompt: "recurse"}); err == nil {
		t.Fatal("a delegated task started a new task")
	}
}

func TestDelegationCancelAndClose(t *testing.T) {
	ctx := t.Context()
	r, a, b := newDelegates(t)
	j, err := a.Dispatch(ctx, protocol.DispatchRequest{Bot: "reviewer", Prompt: "hold"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.CancelTask(ctx, j.ID); err == nil {
		t.Fatal("sibling cancelled a task")
	}
	if got, err := a.CancelTask(ctx, j.ID); err != nil || got.State != protocol.TaskCancelled {
		t.Fatalf("cancel = %+v, %v", got, err)
	}
	wire, err := a.DialACP(ctx, client.ACPHandlers{})
	if err != nil {
		t.Fatal(err)
	}
	defer wire.Close()
	if _, err := r.client.CancelTask(ctx, a.task.ID); err != nil {
		t.Fatal(err)
	}
	_, err = a.Tasks(ctx, 10)
	requireDenied(t, err)
	if _, err := wire.List(ctx, acp.ListSessionsRequest{}); err == nil {
		t.Fatal("an open connection kept its authority after close")
	}
	if _, err := r.client.FollowUp(ctx, a.task.ID, "reopen"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "new parent token", func() bool { return taskToken(t, r, a.task) != a.Token })
	if _, err := a.Dispatch(ctx, protocol.DispatchRequest{Bot: "reviewer", Prompt: "stale"}); err == nil {
		t.Fatal("the original credential worked after reopen")
	}
	if _, err := client.New(r.url, taskToken(t, r, a.task)).Tasks(ctx, 10); err != nil {
		t.Fatal(err)
	}
}

func TestDelegationWorkflowScope(t *testing.T) {
	ctx := t.Context()
	r, a, b := newDelegates(t)
	_, err := a.CreateBot(ctx, protocol.CreateBotRequest{Machine: "mac", Name: "extra", Runtime: protocol.KindClaude})
	requireDenied(t, err)
	_, err = a.SaveWorkflow(ctx, fanOutReview)
	requireDenied(t, err)
	run, err := a.StartWorkflow(ctx, protocol.StartWorkflowRequest{Source: `export async function run(wf){return (await wf.ask("Proceed?")).text}`})
	if err != nil || run.RequestedBy != "delegate" || run.State != protocol.WorkflowPending || run.ParentSessionID != a.root {
		t.Fatalf("workflow = %+v, %v", run, err)
	}
	if list, err := a.Workflows(ctx); err != nil || len(list.Runs) != 1 || list.Runs[0].ID != run.ID {
		t.Fatalf("own workflows = %+v, %v", list, err)
	}
	if list, err := b.Workflows(ctx); err != nil || len(list.Runs) != 0 {
		t.Fatalf("sibling workflows = %+v, %v", list, err)
	}
	_, err = b.Workflow(ctx, run.ID)
	requireDenied(t, err)
	_, err = a.ApproveWorkflow(ctx, run.ID, protocol.ApproveWorkflowRequest{})
	requireDenied(t, err)
	if _, err = r.client.ApproveWorkflow(ctx, run.ID, protocol.ApproveWorkflowRequest{}); err != nil {
		t.Fatal(err)
	}
	w := waitWorkflow(t, r, run.ID, protocol.WorkflowWaiting)
	if len(w.Steps) != 1 {
		t.Fatalf("workflow steps = %+v", w.Steps)
	}
	answer := protocol.AnswerRequest{StepKey: w.Steps[0].Key, Text: "accepted"}
	if _, err := b.AnswerWorkflow(ctx, run.ID, answer); err == nil {
		t.Fatal("sibling answered a question")
	}
	if _, err := a.AnswerWorkflow(ctx, run.ID, answer); err != nil {
		t.Fatal(err)
	}
	if w := waitWorkflow(t, r, run.ID, protocol.WorkflowDone); string(w.Result) != `"accepted"` {
		t.Fatalf("workflow result = %s", w.Result)
	}
}

func TestDelegationRejectsForeignOwner(t *testing.T) {
	ctx := t.Context()
	r, a, _ := newDelegates(t)
	if err := model.Write.CreateOwner(ctx, "other-owner", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	token, _, err := auth.CreateClient(ctx, "other-owner", "other-client")
	if err != nil {
		t.Fatal(err)
	}
	other := client.New(r.url, token)
	if _, err := other.RegisterMachine(ctx, protocol.MachineEnrollment{Name: "other", TokenHash: auth.Hash("other")}); err != nil {
		t.Fatal(err)
	}
	ag, err := other.CreateBot(ctx, protocol.CreateBotRequest{Machine: "other", Name: "other", Runtime: protocol.KindClaude})
	if err != nil {
		t.Fatal(err)
	}
	req := protocol.DispatchRequest{Bot: ag.ID, Prompt: "private"}
	private, err := other.Dispatch(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	_, err = a.Task(ctx, private.ID)
	requireDenied(t, err)
	if _, err := a.Dispatch(ctx, req); err == nil {
		t.Fatal("delegate dispatched to another owner's bot")
	}
}
