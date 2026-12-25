package service_test

import (
	"database/sql"
	"encoding/json"
	"errors"
	"testing"

	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/internal/server/service"
	"github.com/austiecodes/solax/internal/workflowrpc"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

func (e *env) workflow(t *testing.T, id string) int64 {
	t.Helper()
	now := e.clock.now()
	if err := model.Write.SaveWorkflow(t.Context(), model.SaveWorkflowParams{
		ID: id, OwnerID: e.owner.ID, RequestedBy: model.AuthorHuman, State: model.WorkflowRunning,
		CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	w, err := service.BeginExecution(t.Context(), id, 0)
	if err != nil || w.Generation != 1 {
		t.Fatalf("first execution = %+v, %v", w, err)
	}
	return w.Generation
}

func TestWorkflowTaskClaimAndTurn(t *testing.T) {
	ctx := t.Context()
	e := newEnv(t)
	m := e.machine(t, "mac", 'a', botDef{Name: "coder", Runtime: protocol.KindClaude})
	generation := e.workflow(t, "run")
	step := model.WorkflowStep{WorkflowID: "run", Key: "first", Kind: "task", Seq: 1}
	in := service.TaskCall{Target: service.TaskTarget{Bot: "coder"}, Text: "first turn"}
	create := func() error { return service.StartTaskStep(ctx, generation, step, in) }
	res := make(chan error, 2)
	for range 2 {
		go func() { res <- create() }()
	}
	for range 2 {
		if err := <-res; err != nil {
			t.Fatal(err)
		}
	}
	changed := in
	changed.Project = "other"
	is(t, service.StartTaskStep(ctx, generation, step, changed), errs.ErrConflict)
	diverged := step
	diverged.Key = "another"
	is(t, service.StartTaskStep(ctx, generation, diverged, in), service.ErrStepDiverged)
	tasks, err := model.Read.ListWorkflowTasks(ctx, "run")
	if err != nil || len(tasks) != 1 {
		t.Fatalf("tasks = %+v, %v", tasks, err)
	}
	j := tasks[0]
	_, err = promptTask(ctx, e.human, j.ID, "unrelated reply", protocol.ModeFollowUp)
	is(t, err, errs.ErrForbidden)
	inputs, err := model.Read.ListPendingInputs(ctx, j.SessionID)
	if err != nil || len(inputs) != 1 {
		t.Fatalf("inputs = %+v, %v", inputs, err)
	}
	st, err := model.Read.GetStep(ctx, "run", "first")
	if err != nil || st.InputID != inputs[0].ID || st.TargetID != j.ID {
		t.Fatalf("step = %+v, %v", st, err)
	}
	replacement, err := service.BeginExecution(ctx, "run", generation)
	if err != nil {
		t.Fatal(err)
	}
	generation = replacement.Generation
	emit := func(seq uint64, turn string, u acp.SessionUpdate) {
		t.Helper()
		ev := protocol.NewEvent(turn, u)
		ev.Seq, ev.SessionID = seq, acp.SessionID(j.SessionID)
		if err := service.SessionEvent(ctx, m.ID, ev); err != nil {
			t.Fatal(err)
		}
	}
	emit(1, "stale", protocol.EndTurn("old", nil))
	if n, err := model.Write.ClaimInputs(ctx, st.InputID, []string{st.InputID}); err != nil || n != 1 {
		t.Fatalf("claim %d, %v", n, err)
	}
	if _, err := model.Write.MarkClaimSent(ctx, st.InputID, []string{st.InputID}); err != nil {
		t.Fatal(err)
	}
	emit(2, "other", protocol.Running(protocol.CauseAuto))
	emit(3, "other", protocol.EndTurn("automatic", nil))
	emit(4, "current", protocol.Running(protocol.CauseInput))
	emit(5, "stale", protocol.EndTurn("late", nil))
	if ses, err := model.Read.GetSession(ctx, j.SessionID); err != nil || ses.LastSeq != 5 || ses.State != protocol.SessionBusy {
		t.Fatalf("after late idle: %+v, %v", ses, err)
	}
	if pending, err := model.Read.PendingTaskStep(ctx, j.ID); err != nil || pending.TurnID != "current" {
		t.Fatalf("pending = %+v, %v", pending, err)
	}
	emit(6, "current", protocol.EndTurn("first result", nil))
	if err := create(); err != nil {
		t.Fatal(err)
	}
	reply := model.WorkflowStep{WorkflowID: "run", Kind: "reply", Key: "next", Seq: 2}
	followup := service.TaskCall{TaskID: j.ID, Text: "second turn"}
	for i, key := range []string{"next", "other"} {
		r := reply
		r.Key, r.Seq = key, reply.Seq+i
		go func() { res <- service.StartTaskStep(ctx, generation, r, followup) }()
	}
	a, b := <-res, <-res
	if a == nil {
		a, b = b, a
	}
	if !errors.Is(a, errs.ErrConflict) || b != nil {
		t.Fatalf("concurrent replies = %v and %v", a, b)
	}
	pending, err := model.Read.PendingTaskStep(ctx, j.ID)
	if err != nil {
		t.Fatal(err)
	}
	reply.Key, reply.Seq = pending.Key, pending.Seq
	if err := service.StartTaskStep(ctx, generation, reply, followup); err != nil {
		t.Fatal(err)
	}
	if ins, err := model.Read.ListPendingInputs(ctx, j.SessionID); err != nil || len(ins) != 1 || ins[0].ID != pending.InputID {
		t.Fatalf("reply inputs = %+v, %v", ins, err)
	}
	if err := service.CloseACPRuntime(ctx, e.human, protocol.PublicSessionID("task", j.ID)); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]model.TaskState{"first": model.TaskDone, pending.Key: model.TaskCancelled} {
		s, err := model.Read.GetStep(ctx, "run", key)
		var out workflowrpc.TaskOutcome
		if err != nil || s.State != model.StepDone || json.Unmarshal([]byte(s.OutputJSON), &out) != nil || out.State != want || key == "first" && out.Result != "first result" {
			t.Fatalf("step %s = %+v, %v", key, s, err)
		}
	}
}

func TestWorkflowStepRollbackAndAuthorization(t *testing.T) {
	ctx := t.Context()
	e := newEnv(t)
	e.machine(t, "mac", 'a', botDef{Name: "coder", Runtime: protocol.KindClaude})
	generation := e.workflow(t, "run")
	step := model.WorkflowStep{WorkflowID: "run", Seq: 1, Kind: "task", Key: "setup", Fingerprint: "setup"}
	is(t, service.StartTaskStep(ctx, generation, step, service.TaskCall{Target: service.TaskTarget{Bot: "missing"}, Text: "first"}), errs.ErrNotFound)
	_, err := model.Read.GetStep(ctx, "run", "setup")
	is(t, err, sql.ErrNoRows)
	if tasks, err := model.Read.ListWorkflowTasks(ctx, "run"); err != nil || len(tasks) != 0 {
		t.Fatalf("tasks = %+v, %v", tasks, err)
	}

	q := protocol.WorkflowQuestion{Prompt: "Ship?", Options: []string{"yes", "no"}}
	step.Kind = "ask"
	if err := service.StepAsk(ctx, generation, step, q); err != nil {
		t.Fatal(err)
	}
	if err := service.StepAsk(ctx, generation, step, q); err != nil {
		t.Fatal(err)
	}
	is(t, service.StepAsk(ctx, generation, step, protocol.WorkflowQuestion{Prompt: "Other question"}), errs.ErrConflict)
	answer := protocol.AnswerRequest{StepKey: step.Key, Choice: "yes"}
	other := e.human
	other.OwnerID = "other"
	_, err = service.AnswerWorkflow(ctx, other, "run", answer)
	is(t, err, errs.ErrNotFound)
	e.clock.add(service.WorkflowTimeout)
	_, err = service.AnswerWorkflow(ctx, e.human, "run", answer)
	is(t, err, errs.ErrConflict)
	if st, err := model.Read.GetStep(ctx, "run", "setup"); err != nil || st.State != model.StepPending || st.OutputJSON != "" {
		t.Fatalf("question = %+v, %v", st, err)
	}
}

func TestWorkflowPendingStepCannotOverwriteAnswer(t *testing.T) {
	ctx := t.Context()
	e := newEnv(t)
	generation := e.workflow(t, "run")
	st := model.WorkflowStep{WorkflowID: "run", Seq: 1, Key: "question", Kind: "ask", Fingerprint: "question"}
	if err := service.StepAsk(ctx, generation, st, protocol.WorkflowQuestion{Prompt: "Which version?"}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.AnswerWorkflow(ctx, e.human, "run", protocol.AnswerRequest{StepKey: st.Key, Text: "v2"}); err != nil {
		t.Fatal(err)
	}
	st.State, st.OutputJSON = model.StepFailed, `"late error"`
	is(t, service.RecordStep(ctx, generation, st), errs.ErrConflict)
	got, err := model.Read.GetStep(ctx, "run", st.Key)
	if err != nil || got.State != model.StepDone || got.OutputJSON != `{"choice":"","text":"v2"}` {
		t.Fatalf("question = %+v, %v", got, err)
	}
}
