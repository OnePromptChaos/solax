package workflow

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/internal/server/service"
	"github.com/austiecodes/solax/internal/workflowrpc"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/acprpc"
	"github.com/austiecodes/solax/pkg/protocol"
)

func reverseRun(t *testing.T) (*run, *model.Store, model.Actor) {
	t.Helper()
	ctx := t.Context()
	store, err := model.Open(ctx, filepath.Join(t.TempDir(), "solax.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	svc := service.New(store, nil, nil)
	owner, err := svc.InitOwner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	w := model.Workflow{ID: "run", OwnerID: owner.ID, RequestedBy: model.AuthorHuman, State: model.WorkflowRunning, CreatedAt: now, UpdatedAt: now}
	if err := store.Write.SaveWorkflow(ctx, model.SaveWorkflowParams(w)); err != nil {
		t.Fatal(err)
	}
	w, err = svc.BeginExecution(ctx, w.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	r := New(svc, nil)
	t.Cleanup(r.Close)
	_, cancel := context.WithCancelCause(ctx)
	t.Cleanup(func() { cancel(nil) })
	return &run{id: w.ID, r: r, w: w, child: &childProcess{session: "runner"}, wake: make(chan struct{}), cancel: cancel}, store, model.Actor{Kind: model.AuthorHuman, OwnerID: owner.ID}
}

func reverseCall(t *testing.T, rn *run, method string, params any) any {
	t.Helper()
	m, err := acprpc.Request(1, method, params)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	out, failure := rn.reverse(ctx, m)
	if failure != nil {
		t.Fatalf("%s: %v", method, failure)
	}
	return out
}

func TestReverseRejectsInvalidRequests(t *testing.T) {
	rn, store, _ := reverseRun(t)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	for _, tc := range []struct {
		method string
		params string
		code   acp.ErrorCode
	}{
		{"_solax/unknown", `{}`, acp.ErrorCodeMethodNotFound},
		{workflowrpc.Bots, `{"sessionId":"elsewhere","stepKey":"read","seq":1}`, acp.ErrorCodeResourceNotFound},
		{workflowrpc.Bots, `{"sessionId":"runner","stepKey":"read","seq":1,"ownerId":"other"}`, acp.ErrorCodeInvalidParams},
		{workflowrpc.Bots, `{"sessionId":"runner","stepKey":"read"}`, acp.ErrorCodeInvalidParams},
		{workflowrpc.Dispatch, `{"sessionId":"runner","stepKey":" ","seq":1,"bot":"coder","prompt":"x"}`, acp.ErrorCodeInvalidParams},
		{workflowrpc.Dispatch, `{"sessionId":"runner","stepKey":"x","seq":1,"bot":"coder","prompt":"x","schema":[]}`, acp.ErrorCodeInvalidParams},
		{workflowrpc.Reply, `{"sessionId":"runner","stepKey":"x","seq":1,"taskId":"t","text":"x","project":"override"}`, acp.ErrorCodeInvalidParams},
		{workflowrpc.Recall, `{"sessionId":"runner","stepKey":"x","seq":1,"id":"x","type":"account"}`, acp.ErrorCodeInvalidParams},
		{workflowrpc.Await, `{"sessionId":"runner","stepKey":"unknown"}`, acp.ErrorCodeInvalidParams},
		{workflowrpc.Sleep, `{"sessionId":"runner","stepKey":"timer","seq":1,"ms":-1}`, acp.ErrorCodeInvalidParams},
		{workflowrpc.Sleep, `{"sessionId":"runner","stepKey":"timer","seq":1}`, acp.ErrorCodeInvalidParams},
		{acp.ClientMethodsElicitationCreate, `{"sessionId":"runner","mode":"form","message":"Ship?","_meta":{"solax.dev/step":{"stepKey":"ask","seq":1}},"requestedSchema":{"type":"object","properties":{"text":{"type":"string"}},"required":["choice"]}}`, acp.ErrorCodeInvalidParams},
	} {
		m := acprpc.Message{ID: []byte("1"), Method: tc.method, Params: []byte(tc.params)}
		out, failure := rn.reverse(ctx, m)
		if out != nil || failure == nil || failure.Code != tc.code {
			t.Fatalf("%s %s = %v, %+v, want %d", tc.method, tc.params, out, failure, tc.code)
		}
		if tc.code == acp.ErrorCodeResourceNotFound {
			data, err := failure.Data.As[acp.SessionNotFoundErrorData]()
			if err != nil || data.SessionID != "elsewhere" {
				t.Fatalf("missing session = %+v, %v", data, err)
			}
		}
	}
	if steps, err := store.Read.ListSteps(t.Context(), rn.id); err != nil || len(steps) != 0 {
		t.Fatalf("steps = %+v, %v", steps, err)
	}
}

func TestReverseReadSnapshotAndOwnership(t *testing.T) {
	rn, store, actor := reverseRun(t)
	ctx := t.Context()
	m, err := rn.r.svc.RegisterMachine(ctx, actor, "mac", strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"coder", "planner"} {
		if _, err := rn.r.svc.CreateBot(ctx, actor, service.BotSpec{Machine: m.ID, Name: name, Runtime: protocol.KindClaude}); err != nil {
			t.Fatal(err)
		}
	}
	p := workflowrpc.BotsRequest{SessionID: "runner", Step: workflowrpc.Step{Key: "workers", Seq: 1}}
	list := func() []workflowrpc.BotInfo {
		return reverseCall(t, rn, workflowrpc.Bots, p).(workflowrpc.BotsResult).Bots
	}
	if a := list(); len(a) != 2 || a[0].Name != "coder" || a[1].Name != "planner" || a[0].ID == "" || a[0].MachineID != m.ID {
		t.Fatalf("bots = %+v", a)
	}
	if _, err := rn.r.svc.CreateBot(ctx, actor, service.BotSpec{Machine: m.ID, Name: "reviewer", Runtime: protocol.KindClaude}); err != nil {
		t.Fatal(err)
	}
	p.Label = "new label"
	if a := list(); len(a) != 2 || a[0].Name != "coder" || a[1].Name != "planner" {
		t.Fatalf("saved bots = %+v", a)
	}
	p.Key, p.Seq = "new", 2
	if a := list(); len(a) != 3 {
		t.Fatalf("new bots = %+v", a)
	}
	if err := store.Write.CreateOwner(ctx, "other", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	actor.OwnerID = "other"
	other, err := rn.r.svc.RegisterMachine(ctx, actor, "private", strings.Repeat("b", 64))
	if err != nil {
		t.Fatal(err)
	}
	req, err := acprpc.Request(2, workflowrpc.Recall, workflowrpc.RecallRequest{
		SessionID: "runner", Step: workflowrpc.Step{Key: "private", Seq: 3}, Type: "machine", ID: other.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if out, e := rn.reverse(ctx, req); out != nil || e == nil || strings.Contains(e.Message, other.Name) {
		t.Fatalf("private machine = %v, %v", out, e)
	}
}

func TestReverseTaskSlotsAndReplay(t *testing.T) {
	rn, store, a := reverseRun(t)
	ctx := t.Context()
	replay, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	rn.cancel = cancel
	m, err := rn.r.svc.RegisterMachine(ctx, a, "mac", strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rn.r.svc.CreateBot(ctx, a, service.BotSpec{Machine: m.ID, Name: "coder", Runtime: protocol.KindClaude}); err != nil {
		t.Fatal(err)
	}
	p := workflowrpc.DispatchRequest{SessionID: "runner", Bot: "coder", Prompt: "work"}
	var receipt workflowrpc.Receipt
	for i := 1; i <= workflowrpc.MaxTasks; i++ {
		p.Step = workflowrpc.Step{Key: fmt.Sprintf("task%d", i), Seq: i}
		receipt = reverseCall(t, rn, workflowrpc.Dispatch, p).(workflowrpc.Receipt)
	}
	if receipt.TaskID == "" || receipt.TaskSessionID != "task/"+receipt.TaskID {
		t.Fatalf("receipt = %+v", receipt)
	}
	if out := reverseCall(t, rn, workflowrpc.Dispatch, p); out != receipt {
		t.Fatalf("repeated dispatch = %+v, want %+v", out, receipt)
	}
	reply, err := acprpc.Request(2, workflowrpc.Reply, workflowrpc.ReplyRequest{
		SessionID: "runner", Step: workflowrpc.Step{Key: "premature", Seq: 9}, TaskID: receipt.TaskID, Text: "again",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, e := rn.reverse(ctx, reply); e == nil || e.Code != acp.ErrorCodeInvalidParams || context.Cause(replay) != nil {
		t.Fatalf("concurrent reply = %v, cause = %v", e, context.Cause(replay))
	}
	await := workflowrpc.AwaitRequest{SessionID: "runner", StepKey: p.Key}
	extra := p
	extra.Step = workflowrpc.Step{Key: "extra", Seq: workflowrpc.MaxTasks + 2}
	for method, params := range map[string]any{workflowrpc.Dispatch: extra, workflowrpc.Await: await} {
		call, err := acprpc.Request(2, method, params)
		if err != nil {
			t.Fatal(err)
		}
		wait, stop := context.WithTimeout(ctx, 50*time.Millisecond)
		_, failure := rn.reverse(wait, call)
		stop()
		if failure == nil || failure.Code != acp.ErrorCodeRequestCancelled {
			t.Fatalf("%s: expected a cancelled wait, got %+v", method, failure)
		}
	}
	if tasks, err := store.Read.ListWorkflowTasks(ctx, rn.id); err != nil || len(tasks) != workflowrpc.MaxTasks {
		t.Fatalf("tasks = %d, %v", len(tasks), err)
	}
	if err := rn.r.svc.CloseACPRuntime(ctx, a, protocol.PublicSessionID("task", receipt.TaskID)); err != nil {
		t.Fatal(err)
	}
	got := reverseCall(t, rn, workflowrpc.Await, await).(workflowrpc.AwaitResult).Outcome
	if got.ID != receipt.TaskID || got.SessionID != receipt.TaskSessionID || got.State != model.TaskCancelled {
		t.Fatalf("outcome = %+v", got)
	}
	reverseCall(t, rn, workflowrpc.Dispatch, extra)
	p.Project = "other"
	call, err := acprpc.Request(3, workflowrpc.Dispatch, p)
	if err != nil {
		t.Fatal(err)
	}
	if _, e := rn.reverse(ctx, call); e == nil || e.Code != acp.ErrorCodeInvalidParams || context.Cause(replay) == nil {
		t.Fatalf("conflicting replay = %v, cause = %v", e, context.Cause(replay))
	}
}

func TestReverseRestoredBudget(t *testing.T) {
	rn, store, _ := reverseRun(t)
	ctx := t.Context()
	err := store.Atomic(ctx, func(tx *model.Queries) error {
		for i := 1; i <= workflowrpc.MaxSteps; i++ {
			_, err := tx.ClaimStep(ctx, model.ClaimStepParams{
				WorkflowID: rn.id, Key: fmt.Sprint(i), Kind: "bots", Seq: i, State: model.StepDone,
				Fingerprint: workflowrpc.Fingerprint("bots", "[]"), OutputJSON: "[]",
			})
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	p := workflowrpc.BotsRequest{SessionID: "runner", Step: workflowrpc.Step{Key: "1", Seq: 1}}
	reverseCall(t, rn, workflowrpc.Bots, p)
	p.Key, p.Seq = "extra", workflowrpc.MaxSteps+1
	call, err := acprpc.Request(2, workflowrpc.Bots, p)
	if err != nil {
		t.Fatal(err)
	}
	if _, e := rn.reverse(ctx, call); e == nil || e.Code != acp.ErrorCodeInvalidParams || !strings.Contains(e.Message, "steps") {
		t.Fatalf("new step over budget: %v", e)
	}
}

func TestReverseAwaitReadsOnlyTheRequestedStep(t *testing.T) {
	rn, _, _ := reverseRun(t)
	ctx := t.Context()
	for i, kind := range []string{"task", "reply"} {
		st := model.WorkflowStep{
			WorkflowID: rn.id, Key: kind, Seq: i + 1, Kind: kind, TargetID: "tsk", State: model.StepDone,
			OutputJSON: fmt.Sprintf(`{"id":"tsk","sessionId":"ses_legacy","state":"done","result":"result %d"}`, i+1),
		}
		if err := rn.r.svc.RecordStep(ctx, rn.w.Generation, st); err != nil {
			t.Fatal(err)
		}
	}
	req := workflowrpc.AwaitRequest{SessionID: "runner", StepKey: "task"}
	got := reverseCall(t, rn, workflowrpc.Await, req).(workflowrpc.AwaitResult).Outcome
	if got.Result != "result 1" || got.SessionID != "ses_legacy" {
		t.Fatalf("first result = %+v", got)
	}
}

func TestReversePendingTaskWithoutInput(t *testing.T) {
	rn, _, _ := reverseRun(t)
	ctx := t.Context()
	st := model.WorkflowStep{WorkflowID: rn.id, Key: "old", Seq: 1, Kind: "task", State: model.StepPending, TargetID: "tsk"}
	if err := rn.r.svc.RecordStep(ctx, rn.w.Generation, st); err != nil {
		t.Fatal(err)
	}
	call, err := acprpc.Request(1, workflowrpc.Await, workflowrpc.AwaitRequest{SessionID: "runner", StepKey: st.Key})
	if err != nil {
		t.Fatal(err)
	}
	if _, e := rn.reverse(ctx, call); e == nil || e.Code != acp.ErrorCodeInvalidParams || !strings.Contains(e.Message, "original task input") {
		t.Fatalf("pending task without input = %v", e)
	}
}

func TestReverseSleepKeepsWakeTime(t *testing.T) {
	rn, store, _ := reverseRun(t)
	ctx := t.Context()
	wake := time.Now().UTC().Truncate(time.Millisecond).Add(-time.Minute)
	st := model.WorkflowStep{
		WorkflowID: rn.id, Key: "wait", Kind: "sleep", Seq: 1, State: model.StepPending,
		WakeAt: sql.NullTime{Time: wake, Valid: true}, Fingerprint: workflowrpc.Fingerprint("sleep", "[60000]"),
	}
	if err := rn.r.svc.RecordStep(ctx, rn.w.Generation, st); err != nil {
		t.Fatal(err)
	}
	p := workflowrpc.SleepRequest{SessionID: "runner", Step: workflowrpc.Step{Key: st.Key, Seq: st.Seq}, MS: 60000}
	reverseCall(t, rn, workflowrpc.Sleep, p)
	got, err := store.Read.GetStep(ctx, rn.id, st.Key)
	if err != nil || got.State != model.StepDone || !got.WakeAt.Time.Equal(wake) {
		t.Fatalf("timer = %+v, %v", got, err)
	}
}

func TestReverseReattachQuestion(t *testing.T) {
	rn, _, actor := reverseRun(t)
	ctx := t.Context()
	prompt := "Publish café <v2> & run tests?"
	fingerprint := workflowrpc.Fingerprint("ask", `["Publish café <v2> & run tests?",[]]`)
	st := model.WorkflowStep{WorkflowID: rn.id, Key: "ask", Kind: "ask", Seq: 1, Fingerprint: fingerprint}
	if err := rn.r.svc.StepAsk(ctx, rn.w.Generation, st, protocol.WorkflowQuestion{Prompt: prompt}); err != nil {
		t.Fatal(err)
	}
	if _, err := rn.r.svc.AnswerWorkflow(ctx, actor, rn.id, protocol.AnswerRequest{StepKey: st.Key, Text: "okay"}); err != nil {
		t.Fatal(err)
	}
	req := acp.CreateElicitationRequestFormSession{
		SessionID: "runner", Message: prompt,
		RequestedSchema: acp.ElicitationSchema{
			Type: acp.ElicitationSchemaTypeObject, Required: []string{"text"},
			Properties: map[string]acp.ElicitationPropertySchema{"text": acp.ElicitationPropertySchemaString{}},
		},
	}
	if err := req.Meta.Set(workflowrpc.StepKey, workflowrpc.Step{Key: st.Key, Seq: st.Seq}); err != nil {
		t.Fatal(err)
	}
	out := reverseCall(t, rn, acp.ClientMethodsElicitationCreate, req)
	form := out.(acp.CreateElicitationResponseAccept)
	if order, ok, err := form.Meta.Get[int64](workflowrpc.OrderKey); err != nil || !ok || order != 1 {
		t.Fatalf("form release = %d, %v", order, err)
	}
	form.Meta = nil
	raw, err := json.Marshal(form)
	if err != nil || string(raw) != `{"action":"accept","content":{"text":"okay"}}` {
		t.Fatalf("form response = %s, %v", raw, err)
	}
}

func TestReverseRecordedFailureKeepsOrder(t *testing.T) {
	rn, store, actor := reverseRun(t)
	ctx := t.Context()
	m, err := rn.r.svc.RegisterMachine(ctx, actor, "mac", strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}
	p := workflowrpc.DispatchRequest{SessionID: "runner", Bot: "missing", Prompt: "work", Step: workflowrpc.Step{Key: "unit", Seq: 1}}
	call, err := acprpc.Request(1, workflowrpc.Dispatch, p)
	if err != nil {
		t.Fatal(err)
	}
	check := func() {
		t.Helper()
		_, e := rn.reverse(ctx, call)
		var failed workflowrpc.Failure
		if e == nil || json.Unmarshal(e.Data.RawJSON(), &failed) != nil || failed.Order != 1 || !strings.Contains(e.Message, "missing") {
			t.Fatalf("failure = %+v, order %d", e, failed.Order)
		}
	}
	check()
	if _, err := rn.r.svc.CreateBot(ctx, actor, service.BotSpec{Machine: m.ID, Name: "missing", Runtime: protocol.KindClaude}); err != nil {
		t.Fatal(err)
	}
	rn.w, err = rn.r.svc.BeginExecution(ctx, rn.id, rn.w.Generation)
	if err != nil {
		t.Fatal(err)
	}
	check()
	if tasks, err := store.Read.ListWorkflowTasks(ctx, rn.id); err != nil || len(tasks) != 0 {
		t.Fatalf("tasks = %+v, %v", tasks, err)
	}
	res := reverseCall(t, rn, workflowrpc.Bots, workflowrpc.BotsRequest{SessionID: "runner", Step: workflowrpc.Step{Key: "workers", Seq: 2}}).(workflowrpc.BotsResult)
	if res.Order != 2 || len(res.Bots) != 1 {
		t.Fatalf("workers = %+v", res)
	}
}
