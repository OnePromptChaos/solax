package service_test

import (
	"context"
	"database/sql"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/internal/server/service"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/acprpc"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestACPTaskDraftAndPromptSurviveRestart(t *testing.T) {
	ctx := t.Context()
	e := newEnv(t)
	m := e.machine(t, "mac", 'a', botDef{Name: "coder", Runtime: protocol.KindClaude})
	p, err := e.svc.CreateProject(ctx, e.human, service.ProjectSpec{Name: "app", Machine: m.ID, Path: "/src"})
	is(t, err, nil)
	id, err := e.svc.NewACPSession(ctx, e.human, protocol.ACPSetup{Kind: "task", Bot: "coder", Project: p.Name})
	is(t, err, nil)
	e.restart(t)
	d, err := e.store.Read.GetACPDraft(ctx, e.owner.ID, id)
	if err != nil || d.ProjectID != p.ID || d.BotID == "" || id != protocol.PublicSessionID("task", d.Object) {
		t.Fatalf("draft = %+v, %v", d, err)
	}
	if all, err := e.svc.Tasks(ctx, e.human, 10); err != nil || len(all) > 0 {
		t.Fatalf("tasks before the first prompt = %+v, %v", all, err)
	}
	prompt := service.ACPPrompt{SessionID: id, Text: "run tests", IdempotencyKey: "first"}
	other := model.Actor{Kind: model.AuthorHuman, OwnerID: "another"}
	_, err = e.svc.PromptACP(ctx, other, prompt)
	is(t, err, errs.ErrNotFound)
	is(t, e.svc.DiscardACPDraft(ctx, other, id), nil)
	_, err = e.svc.UpdateProject(ctx, e.human, p.ID, service.ProjectPatch{Name: new("renamed")})
	is(t, err, nil)

	var wakes atomic.Int32
	e.withHooks(t, func(h *service.Hooks) { h.Wake = func() { wakes.Add(1) } })
	db, err := sql.Open("sqlite", e.path)
	is(t, err, nil)
	defer db.Close()
	_, err = db.ExecContext(ctx, "CREATE TRIGGER reject_prompt BEFORE INSERT ON acp_prompts BEGIN SELECT raise(ABORT, 'reject prompt'); END")
	is(t, err, nil)
	_, err = e.svc.PromptACP(ctx, e.human, prompt)
	is(t, err, errs.ErrConflict)
	_, err = e.store.Read.GetACPDraft(ctx, e.owner.ID, id)
	is(t, err, nil)
	_, err = e.store.Read.GetTask(ctx, d.Object)
	is(t, err, sql.ErrNoRows)
	if wakes.Load() != 0 {
		t.Fatal("a rolled-back prompt woke the delivery loop")
	}
	_, err = db.ExecContext(ctx, "DROP TRIGGER reject_prompt")
	is(t, err, nil)

	type result struct {
		id  string
		err error
	}
	replies := make(chan result, 6)
	for range cap(replies) {
		go func() {
			msg, err := e.svc.PromptACP(ctx, e.human, prompt)
			replies <- result{msg, err}
		}()
	}
	var msg string
	for range cap(replies) {
		got := <-replies
		if got.err != nil || got.id == "" || msg != "" && msg != got.id {
			t.Errorf("prompt reply = %+v, first ID = %q", got, msg)
		}
		msg = got.id
	}
	e.restart(t)
	_, err = e.store.Read.GetACPDraft(ctx, e.owner.ID, id)
	is(t, err, sql.ErrNoRows)
	j, err := e.store.Read.GetTask(ctx, d.Object)
	if err != nil || j.ProjectID != p.ID || string(j.BotID) != d.BotID || j.Prompt != prompt.Text {
		t.Fatalf("task = %+v, %v", j, err)
	}
	retry, err := e.svc.PromptACP(ctx, e.human, prompt)
	if err != nil || retry != msg || wakes.Load() != 1 {
		t.Fatalf("retry = %q, %v, wakes = %d", retry, err, wakes.Load())
	}
	prompt.Text = "also write a test"
	_, err = e.svc.PromptACP(ctx, e.human, prompt)
	is(t, err, errs.ErrConflict)
	prompt.IdempotencyKey = "second"
	follow, err := e.svc.PromptACP(ctx, e.human, prompt)
	is(t, err, nil)
	inputs, err := e.store.Read.ListPendingInputs(ctx, j.SessionID)
	if err != nil || len(inputs) != 2 || inputs[0].ID != msg || inputs[1].ID != follow || inputs[1].Text != prompt.Text || wakes.Load() != 2 {
		t.Fatalf("inputs = %+v, %v, wakes = %d", inputs, err, wakes.Load())
	}
}

func TestACPWorkflowChecksBeforeCommitAndRunsOnce(t *testing.T) {
	ctx := t.Context()
	e := newEnv(t)
	save := func(source string) {
		t.Helper()
		is(t, e.store.Write.SaveSavedWorkflow(ctx, model.SaveSavedWorkflowParams{
			OwnerID: e.owner.ID, Name: "build", Source: source, CreatedAt: e.clock.now(), UpdatedAt: e.clock.now(),
		}), nil)
	}
	save("first script")
	id, err := e.svc.NewACPSession(ctx, e.human, protocol.ACPSetup{Kind: "workflow", WorkflowName: "build"})
	is(t, err, nil)
	save("edited script")
	d, err := e.store.Read.GetACPDraft(ctx, e.owner.ID, id)
	is(t, err, nil)
	p := service.ACPPrompt{SessionID: id, Text: "start build", IdempotencyKey: "start", Args: json.RawMessage(`{"branch":"main","id":9007199254740993}`)}
	_, err = e.svc.PromptACP(ctx, e.human, p)
	is(t, err, errs.ErrUnavailable)
	_, err = e.store.Read.GetACPDraft(ctx, e.owner.ID, id)
	is(t, err, nil)
	_, err = e.store.Read.GetWorkflow(ctx, d.Object)
	is(t, err, sql.ErrNoRows)
	var checks, runs int
	e.withHooks(t, func(h *service.Hooks) {
		h.CheckWorkflow = func(ctx context.Context, source string) (protocol.WorkflowMeta, error) {
			checks++
			if source != "first script" {
				t.Errorf("script = %q", source)
			}
			ctx, cancel := context.WithTimeout(ctx, time.Second)
			defer cancel()
			is(t, e.store.Write.DeleteACPDraft(ctx, e.owner.ID, "unused"), nil)
			return protocol.WorkflowMeta{Name: "build"}, nil
		}
		h.RunWorkflow = func(run string) {
			runs++
			session := protocol.PublicSessionID("workflow", run)
			_, err := e.store.Read.GetACPDraft(ctx, e.owner.ID, session)
			is(t, err, sql.ErrNoRows)
			_, err = e.store.Read.GetACPPrompt(ctx, e.owner.ID, session, "start")
			is(t, err, nil)
		}
	})
	msg, err := e.svc.PromptACP(ctx, e.human, p)
	is(t, err, nil)
	reordered := p
	reordered.Args = json.RawMessage(`{"id":9007199254740993,"branch":"main"}`)
	retry, err := e.svc.PromptACP(ctx, e.human, reordered)
	if err != nil || msg == "" || msg != retry || runs != 1 || checks != 1 {
		t.Fatalf("IDs = %q %q, error = %v, runs = %d, checks = %d", msg, retry, err, runs, checks)
	}
	w, err := e.store.Read.GetWorkflow(ctx, d.Object)
	if err != nil || w.ArgsJSON != string(p.Args) || w.Source != d.Source || w.Name != "build" {
		t.Fatalf("run = %+v, %v", w, err)
	}
	p.Args = json.RawMessage(`{"id":9007199254740992,"branch":"main"}`)
	_, err = e.svc.PromptACP(ctx, e.human, p)
	is(t, err, errs.ErrConflict)
	p.Args = nil
	p.IdempotencyKey = "another"
	_, err = e.svc.PromptACP(ctx, e.human, p)
	is(t, err, errs.ErrConflict)
	p.SessionID, err = e.svc.NewACPSession(ctx, e.human, protocol.ACPSetup{Kind: "workflow", Resume: w.ID})
	is(t, err, nil)
	p.IdempotencyKey = "start"
	_, err = e.svc.PromptACP(ctx, e.human, p)
	is(t, err, nil)
	s, err := e.store.Read.GetPublicSession(ctx, e.owner.ID, p.SessionID)
	is(t, err, nil)
	resumed, err := e.store.Read.GetWorkflow(ctx, s.ObjectID)
	if err != nil || resumed.ResumeFrom != w.ID || resumed.ArgsJSON != w.ArgsJSON || runs != 2 {
		t.Fatalf("resumed = %+v, %v, runs = %d", resumed, err, runs)
	}
}

func TestACPChildPromptUsesOnlyItsParent(t *testing.T) {
	ctx := t.Context()
	e := newEnv(t)
	e.machine(t, "mac", 'a',
		botDef{Name: "coder", Runtime: protocol.KindClaude},
		botDef{Name: "router", Runtime: protocol.KindClaude})
	newRoot := func() model.PublicSession {
		t.Helper()
		j, err := e.dispatchTask(ctx, e.human, "router", "", "start")
		is(t, err, nil)
		s, err := e.store.Read.GetPublicSession(ctx, e.owner.ID, protocol.PublicSessionID("task", j.ID))
		is(t, err, nil)
		return s
	}
	other, parent := newRoot(), newRoot()
	delegate := model.Actor{Kind: model.AuthorDelegate, OwnerID: e.owner.ID, SessionID: parent.RuntimeID, TaskID: parent.ObjectID, ID: botIDs(t, e)["router"]}
	stale := delegate
	stale.SessionID = "old"
	_, err := e.dispatchTask(ctx, stale, "coder", "", "wrong parent")
	is(t, err, errs.ErrNotFound)
	j, err := e.dispatchTask(ctx, delegate, "coder", "", "fix auth")
	is(t, err, nil)
	child := protocol.PublicSessionID("task", j.ID)
	p := service.ACPPrompt{SessionID: child, Text: "add tests", IdempotencyKey: "test"}
	p.Blocks = []acp.ContentBlock{acp.ContentBlockText{Text: p.Text}}
	_, err = e.svc.PromptACP(ctx, e.human, p)
	is(t, err, errs.ErrForbidden)
	p.SessionID, p.TargetID = other.ID, child
	_, err = e.svc.PromptACP(ctx, e.human, p)
	is(t, err, errs.ErrForbidden)
	p.SessionID = parent.ID
	_, err = e.svc.PromptACP(ctx, delegate, p)
	is(t, err, errs.ErrForbidden)
	msg, err := e.svc.PromptACP(ctx, e.human, p)
	is(t, err, nil)
	retry, err := e.svc.PromptACP(ctx, e.human, p)
	if err != nil || retry != msg {
		t.Fatalf("retry = %q, %v, want %q", retry, err, msg)
	}
	changed := p
	changed.Blocks = []acp.ContentBlock{acp.ContentBlockText{Text: "add "}, acp.ContentBlockText{Text: "tests"}}
	_, err = e.svc.PromptACP(ctx, e.human, changed)
	is(t, err, errs.ErrConflict)
	p.TargetID = ""
	_, err = e.svc.PromptACP(ctx, e.human, p)
	is(t, err, errs.ErrConflict)
	input, err := e.store.Read.GetInput(ctx, msg)
	if err != nil || input.SessionID != j.SessionID || input.Text != p.Text || input.Author != model.AuthorHuman {
		t.Fatalf("worker input = %+v, %v", input, err)
	}
	pending, err := e.store.Read.ListPendingInputs(ctx, parent.RuntimeID)
	if err != nil || len(pending) != 2 || !pending[1].System || !strings.Contains(pending[1].Text, j.ID) {
		t.Fatalf("Parent input = %+v, %v", pending, err)
	}
	if worker, err := e.store.Read.ListPendingInputs(ctx, j.SessionID); err != nil || len(worker) != 2 || worker[0].Text != j.Prompt || worker[1].Text != p.Text {
		t.Fatalf("worker inputs = %+v, %v", worker, err)
	}
	wrong := delegate
	wrong.SessionID = other.RuntimeID
	_, err = e.promptTask(ctx, wrong, j.ID, "bypass", protocol.ModeSteer)
	is(t, err, errs.ErrForbidden)
	_, err = e.promptTask(ctx, delegate, j.ID, "parent reply", protocol.ModeFollowUp)
	is(t, err, nil)
}

func TestACPDraftBoundToParentSession(t *testing.T) {
	ctx := t.Context()
	e := newEnv(t)
	e.machine(t, "mac", 'a', botDef{Name: "coder", Runtime: protocol.KindClaude}, botDef{Name: "router", Runtime: protocol.KindClaude})
	parent := func() model.Actor {
		root, err := e.dispatchTask(ctx, e.human, "router", "", "start")
		is(t, err, nil)
		return model.Actor{Kind: model.AuthorDelegate, OwnerID: e.owner.ID, SessionID: root.SessionID, TaskID: root.ID, ID: string(root.BotID)}
	}
	a, b := parent(), parent()
	id, err := e.svc.NewACPSession(ctx, a, protocol.ACPSetup{Kind: "task", Bot: "coder"})
	is(t, err, nil)
	p := service.ACPPrompt{SessionID: id, Text: "work", IdempotencyKey: "one"}
	for _, other := range []model.Actor{b, e.human} {
		is(t, e.svc.DiscardACPDraft(ctx, other, id), errs.ErrForbidden)
		_, err := e.svc.PromptACP(ctx, other, p)
		is(t, err, errs.ErrForbidden)
	}
	receipt, err := e.svc.PromptACP(ctx, a, p)
	is(t, err, nil)
	retry, err := e.svc.PromptACP(ctx, a, p)
	if err != nil || receipt != retry {
		t.Fatalf("retry = %q, %v", retry, err)
	}
}

func TestACPCloseRetiresInputsAndPreservesHistory(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	m := e.machine(t, "mac", 'a',
		botDef{Name: "coder", Runtime: protocol.KindClaude},
		botDef{Name: "router", Runtime: protocol.KindClaude})
	live := func(id string) {
		t.Helper()
		s, err := e.store.Read.GetSession(ctx, id)
		is(t, err, nil)
		s.Live, s.State = true, protocol.SessionBusy
		is(t, e.store.Write.SaveSession(ctx, model.SaveSessionParams(s)), nil)
	}
	var mu sync.Mutex
	closed := map[string]int{}
	e.connect(t, m, protocol.MachineInfo{}, func(_ context.Context, msg acprpc.Message, _ func(acp.UpdateSessionNotification) error) (any, *acprpc.Error) {
		if msg.Method == acp.AgentMethodsSessionClose {
			var req acp.CloseSessionRequest
			if err := jsonv2.Unmarshal(msg.Params, &req); err != nil {
				return nil, &acprpc.Error{Code: acp.ErrorCodeInvalidParams, Message: err.Error()}
			}
			id := string(req.SessionID)
			mu.Lock()
			closed[id]++
			mu.Unlock()
			pending, err := e.store.Read.ListPendingInputs(ctx, id)
			if err != nil || len(pending) != 0 {
				t.Errorf("pending after close = %+v, %v", pending, err)
			}
			return acp.CloseSessionResponse{}, nil
		}
		return nil, &acprpc.Error{Code: acp.ErrorCodeMethodNotFound, Message: "Unknown method"}
	})
	for _, state := range []model.TaskState{model.TaskDone, model.TaskFailed, model.TaskCancelled, model.TaskQueued, model.TaskRunning} {
		j, err := e.dispatchTask(ctx, e.human, "coder", "", "work")
		is(t, err, nil)
		live(j.SessionID)
		j.State = state
		is(t, e.store.Write.SaveTask(ctx, model.SaveTaskParams(j)), nil)
		id := protocol.PublicSessionID("task", j.ID)
		is(t, e.svc.CloseACPRuntime(ctx, e.human, id), nil)
		is(t, e.svc.CloseACPRuntime(ctx, e.human, id), nil)
		want := state
		if !state.Terminal() {
			want = model.TaskCancelled
		}
		got, err := e.store.Read.GetTask(ctx, j.ID)
		mu.Lock()
		n := closed[j.SessionID]
		mu.Unlock()
		if err != nil || got.State != want || n != 1 {
			t.Fatalf("state before close = %s, task = %+v, %v, closes = %d", state, got, err, n)
		}
	}
}

func TestACPSessionConfigSeqInvalidationAndLiveHook(t *testing.T) {
	ctx := t.Context()
	e := newEnv(t)
	m := e.machine(t, "mac", 'a',
		botDef{Name: "solax", Runtime: protocol.KindPi},
		botDef{Name: "coder", Runtime: protocol.KindCodex},
	)
	root, err := e.dispatchTask(ctx, e.human, "solax", "", "configure")
	is(t, err, nil)
	pubID := protocol.PublicSessionID("task", root.ID)

	ev := protocol.NewEvent("", protocol.ConfigOptionUpdate("zai/glm-5.4", "max"))
	ev.SessionID, ev.Seq = acp.SessionID(root.SessionID), 2
	is(t, e.svc.SessionEvent(ctx, m.ID, ev), nil)

	_, err = e.svc.SetACPSessionConfig(ctx, e.human, pubID, "model", "opus")
	is(t, err, nil)
	opts, err := e.svc.SetACPSessionConfig(ctx, e.human, pubID, "model", "")
	is(t, err, nil)
	if mv, mMeta, _, ok := protocol.ConfigOptionOf(opts, acp.SessionConfigOptionCategoryModel); !ok || mv != "" || mMeta.Override {
		t.Fatalf("after model reset: model=%q meta=%+v ok=%v", mv, mMeta, ok)
	}
	if ef, eMeta, _, ok := protocol.ConfigOptionOf(opts, acp.SessionConfigOptionCategoryThoughtLevel); !ok || ef != "max" || eMeta.Override {
		t.Fatalf("after model reset: effort=%q meta=%+v ok=%v (want preserved runtime effort max)", ef, eMeta, ok)
	}

	ev2 := protocol.NewEvent("", protocol.ConfigOptionUpdate("zai/glm-5.4", "max"))
	ev2.SessionID, ev2.Seq = acp.SessionID(root.SessionID), 3
	is(t, e.svc.SessionEvent(ctx, m.ID, ev2), nil)
	opts, ok, err := e.svc.ACPSessionConfig(ctx, e.human, pubID)
	is(t, err, nil)
	if !ok {
		t.Fatal("ACPSessionConfig ok = false")
	}
	if mv, _, _, _ := protocol.ConfigOptionOf(opts, acp.SessionConfigOptionCategoryModel); mv != "zai/glm-5.4" {
		t.Fatalf("after fresh runtime event: model=%q, want zai/glm-5.4", mv)
	}

	var mu sync.Mutex
	var gotKey, gotVal string
	var setConfigFn func(req acp.SetSessionConfigOptionRequestID) (acp.SetSessionConfigOptionResponse, *acprpc.Error)
	e.connect(t, m, protocol.MachineInfo{}, func(_ context.Context, msg acprpc.Message, _ func(acp.UpdateSessionNotification) error) (any, *acprpc.Error) {
		switch msg.Method {
		case acp.AgentMethodsSessionClose:
			return acp.CloseSessionResponse{}, nil
		case acp.AgentMethodsSessionSetConfigOption:
			var req acp.SetSessionConfigOptionRequestID
			if err := jsonv2.Unmarshal(msg.Params, &req); err != nil {
				return nil, &acprpc.Error{Code: acp.ErrorCodeInvalidParams, Message: err.Error()}
			}
			mu.Lock()
			gotKey, gotVal = string(req.ConfigID), string(req.Value)
			fn := setConfigFn
			mu.Unlock()
			return fn(req)
		default:
			return nil, &acprpc.Error{Code: acp.ErrorCodeMethodNotFound, Message: "Unknown method"}
		}
	})

	ses, err := e.store.Read.GetSession(ctx, root.SessionID)
	is(t, err, nil)
	ses.Live = true
	is(t, e.store.Write.SaveSession(ctx, model.SaveSessionParams(ses)), nil)

	mu.Lock()
	setConfigFn = func(acp.SetSessionConfigOptionRequestID) (acp.SetSessionConfigOptionResponse, *acprpc.Error) {
		return acp.SetSessionConfigOptionResponse{}, &acprpc.Error{Code: acp.ErrorCodeInvalidParams, Message: "bad model"}
	}
	mu.Unlock()
	_, err = e.svc.SetACPSessionConfig(ctx, e.human, pubID, "model", "bad/model")
	is(t, err, errs.ErrInvalid)
	if gotKey != "model" || gotVal != "bad/model" {
		t.Fatalf("daemon hook got (%q, %q)", gotKey, gotVal)
	}
	ses, err = e.store.Read.GetSession(ctx, root.SessionID)
	is(t, err, nil)
	if ses.Model != "" {
		t.Fatalf("invalid daemon change still wrote ses.Model = %q", ses.Model)
	}

	mu.Lock()
	setConfigFn = func(acp.SetSessionConfigOptionRequestID) (acp.SetSessionConfigOptionResponse, *acprpc.Error) {
		return acp.SetSessionConfigOptionResponse{}, &acprpc.Error{Code: acp.ErrorCodeMethodNotFound, Message: "unsupported"}
	}
	mu.Unlock()
	opts, err = e.svc.SetACPSessionConfig(ctx, e.human, pubID, "effort", "high")
	is(t, err, nil)
	if gotKey != "effort" || gotVal != "high" {
		t.Fatalf("daemon hook got (%q, %q)", gotKey, gotVal)
	}
	if ef, eMeta, _, _ := protocol.ConfigOptionOf(opts, acp.SessionConfigOptionCategoryThoughtLevel); ef != "high" || !eMeta.Override {
		t.Fatalf("unsupported live fallback: effort=%q meta=%+v", ef, eMeta)
	}

	ses, err = e.store.Read.GetSession(ctx, root.SessionID)
	is(t, err, nil)
	ses.Live = true
	is(t, e.store.Write.SaveSession(ctx, model.SaveSessionParams(ses)), nil)
	mu.Lock()
	setConfigFn = func(acp.SetSessionConfigOptionRequestID) (acp.SetSessionConfigOptionResponse, *acprpc.Error) {
		late := protocol.NewEvent("", protocol.ConfigOptionUpdate("previous-model", "high"))
		late.SessionID, late.Seq = acp.SessionID(root.SessionID), 4
		if err := e.svc.SessionEvent(ctx, m.ID, late); err != nil {
			return acp.SetSessionConfigOptionResponse{}, &acprpc.Error{Code: acp.ErrorCodeInternalError, Message: err.Error()}
		}
		return acp.SetSessionConfigOptionResponse{}, nil
	}
	mu.Unlock()
	opts, err = e.svc.SetACPSessionConfig(ctx, e.human, pubID, "model", "")
	is(t, err, nil)
	if mv, _, _, _ := protocol.ConfigOptionOf(opts, acp.SessionConfigOptionCategoryModel); mv != "" {
		t.Fatalf("an update during reset restored the previous model %q", mv)
	}

	j, err := e.dispatchTask(ctx, e.human, "coder", "", "work")
	is(t, err, nil)
	j.State = model.TaskCancelled
	is(t, e.store.Write.SaveTask(ctx, model.SaveTaskParams(j)), nil)
	_, err = e.svc.SetACPSessionConfig(ctx, e.human, protocol.PublicSessionID("task", j.ID), "model", "gpt-5.4")
	is(t, err, errs.ErrConflict)
}

func TestACPSetupInitialModelAndEffort(t *testing.T) {
	ctx := t.Context()
	e := newEnv(t)
	m := e.machine(t, "mac", 'a', botDef{Name: "coder", Runtime: protocol.KindAgy})
	p, err := e.svc.CreateProject(ctx, e.human, service.ProjectSpec{Name: "app", Machine: m.ID, Path: "/src"})
	is(t, err, nil)

	_, err = e.svc.NewACPSession(ctx, e.human, protocol.ACPSetup{
		Kind: "workflow", Source: "export async function run() {}", Model: "gemini-4-neon",
	})
	is(t, err, errs.ErrInvalid)

	id, err := e.svc.NewACPSession(ctx, e.human, protocol.ACPSetup{
		Kind: "task", Runtime: protocol.KindAgy, Project: p.ID,
		Model: " gemini-4-neon ", Effort: " xhigh ",
	})
	is(t, err, nil)

	opts, ok, err := e.svc.ACPSessionConfig(ctx, e.human, id)
	is(t, err, nil)
	if !ok {
		t.Fatal("ACPSessionConfig ok = false")
	}
	if mv, mMeta, _, _ := protocol.ConfigOptionOf(opts, acp.SessionConfigOptionCategoryModel); mv != "gemini-4-neon" || !mMeta.Override {
		t.Fatalf("draft model = %q meta=%+v, want override gemini-4-neon", mv, mMeta)
	}
	if ev, eMeta, _, _ := protocol.ConfigOptionOf(opts, acp.SessionConfigOptionCategoryThoughtLevel); ev != "xhigh" || !eMeta.Override {
		t.Fatalf("draft effort = %q meta=%+v, want override xhigh", ev, eMeta)
	}

	_, err = e.svc.PromptACP(ctx, e.human, service.ACPPrompt{SessionID: id, Text: "start"})
	is(t, err, nil)
	pub, err := e.store.Read.GetPublicSession(ctx, e.owner.ID, id)
	is(t, err, nil)
	ses, err := e.store.Read.GetSession(ctx, pub.RuntimeID)
	is(t, err, nil)
	if ses.Model != "gemini-4-neon" || ses.Effort != "xhigh" {
		t.Fatalf("session overrides = (%q, %q), want (gemini-4-neon, xhigh)", ses.Model, ses.Effort)
	}
}
