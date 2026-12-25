package service_test

import (
	"database/sql"
	"encoding/json"
	"testing"

	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/internal/server/service"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestWorkflowActorCannotBypassStepClaims(t *testing.T) {
	ctx := t.Context()
	e := newEnv(t)
	e.machine(t, "mac", 'a', botDef{Name: "coder", Runtime: protocol.KindClaude})
	generation := e.workflow(t, "run")
	w, err := model.Read.GetWorkflow(ctx, "run")
	is(t, err, nil)
	actor := service.WorkflowActor(w)
	_, err = dispatchTask(ctx, actor, "coder", "", "Run tests")
	is(t, err, errs.ErrForbidden)
	st := model.WorkflowStep{WorkflowID: w.ID, Key: "task", Seq: 1, Kind: "task"}
	is(t, service.StartTaskStep(ctx, generation, st, service.TaskCall{Target: service.TaskTarget{Bot: "coder"}, Text: "Run tests"}), nil)
	st, err = model.Read.GetStep(ctx, w.ID, st.Key)
	is(t, err, nil)
	_, err = promptTask(ctx, actor, st.TargetID, "again", protocol.ModeFollowUp)
	is(t, err, errs.ErrForbidden)
	err = service.CloseACPRuntime(ctx, actor, protocol.PublicSessionID("task", st.TargetID))
	is(t, err, errs.ErrForbidden)
}

func TestWorkflowReplacementRejectsStaleWrites(t *testing.T) {
	ctx := t.Context()
	e := newEnv(t)
	e.machine(t, "mac", 'a', botDef{Name: "coder", Runtime: protocol.KindClaude})
	old := e.workflow(t, "run")
	q := model.WorkflowStep{WorkflowID: "run", Key: "ask", Kind: "ask", Seq: 1}
	timer := model.WorkflowStep{
		WorkflowID: "run", Key: "timer", Kind: "sleep", Seq: 2,
		State: model.StepPending, WakeAt: sql.NullTime{Time: e.clock.now(), Valid: true},
	}
	read := model.WorkflowStep{
		WorkflowID: "run", Key: "read", Kind: "bots", Seq: 3,
		State: model.StepDone, OutputJSON: "[]",
	}
	is(t, service.StepAsk(ctx, old, q, protocol.WorkflowQuestion{Prompt: "Proceed?"}), nil)
	is(t, service.RecordStep(ctx, old, timer), nil)
	is(t, service.RecordStep(ctx, old, read), nil)
	is(t, service.WorkflowLog(ctx, old, "run", 1, "first"), nil)

	results := make(chan error, 2)
	for range 2 {
		go func() {
			_, err := service.BeginExecution(ctx, "run", old)
			results <- err
		}()
	}
	first, second := <-results, <-results
	if first != nil {
		first, second = second, first
	}
	is(t, first, nil)
	is(t, second, service.ErrStaleExecution)
	current := old + 1

	task := model.WorkflowStep{WorkflowID: "run", Key: "task", Kind: "task", Seq: 4}
	is(t, service.StartTaskStep(ctx, old, task, service.TaskCall{Target: service.TaskTarget{Bot: "coder"}, Text: "Run tests"}), service.ErrStaleExecution)
	q.Key, q.Seq = "other", 5
	is(t, service.StepAsk(ctx, old, q, protocol.WorkflowQuestion{Prompt: "Another?"}), service.ErrStaleExecution)
	read.Key, read.Seq = "new", 6
	is(t, service.RecordStep(ctx, old, read), service.ErrStaleExecution)
	is(t, service.CompleteSleep(ctx, old, timer), service.ErrStaleExecution)
	_, err := service.ReleaseStep(ctx, old, "run", "read")
	is(t, err, service.ErrStaleExecution)
	is(t, service.WorkflowLog(ctx, old, "run", 2, "late"), service.ErrStaleExecution)
	is(t, service.FinishWorkflow(ctx, old, "run", json.RawMessage("false"), nil), service.ErrStaleExecution)

	if tasks, err := model.Read.ListWorkflowTasks(ctx, "run"); err != nil || len(tasks) != 0 {
		t.Fatalf("tasks = %+v, %v", tasks, err)
	}
	w, steps, err := service.WorkflowRun(ctx, e.human, "run")
	if err != nil || w.State != model.WorkflowWaiting || w.Generation != current || w.Logs != "first" || w.LogSeq != 1 || w.Result != "" {
		t.Fatalf("replacement = %+v, %v", w, err)
	}
	if len(steps) != 3 || steps[1].State != model.StepPending || steps[2].ReleaseOrder != 0 {
		t.Fatalf("steps = %+v", steps)
	}

	_, err = service.AnswerWorkflow(ctx, e.human, "run", protocol.AnswerRequest{StepKey: "ask", Text: "yes"})
	is(t, err, nil)
	is(t, service.CompleteSleep(ctx, current, timer), nil)
	is(t, service.WorkflowLog(ctx, current, "run", 1, "duplicate"), nil)
	is(t, service.WorkflowLog(ctx, current, "run", 2, "second"), nil)
	is(t, service.FinishWorkflow(ctx, current, "run", json.RawMessage("true"), nil), nil)
	is(t, service.FinishWorkflow(ctx, current, "run", nil, service.ErrWorkflowTimeout), service.ErrStaleExecution)
	_, err = service.BeginExecution(ctx, "run", current)
	is(t, err, service.ErrStaleExecution)
	w, err = model.Read.GetWorkflow(ctx, "run")
	if err != nil || w.State != model.WorkflowDone || w.Result != "true" || w.Logs != "first\nsecond" {
		t.Fatalf("final workflow = %+v, %v", w, err)
	}
}

func TestWorkflowReplacementKeepsDeadline(t *testing.T) {
	ctx := t.Context()
	e := newEnv(t)
	old := e.workflow(t, "run")
	start := e.clock.now()
	timer := model.WorkflowStep{
		WorkflowID: "run", Key: "timer", Seq: 1, Kind: "sleep", State: model.StepPending,
		WakeAt: sql.NullTime{Time: start.Add(service.WorkflowTimeout), Valid: true},
	}
	is(t, service.RecordStep(ctx, old, timer), nil)
	timer.WakeAt.Time = start
	is(t, service.CompleteSleep(ctx, old, timer), errs.ErrInvalid)
	e.clock.add(service.WorkflowTimeout)
	w, err := service.BeginExecution(ctx, "run", old)
	if err != nil || w.CreatedAt != start || w.Generation != old+1 {
		t.Fatalf("expired workflow = %+v, %v", w, err)
	}
	is(t, service.CompleteSleep(ctx, w.Generation, timer), service.ErrWorkflowTimeout)
	is(t, service.WorkflowLog(ctx, w.Generation, w.ID, 1, "late"), service.ErrWorkflowTimeout)
	is(t, service.RecordStep(ctx, w.Generation, timer), service.ErrWorkflowTimeout)
	_, err = service.ReleaseStep(ctx, w.Generation, w.ID, timer.Key)
	is(t, err, service.ErrWorkflowTimeout)
	is(t, service.FinishWorkflow(ctx, w.Generation, w.ID, json.RawMessage("true"), nil), nil)
	w, steps, err := service.WorkflowRun(ctx, e.human, "run")
	if err != nil || w.State != model.WorkflowFailed || w.Error != service.ErrWorkflowTimeout.Error() ||
		w.Result != "" || w.Logs != "" || len(steps) != 1 || steps[0].State != model.StepFailed {
		t.Fatalf("late result = %+v, steps = %+v, %v", w, steps, err)
	}
}

func TestWorkflowReleaseOrder(t *testing.T) {
	ctx := t.Context()
	e := newEnv(t)
	generation := e.workflow(t, "run")
	steps := []model.WorkflowStep{
		{WorkflowID: "run", Key: "a", Seq: 1, Kind: "bots", State: model.StepDone, OutputJSON: "[]"},
		{WorkflowID: "run", Key: "b", Seq: 2, Kind: "recall", State: model.StepFailed, OutputJSON: `"missing"`},
		{WorkflowID: "run", Key: "c", Seq: 3, Kind: "task", State: model.StepDone, TargetID: "task", OutputJSON: `{"id":"task","state":"done"}`},
		{WorkflowID: "run", Key: "d", Seq: 4, Kind: "sleep", State: model.StepPending},
	}
	for _, st := range steps {
		is(t, service.RecordStep(ctx, generation, st), nil)
	}
	_, err := service.ReleaseStep(ctx, generation, "run", "d")
	is(t, err, errs.ErrConflict)
	if n, err := service.ReleaseStep(ctx, generation, "run", "b"); err != nil || n != 1 {
		t.Fatalf("first release = %d, %v", n, err)
	}

	type release struct {
		key   string
		order int64
		err   error
	}
	results := make(chan release, 6)
	for range 2 {
		for _, key := range []string{"a", "b", "c"} {
			go func() {
				n, err := service.ReleaseStep(ctx, generation, "run", key)
				results <- release{key, n, err}
			}()
		}
	}
	orders := map[string]int64{"b": 1}
	for range 6 {
		r := <-results
		if n, ok := orders[r.key]; r.err != nil || ok && n != r.order {
			t.Fatalf("release = %+v, prior orders = %v", r, orders)
		}
		orders[r.key] = r.order
	}
	if a, c := orders["a"], orders["c"]; min(a, c) != 2 || max(a, c) != 3 {
		t.Fatalf("orders = %v", orders)
	}

	w, err := service.BeginExecution(ctx, "run", generation)
	is(t, err, nil)
	for _, st := range steps[:3] {
		conflict := st
		conflict.OutputJSON = "null"
		is(t, service.RecordStep(ctx, w.Generation, conflict), errs.ErrConflict)
		n, err := service.ReleaseStep(ctx, w.Generation, "run", st.Key)
		if err != nil || n != orders[st.Key] {
			t.Fatalf("replay %s = %d, %v", st.Key, n, err)
		}
		got, err := model.Read.GetStep(ctx, "run", st.Key)
		if err != nil || got.OutputJSON != st.OutputJSON || got.State != st.State || got.ReleaseOrder != n {
			t.Fatalf("saved step = %+v, %v", got, err)
		}
	}

	next := e.workflow(t, "resume")
	reused, err := model.Read.GetStep(ctx, "run", "c")
	is(t, err, nil)
	reused.WorkflowID = "resume"
	is(t, service.RecordStep(ctx, next, reused), nil)
	if n, err := service.ReleaseStep(ctx, next, "resume", reused.Key); err != nil || n != 1 {
		t.Fatalf("resumed release = %d, %v", n, err)
	}
	_, err = service.CancelWorkflow(ctx, e.human, "run")
	is(t, err, nil)
	_, err = service.ReleaseStep(ctx, w.Generation, "run", "a")
	is(t, err, service.ErrStaleExecution)
	_, err = service.BeginExecution(ctx, "run", w.Generation)
	is(t, err, service.ErrStaleExecution)
}
