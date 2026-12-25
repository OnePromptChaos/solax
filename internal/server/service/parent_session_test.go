package service_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/internal/server/service"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

type projectParent struct {
	*env
	root     model.Task
	id       string
	machine  string
	delegate model.Actor
}

func newProjectParent(t *testing.T) projectParent {
	t.Helper()
	ctx := t.Context()
	e := newEnv(t)
	m := e.machine(t, "mac", 'a',
		botDef{Name: "coder", Runtime: protocol.KindClaude},
		botDef{Name: "reviewer", Runtime: protocol.KindClaude})
	p, err := service.CreateProject(ctx, e.human, service.ProjectSpec{Name: "app", Machine: m.ID, Path: "/app"})
	is(t, err, nil)
	root, err := dispatchTask(ctx, e.human, "coder", p.ID, "implement")
	is(t, err, nil)
	stub(t, &service.Online, func(id string) bool { return id == m.ID })
	stub(t, &service.CloseSession, func(context.Context, string, string) error { return nil })
	parent := projectParent{
		env: e, root: root, id: protocol.PublicSessionID("task", root.ID), machine: m.ID,
		delegate: model.Actor{Kind: model.AuthorDelegate, ID: string(root.BotID), OwnerID: e.owner.ID, SessionID: root.SessionID, TaskID: root.ID},
	}
	deliverInput(t, root)
	parent.emit(t, root, 1, protocol.Running(protocol.CauseInput))
	return parent
}

func deliverInput(t *testing.T, j model.Task) {
	t.Helper()
	ctx := t.Context()
	ds, err := service.PendingDeliveries(ctx)
	is(t, err, nil)
	for _, d := range ds {
		if d.SessionID != j.SessionID {
			continue
		}
		if ok, err := service.Claim(ctx, d); !ok || err != nil {
			t.Fatalf("claim = %v, %v", ok, err)
		}
		if stopped, err := service.Delivered(ctx, d); stopped || err != nil {
			t.Fatalf("delivery stopped = %v, %v", stopped, err)
		}
		return
	}
	t.Fatalf("no pending delivery for %s", j.ID)
}

func (p projectParent) emit(t *testing.T, j model.Task, seq uint64, update acp.SessionUpdate) {
	t.Helper()
	ev := protocol.NewEvent("turn", update)
	ev.SessionID, ev.Seq = acp.SessionID(j.SessionID), seq
	is(t, service.SessionEvent(t.Context(), p.machine, ev), nil)
}

func (p projectParent) checkReports(t *testing.T, child string, want ...string) {
	t.Helper()
	reports := func(id string) []acp.SessionUpdateSessionMessage {
		t.Helper()
		rows, err := model.Read.ListPublicEvents(t.Context(), p.owner.ID, id, 0)
		is(t, err, nil)
		var out []acp.SessionUpdateSessionMessage
		for _, row := range rows {
			if msg, ok := row.Payload.Event.Update.(acp.SessionUpdateSessionMessage); ok && msg.SenderSessionID.Or("") == acp.SessionID(child) {
				out = append(out, msg)
			}
		}
		return out
	}
	in, out := reports(p.id), reports(child)
	if len(in) != len(want) || len(out) != len(want) {
		t.Fatalf("parent reports = %d, child reports = %d, want %d", len(in), len(out), len(want))
	}
	for i, text := range want {
		if in[i].RecipientSessionID.Or("") != acp.SessionID(p.id) || out[i].RecipientSessionID.Or("") != acp.SessionID(p.id) ||
			in[i].MessageID == "" || out[i].MessageID == "" || in[i].SenderMessageID.Or("") != out[i].MessageID ||
			out[i].RecipientMessageID.Or("") != in[i].MessageID ||
			protocol.Text(in[i].Content.Or(nil)) != text || protocol.Text(out[i].Content.Or(nil)) != text {
			t.Fatalf("report %d: got %+v and %+v, want paired messages for %q", i, in[i], out[i], text)
		}
	}
}

func TestProjectParentTaskReports(t *testing.T) {
	ctx := t.Context()
	p := newProjectParent(t)
	child, err := dispatchTask(ctx, p.delegate, "reviewer", p.root.ProjectID, "review")
	is(t, err, nil)
	id := protocol.PublicSessionID("task", child.ID)
	s, err := model.Read.GetPublicSession(ctx, p.owner.ID, id)
	if err != nil || s.ParentID != p.id || s.RootID != p.id || s.ReadOnly || child.ChatID != "" || child.ParentSessionID != p.id {
		t.Fatalf("child session = %+v, %v", s, err)
	}
	p.emit(t, p.root, 2, protocol.EndTurn("waiting", nil))
	deliverInput(t, child)
	p.emit(t, child, 1, protocol.Running(protocol.CauseInput))
	p.emit(t, child, 2, protocol.EndTurn("checked", nil))
	p.emit(t, child, 2, protocol.EndTurn("checked", nil))
	p.checkReports(t, id, "checked")
	if root, err := model.Read.GetTask(ctx, p.root.ID); err != nil || root.State != model.TaskQueued {
		t.Fatalf("parent after child result = %+v, %v", root, err)
	}
	pending, err := model.Read.ListPendingInputs(ctx, p.root.SessionID)
	if err != nil || len(pending) != 1 || !pending[0].System || pending[0].Mode != protocol.ModeFollowUp ||
		!strings.Contains(pending[0].Text, "checked") {
		t.Fatalf("parent wake = %+v, %v", pending, err)
	}
	deliverInput(t, p.root)
	p.emit(t, p.root, 3, protocol.UserMessage(pending[0].ID, pending[0].Text))
	p.checkUserMessages(t, p.id, "implement")
}

func (p projectParent) checkUserMessages(t *testing.T, id string, want ...string) {
	t.Helper()
	rows, err := model.Read.ListPublicEvents(t.Context(), p.owner.ID, id, 0)
	is(t, err, nil)
	var got []string
	for _, row := range rows {
		if msg, ok := row.Payload.Event.Update.(acp.SessionUpdateUserMessage); ok && !msg.Content.IsZero() {
			got = append(got, protocol.Text(msg.Content.Or(nil)))
		}
	}
	if !slices.Equal(got, want) {
		t.Fatalf("session %s has user messages %q, want %q", id, got, want)
	}
}

func TestProjectParentChildPromptScope(t *testing.T) {
	ctx := t.Context()
	p := newProjectParent(t)
	other, err := dispatchTask(ctx, p.human, "coder", p.root.ProjectID, "unrelated")
	is(t, err, nil)
	child, err := dispatchTask(ctx, p.delegate, "reviewer", p.root.ProjectID, "review")
	is(t, err, nil)
	deliverInput(t, child)
	nested := model.Actor{Kind: model.AuthorDelegate, ID: string(child.BotID), OwnerID: p.owner.ID, SessionID: child.SessionID, TaskID: child.ID}
	_, err = dispatchTask(ctx, nested, "coder", p.root.ProjectID, "recurse")
	is(t, err, errs.ErrForbidden)
	wrong := p.delegate
	wrong.SessionID = other.SessionID
	_, err = promptTask(ctx, wrong, child.ID, "unrelated prompt", protocol.ModeFollowUp)
	is(t, err, errs.ErrForbidden)
	req := service.ACPPrompt{
		SessionID: protocol.PublicSessionID("task", other.ID), TargetID: protocol.PublicSessionID("task", child.ID),
		Text: "check tests", IdempotencyKey: "follow",
	}
	_, err = service.PromptACP(ctx, p.human, req)
	is(t, err, errs.ErrForbidden)
	req.SessionID = p.id
	msg, err := service.PromptACP(ctx, p.human, req)
	is(t, err, nil)
	if retry, err := service.PromptACP(ctx, p.human, req); err != nil || retry != msg {
		t.Fatalf("retry = %q, %v, want %q", retry, err, msg)
	}
	input, err := model.Read.GetInput(ctx, msg)
	if err != nil || input.SessionID != child.SessionID || input.Author != model.AuthorHuman {
		t.Fatalf("child input = %+v, %v", input, err)
	}
	notes, err := model.Read.ListPendingInputs(ctx, p.root.SessionID)
	if err != nil || len(notes) != 1 || notes[0].Mode != protocol.ModeNote || !notes[0].System {
		t.Fatalf("parent notes = %+v, %v", notes, err)
	}
	deliverInput(t, child)
	p.emit(t, child, 1, protocol.UserMessage(msg, req.Text))
	p.checkUserMessages(t, p.id, "implement")
	p.checkUserMessages(t, req.TargetID, "review", req.Text)
}

func TestProjectParentWorkflowReports(t *testing.T) {
	ctx := t.Context()
	p := newProjectParent(t)
	stub(t, &service.CheckWorkflow, func(context.Context, string) (protocol.WorkflowMeta, error) {
		return protocol.WorkflowMeta{Name: "review"}, nil
	})
	id, err := service.NewACPSession(ctx, p.delegate, protocol.ACPSetup{Kind: "workflow", Source: "review"})
	is(t, err, nil)
	_, err = service.PromptACP(ctx, p.delegate, service.ACPPrompt{SessionID: id, Text: "start"})
	is(t, err, nil)
	s, err := model.Read.GetPublicSession(ctx, p.owner.ID, id)
	if err != nil || s.ParentID != p.id || s.RootID != p.id || s.ReadOnly || s.State != "pending" {
		t.Fatalf("workflow session = %+v, %v", s, err)
	}
	_, err = service.ApproveWorkflow(ctx, p.human, s.ObjectID, protocol.ApproveWorkflowRequest{})
	is(t, err, nil)
	w, err := service.BeginExecution(ctx, s.ObjectID, 0)
	is(t, err, nil)
	if w.ParentSessionID != p.id || w.ChatID != "" {
		t.Fatalf("unexpected workflow parent %q, chat %q", w.ParentSessionID, w.ChatID)
	}
	p.emit(t, p.root, 2, protocol.EndTurn("waiting", nil))
	task := model.WorkflowStep{WorkflowID: w.ID, Key: "verify", Kind: "task", Seq: 1}
	is(t, service.StartTaskStep(ctx, w.Generation, task, service.TaskCall{Target: service.TaskTarget{Bot: "reviewer"}, Project: p.root.ProjectID, Text: "verify"}), nil)
	tasks, err := model.Read.ListWorkflowTasks(ctx, w.ID)
	if err != nil || len(tasks) != 1 || tasks[0].ParentSessionID != id {
		t.Fatalf("workflow tasks = %+v, %v", tasks, err)
	}
	worker, err := model.Read.GetPublicSession(ctx, p.owner.ID, protocol.PublicSessionID("task", tasks[0].ID))
	if err != nil || worker.RootID != p.id || worker.ParentID != id || worker.ReadOnly {
		t.Fatalf("workflow worker = %+v, %v", worker, err)
	}
	is(t, service.DeliveryFailed(ctx, tasks[0].SessionID, "worker unavailable"), nil)
	step := model.WorkflowStep{WorkflowID: w.ID, Key: "question", Kind: "ask", Seq: 2}
	q := protocol.WorkflowQuestion{Prompt: "Proceed?"}
	for range 2 {
		is(t, service.StepAsk(ctx, w.Generation, step, q), nil)
	}
	pending, err := model.Read.ListPendingInputs(ctx, p.root.SessionID)
	if err != nil || len(pending) != 1 || !pending[0].System || pending[0].Mode != protocol.ModeFollowUp ||
		!strings.Contains(pending[0].Text, q.Prompt) {
		t.Fatalf("parent question = %+v, %v", pending, err)
	}
	_, err = service.AnswerWorkflow(ctx, p.human, w.ID, protocol.AnswerRequest{StepKey: step.Key, Text: "yes"})
	is(t, err, nil)
	is(t, service.FinishWorkflow(ctx, w.Generation, w.ID, nil, errors.New("review failed")), nil)
	p.checkReports(t, id, "Waiting for approval", q.Prompt, "review failed")
}

func TestProjectParentCloseBeforeChildFailure(t *testing.T) {
	t.Run("running", func(t *testing.T) { testClosedParent(t, model.TaskCancelled) })
	t.Run("idle", func(t *testing.T) { testClosedParent(t, model.TaskDone) })
}

func testClosedParent(t *testing.T, want model.TaskState) {
	ctx := t.Context()
	p := newProjectParent(t)
	child, err := dispatchTask(ctx, p.delegate, "reviewer", p.root.ProjectID, "review")
	is(t, err, nil)
	if want == model.TaskDone {
		p.emit(t, p.root, 2, protocol.EndTurn("waiting", nil))
	}
	is(t, service.CloseACPRuntime(ctx, p.human, p.id), nil)
	_, err = dispatchTask(ctx, p.delegate, "reviewer", p.root.ProjectID, "late dispatch")
	is(t, err, errs.ErrForbidden)
	is(t, service.DeliveryFailed(ctx, child.SessionID, "start failed"), nil)
	p.checkReports(t, protocol.PublicSessionID("task", child.ID), "start failed")
	got, err := model.Read.GetTask(ctx, child.ID)
	if err != nil || got.State != model.TaskFailed || got.Error != "start failed" {
		t.Fatalf("child failure = %+v, %v", got, err)
	}
	root, err := model.Read.GetTask(ctx, p.root.ID)
	if err != nil || root.State != want {
		t.Fatalf("parent after child failure = %+v, %v", root, err)
	}
	pending, err := model.Read.ListPendingInputs(ctx, root.SessionID)
	if err != nil || len(pending) != 0 {
		t.Fatalf("closed parent inputs = %+v, %v", pending, err)
	}
	if want == model.TaskDone {
		msg, err := promptTask(ctx, p.human, root.ID, "resume", protocol.ModeFollowUp)
		is(t, err, nil)
		s, err := model.Read.GetSession(ctx, root.SessionID)
		if err != nil || s.Closed {
			t.Fatalf("parent after user prompt = %+v, %v", s, err)
		}
		pending, err = model.Read.ListPendingInputs(ctx, root.SessionID)
		if err != nil || len(pending) != 1 || pending[0].ID != msg || pending[0].System {
			t.Fatalf("reopened parent inputs = %+v, %v", pending, err)
		}
	}
}
