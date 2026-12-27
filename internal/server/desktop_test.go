package server_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/austiecodes/solax/internal/agent"
	"github.com/austiecodes/solax/internal/agent/agenttest"
	"github.com/austiecodes/solax/internal/auth"
	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/internal/server/service"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/acprpc"
	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/protocol"
)

func desktopClient(t *testing.T, r *rig, h client.ACPHandlers) *client.ACP {
	t.Helper()
	update := h.Update
	h.Update = func(e protocol.Event) {
		data, err := json.Marshal(e)
		if err == nil {
			err = acp.Validate[acp.UpdateSessionNotification](data)
		}
		if err != nil {
			t.Errorf("invalid %s update: %v", e.Update.Tag(), err)
		}
		if update != nil {
			update(e)
		}
	}
	a, err := r.client.DialACP(t.Context(), h)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Close() })
	return a
}

func newDesktopSession(t *testing.T, c *client.ACP, setup protocol.ACPSetup) acp.SessionID {
	t.Helper()
	req := acp.NewSessionRequest{Cwd: "/"}
	if err := req.Meta.Set(protocol.ACPSetupKey, setup); err != nil {
		t.Fatal(err)
	}
	out, err := c.New(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	obj, ok, err := out.Meta.Get[protocol.ACPObject](protocol.ACPObjectKey)
	if err != nil || !ok || obj.Kind != setup.Kind || obj.RootID != string(out.SessionID) {
		t.Fatalf("object = %+v, %v", obj, err)
	}
	return out.SessionID
}

func desktopPrompt(id acp.SessionID, text string, key acp.IdempotencyKey) acp.PromptRequest {
	return acp.PromptRequest{SessionID: id, Prompt: []acp.ContentBlock{acp.ContentBlockText{Text: text}}, IdempotencyKey: &key}
}

type desktopLog struct {
	mu     sync.Mutex
	events []protocol.Event
}

func (l *desktopLog) add(e protocol.Event) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.events = append(l.events, e)
}

func (l *desktopLog) snapshot() []protocol.Event {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.events)
}

func TestDesktopNegotiation(t *testing.T) {
	r := newRig(t, func(*rig, agent.SessionSpec, string) string { return "ok" })
	header := http.Header{"Authorization": {"Bearer " + r.client.Token}}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ws, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(r.url, "http")+protocol.ACPPath, &websocket.DialOptions{HTTPHeader: header})
	if err != nil {
		t.Fatal(err)
	}
	defer ws.CloseNow()
	send := func(message string) acprpc.Message {
		t.Helper()
		if err := ws.Write(ctx, websocket.MessageText, []byte(message)); err != nil {
			t.Fatal(err)
		}
		kind, data, err := ws.Read(ctx)
		if err != nil || kind != websocket.MessageText {
			t.Fatalf("frame type %d, %v", kind, err)
		}
		m, bad := acprpc.Decode(data)
		if bad != nil {
			t.Fatal(bad)
		}
		return m
	}
	if m := send(`{"jsonrpc":"2.0","id":1,"method":"session/list"}`); m.Err == nil || m.Err.Code != acp.ErrorCodeInvalidRequest {
		t.Fatalf("list before initialize = %s", m.Result)
	}
	if m := send(`{"jsonrpc":"2.0","id":2,"method":"initialize","params":{"protocolVersion":1,"info":{"name":"test","version":"dev"}}}`); m.Err == nil || m.Err.Code != acp.ErrorCodeValue32022 {
		t.Fatalf("bad version = %+v", m)
	}
	const init = `{"jsonrpc":"2.0","id":3,
	"method":"initialize","params":{"protocolVersion":2,"info":{"name":"test","version":"dev"}}}`
	if m := send(init); m.Err != nil || acp.Validate[acp.InitializeResponse](m.Result) != nil {
		t.Fatalf("initialize = %+v", m)
	}
	if m := send(init); m.Err == nil || m.Err.Code != acp.ErrorCodeInvalidRequest {
		t.Fatal("duplicate initialize accepted")
	}
	if m := send(`{"jsonrpc":"2.0","id":"missing","method":"session/status","params":{"sessionId":"task/missing"}}`); m.Err == nil || m.Err.Code != acp.ErrorCodeResourceNotFound {
		t.Fatalf("missing session = %+v", m)
	}
	if m := send(`{"jsonrpc":"2.0","id":"unknown","method":"_solax/dispatch","params":{}}`); m.Err == nil || m.Err.Code != acp.ErrorCodeMethodNotFound {
		t.Fatal("accepted private runner method")
	}
	if err := ws.Write(ctx, websocket.MessageBinary, []byte(init)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ws.Read(ctx); err == nil {
		t.Fatal("accepted a binary frame")
	}
}

func TestDesktopTaskReconnect(t *testing.T) {
	ctx := t.Context()
	r := newRig(t, func(_ *rig, _ agent.SessionSpec, text string) string { return "echo: " + text })
	r.addBot(t, "coder")
	bad, _ := auth.NewToken(auth.PrefixMachine)
	if _, err := r.client.RegisterMachine(ctx, protocol.MachineEnrollment{Name: "other", TokenHash: auth.Hash(bad)}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.New(r.url, bad).DialACP(ctx, client.ACPHandlers{}); err == nil {
		t.Fatal("machine token accepted")
	}
	first := desktopClient(t, r, client.ACPHandlers{})
	if first.Agent.Capabilities.Session.Status == nil || first.Agent.Capabilities.Session.Title != nil {
		t.Fatalf("unexpected capabilities: %+v", first.Agent)
	}
	req := acp.NewSessionRequest{Cwd: "/"}
	_ = req.Meta.Set(protocol.ACPSetupKey, map[string]string{"kind": "task", "bot": "coder", "ownerId": "other"})
	if _, err := first.New(ctx, req); err == nil {
		t.Fatal("accepted owner override")
	}
	id := newDesktopSession(t, first, protocol.ACPSetup{Kind: "task", Bot: "coder"})
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	var log desktopLog
	c := desktopClient(t, r, client.ACPHandlers{Update: log.add})
	if s, err := c.Status(ctx, id); err != nil || s.Status != acp.SessionStatusSaved {
		t.Fatalf("draft status = %+v, %v", s, err)
	}
	replay := acp.ResumeSessionRequest{SessionID: id, Cwd: "/", ReplayFrom: acp.ReplayFromStart{}}
	if _, err := c.Resume(ctx, replay); err != nil {
		t.Fatal(err)
	}
	if list, err := c.List(ctx, acp.ListSessionsRequest{}); err != nil || len(list.Sessions) != 0 {
		t.Fatalf("draft listed: %v, %v", list, err)
	}
	for _, key := range []acp.IdempotencyKey{"", acp.IdempotencyKey(strings.Repeat("x", 256))} {
		if _, err := c.Prompt(ctx, desktopPrompt(id, "test", key)); err == nil {
			t.Fatalf("accepted bad key length %d", len(key))
		}
	}
	in := desktopPrompt(id, "test", "dispatch-1")
	p, err := c.Prompt(ctx, in)
	if err != nil || p.MessageID == "" {
		t.Fatalf("prompt = %v, %v", p, err)
	}
	accepted, ok, err := p.Meta.Get[protocol.ACPResult](protocol.ACPResultKey)
	if err != nil || !ok || accepted.Task == nil {
		t.Fatalf("task = %+v, %v", accepted, err)
	}
	waitFor(t, "task completion", func() bool {
		task, err := r.client.Task(ctx, accepted.Task.ID)
		return err == nil && task.State == protocol.TaskDone
	})
	waitFor(t, "live prompt echo", func() bool {
		for _, e := range log.snapshot() {
			if u, ok := e.Update.(acp.SessionUpdateUserMessage); ok && u.MessageID == p.MessageID {
				return true
			}
		}
		return false
	})
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	var resumed desktopLog
	c = desktopClient(t, r, client.ACPHandlers{Update: resumed.add})
	if _, err := c.Resume(ctx, replay); err != nil {
		t.Fatal(err)
	}
	var marker, echo bool
	var seq uint64
	for _, e := range resumed.snapshot() {
		if e.SessionID != id {
			t.Fatalf("unexpected session: %s", e.SessionID)
		}
		if e.Seq != 0 {
			if marker || e.Seq <= seq {
				t.Fatalf("unexpected replay sequence: %+v", e)
			}
			seq = e.Seq
		}
		switch u := e.Update.(type) {
		case acp.SessionUpdateStateUpdate, acp.SessionUpdateNotice, acp.SessionUpdateConfigOptionUpdate, acp.SessionUpdateAvailableCommandsUpdate:
			if !marker {
				t.Fatalf("replayed historical %s", e.Update.Tag())
			}
		case acp.SessionUpdateUserMessage:
			echo = echo || u.MessageID == p.MessageID
		case acp.SessionUpdateReplayComplete:
			if marker {
				t.Fatal("duplicate replay marker")
			}
			marker = true
		}
	}
	if !echo || !marker || seq == 0 {
		t.Fatalf("echo=%v marker=%v high=%d", echo, marker, seq)
	}
	got, err := c.Prompt(ctx, in)
	if err != nil || got.MessageID != p.MessageID {
		t.Fatalf("retry = %v, %v", got, err)
	}
	if _, err := c.Prompt(ctx, desktopPrompt(id, "changed", "dispatch-1")); err == nil {
		t.Fatal("accepted conflicting retry")
	}
	if tasks, err := r.client.Tasks(ctx, 10); err != nil || len(tasks) != 1 {
		t.Fatalf("tasks = %v, %v", tasks, err)
	}
	if err := c.CloseSession(ctx, id); err != nil {
		t.Fatal(err)
	}
	if task, err := r.client.Task(ctx, accepted.Task.ID); err != nil || task.State != protocol.TaskDone {
		t.Fatalf("closed task = %+v, %v", task, err)
	}
	if s, err := c.Status(ctx, id); err != nil || s.Status != acp.SessionStatusSaved {
		t.Fatalf("closed status = %+v, %v", s, err)
	}
}

func TestDesktopProjectChildren(t *testing.T) {
	ctx := t.Context()
	token := make(chan string, 1)
	r := newRig(t, func(r *rig, spec agent.SessionSpec, text string) string {
		if userText(text) == "delegate" {
			token <- spec.Env["SOLAX_TOKEN"]
			me := client.New(r.url, spec.Env["SOLAX_TOKEN"])
			if _, err := me.Dispatch(ctx, protocol.DispatchRequest{Bot: "coder", Prompt: "write tests"}); err != nil {
				return err.Error()
			}
		}
		return "ok"
	})
	r.addBot(t, "router")
	r.addBot(t, "coder")
	var log desktopLog
	c := desktopClient(t, r, client.ACPHandlers{Update: log.add, Push: func(p protocol.Push) {
		if p.Event == service.RuntimeUpdate || p.Event == "super.message" || p.Event == "session.event" {
			t.Errorf("duplicate transcript push: %s", p.Event)
		}
	}})
	id := newDesktopSession(t, c, protocol.ACPSetup{Kind: "task", Bot: "router"})
	if _, err := c.Prompt(ctx, desktopPrompt(id, "delegate", "first")); err != nil {
		t.Fatal(err)
	}
	var child acp.SessionID
	waitFor(t, "registered child with transcript", func() bool {
		for _, e := range log.snapshot() {
			if a, ok := e.Update.(acp.SessionUpdateSubagentUpdate); ok && e.SessionID == id {
				child = a.SessionID
			}
			if e.SessionID != id && child != e.SessionID {
				t.Fatalf("event before child announcement: %+v", e)
			}
			if child != "" && e.SessionID == child && e.Seq > 0 {
				return true
			}
		}
		return false
	})
	delegate := client.New(r.url, <-token)
	if _, err := delegate.DialACP(ctx, client.ACPHandlers{Watch: true}); err == nil {
		t.Fatal("delegate token subscribed to owner-wide watch")
	}
	scoped, err := delegate.DialACP(ctx, client.ACPHandlers{})
	if err != nil {
		t.Fatal(err)
	}
	defer scoped.Close()
	if _, err := scoped.Resume(ctx, acp.ResumeSessionRequest{SessionID: id, Cwd: "/"}); err == nil {
		t.Fatal("delegate token opened the parent session")
	}
	if list, err := scoped.List(ctx, acp.ListSessionsRequest{}); err != nil || len(list.Sessions) != 1 || list.Sessions[0].SessionID != child {
		t.Fatalf("delegate session list = %+v, %v", list, err)
	}
	if _, err := scoped.New(ctx, acp.NewSessionRequest{Cwd: "/"}); err == nil {
		t.Fatal("delegate token created a session without a target")
	}
	if _, err := scoped.Resume(ctx, acp.ResumeSessionRequest{SessionID: child, Cwd: "/"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Prompt(ctx, desktopPrompt(child, "direct", "bad")); err == nil {
		t.Fatal("accepted direct child prompt")
	}
	if _, err := c.Resume(ctx, acp.ResumeSessionRequest{SessionID: child, Cwd: "/"}); err == nil {
		t.Fatal("resumed child directly")
	}
	if err := c.CloseSession(ctx, child); err == nil {
		t.Fatal("closed child directly")
	}
	list, err := c.List(ctx, acp.ListSessionsRequest{})
	if err != nil || len(list.Sessions) != 1 || list.Sessions[0].SessionID != id {
		t.Fatalf("roots = %+v, %v", list, err)
	}
	via := desktopPrompt(id, "please continue", "via")
	_ = via.Meta.Set(protocol.ACPTargetKey, protocol.ACPTarget{SessionID: string(child)})
	if _, err := c.Prompt(ctx, via); err != nil {
		t.Fatal(err)
	}
	var history desktopLog
	other := desktopClient(t, r, client.ACPHandlers{Update: history.add})
	if _, err := other.Resume(ctx, acp.ResumeSessionRequest{SessionID: id, Cwd: "/", ReplayFrom: acp.ReplayFromStart{}}); err != nil {
		t.Fatal(err)
	}
	markers := map[acp.SessionID]int{}
	var before, after bool
	for _, e := range history.snapshot() {
		switch u := e.Update.(type) {
		case acp.SessionUpdateSubagentUpdate:
			if u.SessionID == child {
				if markers[child] == 0 {
					if !u.Capabilities.IsZero() || !u.State.IsZero() {
						t.Fatal("replayed historical authority")
					}
					before = true
				} else if caps, ok := u.Capabilities.Get(); ok && caps.Cancel != nil {
					after = true
				}
			}
		case acp.SessionUpdateReplayComplete:
			markers[e.SessionID]++
		}
	}
	if !before || !after || markers[id] != 1 || markers[child] != 1 {
		t.Fatalf("markers=%v before=%v after=%v", markers, before, after)
	}
}

type desktopForm struct {
	ctx    context.Context
	req    acp.CreateElicitationRequestFormSession
	answer chan string
}

func desktopForms(t *testing.T, r *rig) (*client.ACP, chan desktopForm, chan protocol.ACPAnswerResult) {
	forms := make(chan desktopForm, 10)
	acks := make(chan protocol.ACPAnswerResult, 10)
	c := desktopClient(t, r, client.ACPHandlers{
		Form: func(ctx context.Context, req acp.CreateElicitationRequestFormSession) (acp.CreateElicitationResponse, error) {
			f := desktopForm{ctx, req, make(chan string, 1)}
			forms <- f
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case v := <-f.answer:
				value, err := acp.NewElicitationContentValue(v)
				return acp.CreateElicitationResponseAccept{Content: map[string]acp.ElicitationContentValue{req.RequestedSchema.Required[0]: value}}, err
			}
		}, Answer: func(result protocol.ACPAnswerResult) { acks <- result },
	})
	return c, forms, acks
}

func receiveDesktop[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(8 * time.Second):
		t.Fatalf("timeout waiting for %T", ch)
		var zero T
		return zero
	}
}

func TestDesktopParallelForms(t *testing.T) {
	r := newRig(t, func(*rig, agent.SessionSpec, string) string { return "ok" })
	ctx := t.Context()
	c, forms, acks := desktopForms(t, r)
	id := newDesktopSession(t, c, protocol.ACPSetup{Kind: "workflow", Source: `
export async function run(wf) {
  return Promise.all([wf.ask("Which version?"), wf.ask("Ship?", ["yes", "no"])]);
}`})
	out, err := c.Prompt(ctx, desktopPrompt(id, "start", "run-1"))
	if err != nil {
		t.Fatal(err)
	}
	res, ok, err := out.Meta.Get[protocol.ACPResult](protocol.ACPResultKey)
	if err != nil || !ok || res.Workflow == nil {
		t.Fatalf("workflow = %+v, %v", res, err)
	}
	byName := map[string]desktopForm{}
	for range 2 {
		f := receiveDesktop(t, forms)
		if f.req.SessionID != id {
			t.Fatalf("wrong session: %v", f.req)
		}
		byName[f.req.Message] = f
	}
	other, pending, _ := desktopForms(t, r)
	if _, err := other.Resume(ctx, acp.ResumeSessionRequest{SessionID: id, Cwd: "/"}); err != nil {
		t.Fatal(err)
	}
	duplicates := map[string]desktopForm{}
	for range 2 {
		f := receiveDesktop(t, pending)
		duplicates[f.req.Message] = f
	}
	ship, version := byName["Ship?"], byName["Which version?"]
	if ship.answer == nil || version.answer == nil {
		t.Fatalf("unexpected forms: %v", byName)
	}
	ship.answer <- "invalid"
	if ack := receiveDesktop(t, acks); ack.Error == "" {
		t.Fatal("accepted invalid choice")
	}
	retry := receiveDesktop(t, forms)
	if retry.req.Message != ship.req.Message {
		t.Fatal("reissued wrong question")
	}
	retry.answer <- "yes"
	if ack := receiveDesktop(t, acks); ack.Error != "" || ack.WorkflowID != res.Workflow.ID {
		t.Fatalf("ack = %+v", ack)
	}
	receiveDesktop(t, duplicates["Ship?"].ctx.Done())
	version.answer <- "v2"
	if ack := receiveDesktop(t, acks); ack.Error != "" {
		t.Fatalf("ack = %+v", ack)
	}
	receiveDesktop(t, duplicates["Which version?"].ctx.Done())
	done := waitWorkflow(t, r, res.Workflow.ID, protocol.WorkflowDone)
	var values []struct{ Choice, Text string }
	if err := json.Unmarshal(done.Result, &values); err != nil || len(values) != 2 || values[0].Text != "v2" || values[1].Choice != "yes" {
		t.Fatalf("result = %s, %v", done.Result, err)
	}
}

func TestDesktopCancelAndClose(t *testing.T) {
	r := newRig(t, func(*rig, agent.SessionSpec, string) string { return "ok" })
	c, forms, _ := desktopForms(t, r)
	for _, cancel := range []bool{true, false} {
		id := newDesktopSession(t, c, protocol.ACPSetup{Kind: "workflow", Source: `export async function run(wf){return wf.ask("Proceed?")}`})
		p, err := c.Prompt(t.Context(), desktopPrompt(id, "run", "start"))
		if err != nil {
			t.Fatal(err)
		}
		res, ok, err := p.Meta.Get[protocol.ACPResult](protocol.ACPResultKey)
		if !ok || err != nil || res.Workflow == nil {
			t.Fatalf("missing workflow result: %v", err)
		}
		form := receiveDesktop(t, forms)
		if cancel {
			err = c.Cancel(id)
		} else {
			err = c.CloseSession(t.Context(), id)
		}
		if err != nil {
			t.Fatal(err)
		}
		receiveDesktop(t, form.ctx.Done())
		waitWorkflow(t, r, res.Workflow.ID, protocol.WorkflowCancelled)
	}
}

func TestDesktopCloseWithWaitingChild(t *testing.T) {
	ctx := t.Context()
	tokens := make(chan string, 1)
	r := newRig(t, func(_ *rig, spec agent.SessionSpec, text string) string {
		if strings.Contains(text, "[workflow ") {
			return "received question"
		}
		if userText(text) == "start workflow" {
			tokens <- spec.Env["SOLAX_TOKEN"]
		}
		return "ok"
	})
	r.addBot(t, "router")
	c, forms, _ := desktopForms(t, r)
	id := newDesktopSession(t, c, protocol.ACPSetup{Kind: "task", Bot: "router"})
	if _, err := c.Prompt(ctx, desktopPrompt(id, "start workflow", "first")); err != nil {
		t.Fatal(err)
	}
	delegate := client.New(r.url, receiveDesktop(t, tokens))
	run, err := delegate.StartWorkflow(ctx, protocol.StartWorkflowRequest{Source: `export async function run(wf){return wf.ask("Proceed?")}`})
	if err != nil {
		t.Fatal(err)
	}
	if run.State != protocol.WorkflowPending {
		t.Fatalf("delegated workflow state = %q, want pending", run.State)
	}
	if _, err := r.client.ApproveWorkflow(ctx, run.ID, protocol.ApproveWorkflowRequest{}); err != nil {
		t.Fatal(err)
	}
	child := acp.SessionID(protocol.PublicSessionID("workflow", run.ID))
	f := receiveDesktop(t, forms)
	if f.req.SessionID != child {
		t.Fatalf("question on %q", f.req.SessionID)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	receiveDesktop(t, f.ctx.Done())
	waitWorkflow(t, r, run.ID, protocol.WorkflowWaiting)
	c, forms, _ = desktopForms(t, r)
	if _, err := c.Resume(ctx, acp.ResumeSessionRequest{SessionID: id, Cwd: "/"}); err != nil {
		t.Fatal(err)
	}
	f = receiveDesktop(t, forms)
	if f.req.SessionID != child {
		t.Fatal("changed child ID")
	}
	waitFor(t, "parent received the question and completed its turn", func() bool {
		status, err := c.Status(ctx, id)
		if err != nil || status.State.Tag() != "idle" {
			return false
		}
		obj, _, err := status.Meta.Get[protocol.ACPObject](protocol.ACPObjectKey)
		if err != nil {
			return false
		}
		parent, err := r.client.Task(ctx, obj.ID)
		return err == nil && parent.Result == "received question"
	})
	if err := c.CloseSession(ctx, id); err != nil {
		t.Fatal(err)
	}
	receiveDesktop(t, f.ctx.Done())
	waitWorkflow(t, r, run.ID, protocol.WorkflowCancelled)
	if childStatus, err := c.Status(ctx, child); err != nil || childStatus.Status != acp.SessionStatusSaved || childStatus.State.Tag() != "idle" {
		t.Fatalf("child status after close: %+v, %v", childStatus, err)
	}
	if _, err := c.Prompt(ctx, desktopPrompt(id, "test", "second")); err == nil {
		t.Fatal("prompt accepted on a closed root")
	}
	var history desktopLog
	resumed := desktopClient(t, r, client.ACPHandlers{Update: history.add})
	if _, err := resumed.Resume(ctx, acp.ResumeSessionRequest{SessionID: id, Cwd: "/"}); err != nil {
		t.Fatal(err)
	}
	for _, e := range history.snapshot() {
		if e.Seq != 0 || e.Update.Tag() == "replay_complete" {
			t.Fatalf("history without replayFrom: %+v", e)
		}
	}
	if _, err := resumed.Prompt(ctx, desktopPrompt(id, "continue", "second")); err != nil {
		t.Fatal(err)
	}
}

func TestWorkflowUpdatesBeforeCompletion(t *testing.T) {
	r := newRig(t, func(*rig, agent.SessionSpec, string) string { return "ok" })
	var live desktopLog
	wire := desktopClient(t, r, client.ACPHandlers{Update: live.add})
	session := newDesktopSession(t, wire, protocol.ACPSetup{Kind: "workflow", Source: `export async function run(wf) {
  await wf.sleep(250)
  await wf.sleep(60000)
}`})
	if _, err := wire.Prompt(t.Context(), desktopPrompt(session, "run", "live-steps")); err != nil {
		t.Fatal(err)
	}
	steps := func(events []protocol.Event) []string {
		var got []string
		for _, e := range events {
			if tool, ok := e.Update.(acp.SessionUpdateToolCallUpdate); ok && e.SessionID == session {
				got = append(got, string(tool.ToolCallID)+"/"+string(tool.Status.Or("")))
			}
		}
		return got
	}
	waitFor(t, "second timer to start before any other push", func() bool { return len(steps(live.snapshot())) >= 3 })
	replay, err := r.replay(t.Context(), session)
	if err != nil {
		t.Fatal(err)
	}
	a, b := steps(live.snapshot()), steps(replay)
	if len(a) != 3 || !slices.Equal(a, b) || !strings.HasSuffix(a[1], "/completed") || !strings.HasSuffix(a[2], "/in_progress") {
		t.Fatalf("live = %v, replay = %v", a, b)
	}
	if err := wire.CloseSession(t.Context(), session); err != nil {
		t.Fatal(err)
	}
}

func TestRemovedSessionRoutes(t *testing.T) {
	r := newRig(t, func(*rig, agent.SessionSpec, string) string { return "ok" })
	for _, tc := range []struct{ method, path string }{
		{"GET", "/v1/stream"}, {"GET", "/v1/super/chats"}, {"POST", "/v1/super/messages"}, {"POST", "/v1/tasks"}, {"POST", "/v1/tasks/t/messages"}, {"GET", "/v1/sessions/s/events"}, {"POST", "/v1/workflows"}, {"POST", "/v1/workflows/w/answer"},
	} {
		req, err := http.NewRequestWithContext(t.Context(), tc.method, r.url+tc.path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+r.client.Token)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusNotFound {
			t.Errorf("legacy endpoint %s %s = %d", tc.method, tc.path, res.StatusCode)
		}
	}
}

func TestDesktopImagePrompts(t *testing.T) {
	r := newRig(t, func(*rig, agent.SessionSpec, string) string { return "saw image" })
	r.addBot(t, "planner")
	r.addBot(t, "coder")
	wire := desktopClient(t, r, client.ACPHandlers{})
	if wire.Agent.Capabilities == nil || wire.Agent.Capabilities.Session == nil ||
		wire.Agent.Capabilities.Session.Prompt == nil || wire.Agent.Capabilities.Session.Prompt.Image == nil {
		t.Fatalf("missing image prompt capability: %+v", wire.Agent.Capabilities)
	}
	ctx := t.Context()
	img := acp.ContentBlockImage{MIMEType: "image/png", Data: "YWJj"}

	assertInvalidParams := func(name string, err error) {
		t.Helper()
		if err == nil {
			t.Fatalf("%s: accepted invalid image prompt", name)
		}
		var rpcErr *acprpc.Error
		if !errors.As(err, &rpcErr) || rpcErr.Code != acp.ErrorCodeInvalidParams {
			t.Fatalf("%s: err = %v, want InvalidParams", name, err)
		}
	}

	session := newDesktopSession(t, wire, protocol.ACPSetup{Kind: "task", Bot: "planner"})
	badKey := acp.IdempotencyKey("bad-img")
	_, err := wire.Prompt(ctx, acp.PromptRequest{
		SessionID: session, IdempotencyKey: &badKey,
		Prompt: []acp.ContentBlock{acp.ContentBlockImage{MIMEType: "text/plain", Data: "YWJj"}},
	})
	assertInvalidParams("non-image mime", err)
	badB64 := acp.IdempotencyKey("bad-b64")
	_, err = wire.Prompt(ctx, acp.PromptRequest{
		SessionID: session, IdempotencyKey: &badB64,
		Prompt: []acp.ContentBlock{acp.ContentBlockImage{MIMEType: "image/png", Data: "not-base64!!!"}},
	})
	assertInvalidParams("invalid base64", err)

	wrappedB64 := acp.IdempotencyKey("wrapped-b64")
	_, err = wire.Prompt(ctx, acp.PromptRequest{
		SessionID: session, IdempotencyKey: &wrappedB64,
		Prompt: []acp.ContentBlock{acp.ContentBlockImage{MIMEType: "image/png", Data: "YW\r\nJj"}},
	})
	assertInvalidParams("whitespace-wrapped base64", err)

	for _, mime := range []acp.MediaType{"image/svg+xml", "image/tiff"} {
		key := acp.IdempotencyKey("bad-mime-" + string(mime))
		_, err = wire.Prompt(ctx, acp.PromptRequest{
			SessionID: session, IdempotencyKey: &key,
			Prompt: []acp.ContentBlock{acp.ContentBlockImage{MIMEType: mime, Data: "YWJj"}},
		})
		assertInvalidParams("disallowed mime "+string(mime), err)
	}

	tooMany := make([]acp.ContentBlock, protocol.MaxPromptImages+1)
	for i := range tooMany {
		tooMany[i] = img
	}
	tooManyKey := acp.IdempotencyKey("too-many-images")
	_, err = wire.Prompt(ctx, acp.PromptRequest{
		SessionID: session, IdempotencyKey: &tooManyKey,
		Prompt: tooMany,
	})
	assertInvalidParams("too many images", err)

	oversizedSingle := acp.ContentBlockImage{
		MIMEType: "image/png",
		Data:     base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{'a'}, protocol.MaxPromptImageBytes+1)),
	}
	oversizedSingleKey := acp.IdempotencyKey("oversized-single")
	_, err = wire.Prompt(ctx, acp.PromptRequest{
		SessionID: session, IdempotencyKey: &oversizedSingleKey,
		Prompt: []acp.ContentBlock{oversizedSingle},
	})
	assertInvalidParams("oversized single image", err)

	halfPlusOne := acp.ContentBlockImage{
		MIMEType: "image/jpeg",
		Data:     base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{'b'}, protocol.MaxPromptImageBytes/2+1)),
	}
	oversizedMultiKey := acp.IdempotencyKey("oversized-multi")
	_, err = wire.Prompt(ctx, acp.PromptRequest{
		SessionID: session, IdempotencyKey: &oversizedMultiKey,
		Prompt: []acp.ContentBlock{halfPlusOne, halfPlusOne},
	})
	assertInvalidParams("oversized combined images", err)

	wf := newDesktopSession(t, wire, protocol.ACPSetup{Kind: "workflow", Source: `export async function run() { return "ok" }`})
	wfKey := acp.IdempotencyKey("wf-img")
	if _, err := wire.Prompt(ctx, acp.PromptRequest{
		SessionID: wf, IdempotencyKey: &wfKey,
		Prompt: []acp.ContentBlock{img},
	}); err == nil {
		t.Fatal("accepted image prompt for workflow")
	}
	_ = wire.CloseSession(ctx, wf)

	task := newDesktopSession(t, wire, protocol.ACPSetup{Kind: "task", Bot: "coder"})
	taskKey := acp.IdempotencyKey("task-img")
	if _, err := wire.Prompt(ctx, acp.PromptRequest{
		SessionID: task, IdempotencyKey: &taskKey,
		Prompt: []acp.ContentBlock{acp.ContentBlockText{Text: "check screenshot"}, img},
	}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "runtime receives image prompt", func() bool {
		for _, in := range r.fake.Inputs() {
			if reflect.DeepEqual(in.Images(), []acp.ContentBlockImage{img}) && in.Text() == "check screenshot" {
				return true
			}
		}
		return false
	})
	replay, err := r.replay(ctx, task)
	if err != nil {
		t.Fatal(err)
	}
	foundTaskImg := false
	for _, e := range replay {
		if u, ok := e.Update.(acp.SessionUpdateUserMessage); ok {
			if reflect.DeepEqual(protocol.Images(u.Content.Or(nil)), []acp.ContentBlockImage{img}) {
				foundTaskImg = true
			}
		}
	}
	if !foundTaskImg {
		t.Fatalf("task replay missing image block: %+v", replay)
	}

	imageKey := acp.IdempotencyKey("image-only")
	if _, err := wire.Prompt(ctx, acp.PromptRequest{
		SessionID: session, IdempotencyKey: &imageKey,
		Prompt: []acp.ContentBlock{img},
	}); err != nil {
		t.Fatal(err)
	}
	imageReplay, err := r.replay(ctx, session)
	if err != nil {
		t.Fatal(err)
	}
	foundImage := false
	for _, e := range imageReplay {
		if u, ok := e.Update.(acp.SessionUpdateUserMessage); ok {
			if reflect.DeepEqual(protocol.Images(u.Content.Or(nil)), []acp.ContentBlockImage{img}) {
				foundImage = true
			}
		}
	}
	if !foundImage {
		t.Fatalf("session replay missing image block: %+v", imageReplay)
	}

	allAllowed := make([]acp.ContentBlock, 0, protocol.MaxPromptImages)
	for i, mime := range []acp.MediaType{"image/png", "image/jpeg", "image/gif", "image/webp", "image/png", "image/jpeg", "image/gif", "image/webp"} {
		allAllowed = append(allAllowed, acp.ContentBlockImage{
			MIMEType: mime,
			Data:     base64.StdEncoding.EncodeToString([]byte{byte('a' + i)}),
		})
	}
	maxAllowedKey := acp.IdempotencyKey("max-allowed-images")
	if _, err := wire.Prompt(ctx, acp.PromptRequest{
		SessionID: session, IdempotencyKey: &maxAllowedKey,
		Prompt: allAllowed,
	}); err != nil {
		t.Fatalf("accepted %d valid images failed: %v", protocol.MaxPromptImages, err)
	}
}

func TestDesktopSessionOptionsAndConfig(t *testing.T) {
	r := newRig(t, func(*rig, agent.SessionSpec, string) string { return "ok" })
	r.addBot(t, "planner")
	r.addBot(t, "coder")
	var log desktopLog
	wire := desktopClient(t, r, client.ACPHandlers{Update: log.add})
	if wire.Agent.Capabilities == nil || wire.Agent.Capabilities.Session == nil || wire.Agent.Capabilities.Session.Options == nil {
		t.Fatalf("missing session.options capability: %+v", wire.Agent.Capabilities)
	}
	ctx := t.Context()

	if _, err := wire.Options(ctx, acp.SessionOptionsRequest{Cwd: "/"}); err != nil {
		t.Fatal(err)
	}

	missing := acp.SessionID("task/missing")
	if _, err := wire.Options(ctx, acp.SessionOptionsRequest{Cwd: "/", SessionID: &missing}); err == nil {
		t.Fatal("accepted unknown session in session/options")
	}

	session := newDesktopSession(t, wire, protocol.ACPSetup{Kind: "task", Bot: "planner"})
	otherSession := newDesktopSession(t, wire, protocol.ACPSetup{Kind: "task", Bot: "planner"})
	var peerLog desktopLog
	peer := desktopClient(t, r, client.ACPHandlers{Update: peerLog.add})
	if _, err := peer.Resume(ctx, acp.ResumeSessionRequest{SessionID: session, Cwd: "/"}); err != nil {
		t.Fatal(err)
	}
	setModel, err := wire.SetConfigOption(ctx, acp.SetSessionConfigOptionRequestID{
		SessionID: session, ConfigID: "model", Value: "claude-sonnet-4-6",
	})
	if err != nil {
		t.Fatal(err)
	}
	if model, meta, hasMeta, ok := protocol.ConfigOptionOf(setModel.ConfigOptions, acp.SessionConfigOptionCategoryModel); !ok || !hasMeta || model != "claude-sonnet-4-6" || !meta.Override {
		t.Fatalf("set model = %q meta=%+v hasMeta=%v ok=%v, opts = %+v", model, meta, hasMeta, ok, setModel.ConfigOptions)
	}
	setEffort, err := wire.SetConfigOption(ctx, acp.SetSessionConfigOptionRequestID{
		SessionID: session, ConfigID: "effort", Value: "high",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(setEffort.ConfigOptions) != 2 {
		t.Fatalf("expected 2 config options after setting model+effort, got %+v", setEffort.ConfigOptions)
	}
	if eff, meta, hasMeta, ok := protocol.ConfigOptionOf(setEffort.ConfigOptions, acp.SessionConfigOptionCategoryThoughtLevel); !ok || !hasMeta || eff != "high" || !meta.Override {
		t.Fatalf("set effort = %q meta=%+v hasMeta=%v ok=%v", eff, meta, hasMeta, ok)
	}
	waitFor(t, "config_option_update delivered to open session and peer", func() bool {
		has := func(l *desktopLog) bool {
			for _, e := range l.snapshot() {
				if u, ok := e.Update.(acp.SessionUpdateConfigOptionUpdate); ok && e.SessionID == session {
					m, mOK := protocol.ModelOf(u)
					ef, eOK := protocol.EffortOf(u)
					if mOK && m == "claude-sonnet-4-6" && eOK && ef == "high" {
						return true
					}
				}
			}
			return false
		}
		return has(&log) && has(&peerLog)
	})

	bots, err := r.client.Bots(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, ag := range bots {
		if ag.Name == "planner" && (ag.Model != "" || ag.Effort != "") {
			t.Fatalf("planner default was mutated: model=%q effort=%q", ag.Model, ag.Effort)
		}
	}
	otherOpts, err := wire.Options(ctx, acp.SessionOptionsRequest{Cwd: "/", SessionID: &otherSession})
	if err != nil {
		t.Fatal(err)
	}
	if m, meta, _, _ := protocol.ConfigOptionOf(otherOpts.ConfigOptions, acp.SessionConfigOptionCategoryModel); m != "" || meta.Override {
		t.Fatalf("other session inherited first session override: model=%q meta=%+v", m, meta)
	}

	opts, err := wire.Options(ctx, acp.SessionOptionsRequest{Cwd: "/", SessionID: &session})
	if err != nil {
		t.Fatal(err)
	}
	if model, ok := protocol.ModelOf(acp.SessionUpdateConfigOptionUpdate{ConfigOptions: opts.ConfigOptions}); !ok || model != "claude-sonnet-4-6" || len(opts.ConfigOptions) != 2 {
		t.Fatalf("session options = %+v", opts)
	}
	resumed, err := peer.Resume(ctx, acp.ResumeSessionRequest{SessionID: session, Cwd: "/", ReplayFrom: acp.ReplayFromStart{}})
	if err != nil {
		t.Fatal(err)
	}
	if model, ok := protocol.ModelOf(acp.SessionUpdateConfigOptionUpdate{ConfigOptions: resumed.ConfigOptions}); !ok || model != "claude-sonnet-4-6" {
		t.Fatalf("resumed session options = %+v", resumed.ConfigOptions)
	}

	cleared, err := wire.SetConfigOption(ctx, acp.SetSessionConfigOptionRequestID{
		SessionID: session, ConfigID: "model", Value: "",
	})
	if err != nil {
		t.Fatal(err)
	}
	if m, meta, _, ok := protocol.ConfigOptionOf(cleared.ConfigOptions, acp.SessionConfigOptionCategoryModel); !ok || m != "" || meta.Override {
		t.Fatalf("cleared model = %q meta=%+v ok=%v", m, meta, ok)
	}

	task := newDesktopSession(t, wire, protocol.ACPSetup{Kind: "task", Bot: "coder"})
	if _, err := wire.SetConfigOption(ctx, acp.SetSessionConfigOptionRequestID{
		SessionID: task, ConfigID: "model", Value: "gpt-5.4",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := wire.SetConfigOption(ctx, acp.SetSessionConfigOptionRequestID{
		SessionID: task, ConfigID: "effort", Value: "xhigh",
	}); err != nil {
		t.Fatal(err)
	}
	taskOpts, err := wire.Options(ctx, acp.SessionOptionsRequest{Cwd: "/", SessionID: &task})
	if err != nil {
		t.Fatal(err)
	}
	if model, ok := protocol.ModelOf(acp.SessionUpdateConfigOptionUpdate{ConfigOptions: taskOpts.ConfigOptions}); !ok || model != "gpt-5.4" {
		t.Fatalf("task options = %+v", taskOpts)
	}
	if eff, ok := protocol.EffortOf(acp.SessionUpdateConfigOptionUpdate{ConfigOptions: taskOpts.ConfigOptions}); !ok || eff != "xhigh" {
		t.Fatalf("task effort = %q (%v), opts = %+v", eff, ok, taskOpts)
	}
	bots, err = r.client.Bots(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, ag := range bots {
		if ag.Name == "coder" && (ag.Model != "" || ag.Effort != "") {
			t.Fatalf("coder bot default was mutated by task draft: model=%q effort=%q", ag.Model, ag.Effort)
		}
	}
	_ = wire.CloseSession(ctx, task)

	if _, err := wire.SetConfigOption(ctx, acp.SetSessionConfigOptionRequestID{
		SessionID: session, ConfigID: "unknown", Value: "x",
	}); err == nil {
		t.Fatal("accepted unknown configId")
	}
	wf := newDesktopSession(t, wire, protocol.ACPSetup{Kind: "workflow", Source: `export async function run() { return "ok" }`})
	if _, err := wire.SetConfigOption(ctx, acp.SetSessionConfigOptionRequestID{
		SessionID: wf, ConfigID: "model", Value: "gpt-5.4",
	}); err == nil {
		t.Fatal("accepted config option on workflow")
	}
	_ = wire.CloseSession(ctx, wf)
}

func TestDesktopPerSessionConfigDeliveredToRuntime(t *testing.T) {
	var (
		mu    sync.Mutex
		specs = map[string]agent.SessionSpec{}
	)
	r := newRig(t, func(_ *rig, spec agent.SessionSpec, _ string) string {
		mu.Lock()
		specs[spec.SessionID] = spec
		mu.Unlock()
		return "done"
	})
	ctx := t.Context()
	r.addBot(t, "planner")
	r.addBot(t, "coder")
	if _, err := r.client.UpdateBot(ctx, "planner", protocol.UpdateBotRequest{
		Model: new("default-planner-model"), Effort: new("medium"),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.client.UpdateBot(ctx, "coder", protocol.UpdateBotRequest{
		Model: new("default-coder-model"), Effort: new("low"),
	}); err != nil {
		t.Fatal(err)
	}

	wire := desktopClient(t, r, client.ACPHandlers{})
	sessionA := newDesktopSession(t, wire, protocol.ACPSetup{Kind: "task", Bot: "planner"})
	sessionB := newDesktopSession(t, wire, protocol.ACPSetup{Kind: "task", Bot: "planner"})

	if _, err := wire.SetConfigOption(ctx, acp.SetSessionConfigOptionRequestID{
		SessionID: sessionA, ConfigID: "model", Value: "override-model",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := wire.SetConfigOption(ctx, acp.SetSessionConfigOptionRequestID{
		SessionID: sessionA, ConfigID: "effort", Value: "high",
	}); err != nil {
		t.Fatal(err)
	}

	task := newDesktopSession(t, wire, protocol.ACPSetup{Kind: "task", Bot: "coder"})
	if _, err := wire.SetConfigOption(ctx, acp.SetSessionConfigOptionRequestID{
		SessionID: task, ConfigID: "model", Value: "task-override-model",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := wire.SetConfigOption(ctx, acp.SetSessionConfigOptionRequestID{
		SessionID: task, ConfigID: "effort", Value: "xhigh",
	}); err != nil {
		t.Fatal(err)
	}

	for _, id := range []acp.SessionID{sessionA, sessionB, task} {
		if _, err := wire.Prompt(ctx, acp.PromptRequest{
			SessionID: id,
			Prompt:    []acp.ContentBlock{acp.ContentBlockText{Text: "hello"}},
		}); err != nil {
			t.Fatalf("prompt %s: %v", id, err)
		}
	}

	waitFor(t, "all three sessions started with expected specs", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(specs) == 3
	})

	mu.Lock()
	defer mu.Unlock()
	var sawA, sawB, sawTask bool
	for _, spec := range specs {
		switch {
		case spec.Model == "override-model" && spec.Effort == "high":
			sawA = true
		case spec.Model == "default-planner-model" && spec.Effort == "medium":
			sawB = true
		case spec.Model == "task-override-model" && spec.Effort == "xhigh":
			sawTask = true
		}
	}
	if !sawA || !sawB || !sawTask {
		t.Fatalf("specs = %+v (sawA=%v sawB=%v sawTask=%v)", specs, sawA, sawB, sawTask)
	}
}

func TestDesktopLiveSessionConfigForwardsToDaemon(t *testing.T) {
	var (
		mu       sync.Mutex
		curModel = "default-model"
		curEff   = "medium"
		calls    []string
	)
	r := newRig(t, func(*rig, agent.SessionSpec, string) string { return "ok" }, func(f *agenttest.FakeRuntime) {
		f.SetConfig = func(sessionID, configID, value string) (agent.SessionConfig, error) {
			mu.Lock()
			defer mu.Unlock()
			calls = append(calls, configID+"="+value)
			if value == "invalid-model" {
				return agent.SessionConfig{}, fmt.Errorf("%w: model not found", errs.ErrInvalid)
			}
			if configID == "model" {
				curModel = value
			} else {
				curEff = value
			}
			return agent.SessionConfig{Model: curModel, Effort: curEff}, nil
		}
	})
	ctx := t.Context()
	r.addBot(t, "planner")
	if _, err := r.client.UpdateBot(ctx, "planner", protocol.UpdateBotRequest{
		Model: new("default-model"), Effort: new("medium"),
	}); err != nil {
		t.Fatal(err)
	}
	wire := desktopClient(t, r, client.ACPHandlers{})
	session := newDesktopSession(t, wire, protocol.ACPSetup{Kind: "task", Bot: "planner"})
	if _, err := wire.Prompt(ctx, acp.PromptRequest{
		SessionID: session,
		Prompt:    []acp.ContentBlock{acp.ContentBlockText{Text: "boot"}},
	}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "session live and idle", func() bool {
		st, err := wire.Status(ctx, session)
		if err != nil {
			return false
		}
		_, idle := st.State.(acp.StateUpdateIdle)
		return idle && len(r.fake.Starts()) == 1
	})

	res, err := wire.SetConfigOption(ctx, acp.SetSessionConfigOptionRequestID{
		SessionID: session, ConfigID: "model", Value: "live-model",
	})
	if err != nil {
		t.Fatal(err)
	}
	if m, meta, _, ok := protocol.ConfigOptionOf(res.ConfigOptions, acp.SessionConfigOptionCategoryModel); !ok || m != "live-model" || !meta.Override {
		t.Fatalf("live model = %q meta=%+v ok=%v", m, meta, ok)
	}
	if _, err := wire.SetConfigOption(ctx, acp.SetSessionConfigOptionRequestID{
		SessionID: session, ConfigID: "effort", Value: "high",
	}); err != nil {
		t.Fatal(err)
	}

	resetRes, err := wire.SetConfigOption(ctx, acp.SetSessionConfigOptionRequestID{
		SessionID: session, ConfigID: "model", Value: "",
	})
	if err != nil {
		t.Fatal(err)
	}
	if m, meta, _, ok := protocol.ConfigOptionOf(resetRes.ConfigOptions, acp.SessionConfigOptionCategoryModel); !ok || m != "default-model" || meta.Override {
		t.Fatalf("reset live model = %q meta=%+v ok=%v", m, meta, ok)
	}

	if _, err := wire.SetConfigOption(ctx, acp.SetSessionConfigOptionRequestID{
		SessionID: session, ConfigID: "model", Value: "invalid-model",
	}); err == nil {
		t.Fatal("accepted invalid-model rejected by daemon")
	}

	mu.Lock()
	gotCalls := slices.Clone(calls)
	mu.Unlock()
	want := []string{"model=live-model", "effort=high", "model=default-model", "model=invalid-model"}
	if !slices.Equal(gotCalls, want) {
		t.Fatalf("daemon SetConfig calls = %v, want %v", gotCalls, want)
	}
}

func TestDesktopLiveSessionConfigRecyclesOnUnsupported(t *testing.T) {
	var (
		mu      sync.Mutex
		replies []string
	)
	r := newRig(t, func(_ *rig, spec agent.SessionSpec, text string) string {
		mu.Lock()
		replies = append(replies, text+"@"+spec.Model)
		mu.Unlock()
		return "ok:" + spec.Model
	}, func(f *agenttest.FakeRuntime) {
		f.SetConfig = func(sessionID, configID, value string) (agent.SessionConfig, error) {
			return agent.SessionConfig{}, errors.ErrUnsupported
		}
	})
	ctx := t.Context()
	r.addBot(t, "planner")
	wire := desktopClient(t, r, client.ACPHandlers{})
	session := newDesktopSession(t, wire, protocol.ACPSetup{Kind: "task", Bot: "planner"})

	if _, err := wire.Prompt(ctx, acp.PromptRequest{
		SessionID: session,
		Prompt:    []acp.ContentBlock{acp.ContentBlockText{Text: "first"}},
	}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "first turn idle", func() bool {
		st, err := wire.Status(ctx, session)
		if err != nil {
			return false
		}
		_, idle := st.State.(acp.StateUpdateIdle)
		return idle && len(r.fake.Starts()) == 1
	})

	if _, err := wire.SetConfigOption(ctx, acp.SetSessionConfigOptionRequestID{
		SessionID: session, ConfigID: "model", Value: "switched-model",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := wire.Prompt(ctx, acp.PromptRequest{
		SessionID: session,
		Prompt:    []acp.ContentBlock{acp.ContentBlockText{Text: "continue"}},
	}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "second turn ran with switched model", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(replies) == 2
	})
	mu.Lock()
	gotReplies := slices.Clone(replies)
	mu.Unlock()
	if want := []string{"first@", "continue@switched-model"}; !slices.Equal(gotReplies, want) {
		t.Fatalf("replies = %v, want %v", gotReplies, want)
	}
	starts := r.fake.Starts()
	if len(starts) != 2 || starts[1].Model != "switched-model" || starts[1].Resume == nil {
		t.Fatalf("starts = %+v, want 2 starts with second resuming switched-model", starts)
	}
}

func TestDesktopDeliveryReconcilesDriftedLiveConfig(t *testing.T) {
	var (
		mu       sync.Mutex
		failOnce = true
		active   = "initial-model"
		events   []string
	)
	r := newRig(t, func(_ *rig, spec agent.SessionSpec, text string) string {
		mu.Lock()
		events = append(events, "prompt:"+text+"@"+active)
		mu.Unlock()
		return "ok"
	}, func(f *agenttest.FakeRuntime) {
		f.SetConfig = func(sessionID, configID, value string) (agent.SessionConfig, error) {
			mu.Lock()
			defer mu.Unlock()
			if failOnce {
				failOnce = false
				return agent.SessionConfig{}, errs.ErrUnavailable
			}
			if configID == "model" {
				active = value
			}
			events = append(events, "set:"+configID+"="+value)
			return agent.SessionConfig{Model: active}, nil
		}
	})
	ctx := t.Context()
	r.addBot(t, "planner")
	if _, err := r.client.UpdateBot(ctx, "planner", protocol.UpdateBotRequest{
		Model: new("initial-model"),
	}); err != nil {
		t.Fatal(err)
	}
	wire := desktopClient(t, r, client.ACPHandlers{})
	session := newDesktopSession(t, wire, protocol.ACPSetup{Kind: "task", Bot: "planner"})

	if _, err := wire.Prompt(ctx, acp.PromptRequest{
		SessionID: session,
		Prompt:    []acp.ContentBlock{acp.ContentBlockText{Text: "first"}},
	}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "first turn idle", func() bool {
		st, err := wire.Status(ctx, session)
		if err != nil {
			return false
		}
		_, idle := st.State.(acp.StateUpdateIdle)
		return idle && len(r.fake.Starts()) == 1
	})

	if _, err := wire.SetConfigOption(ctx, acp.SetSessionConfigOptionRequestID{
		SessionID: session, ConfigID: "model", Value: "reconciled-model",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := wire.Prompt(ctx, acp.PromptRequest{
		SessionID: session,
		Prompt:    []acp.ContentBlock{acp.ContentBlockText{Text: "continue"}},
	}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "second prompt reconciled", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(events) == 3
	})
	mu.Lock()
	gotEvents := slices.Clone(events)
	mu.Unlock()
	want := []string{"prompt:first@initial-model", "set:model=reconciled-model", "prompt:continue@reconciled-model"}
	if !slices.Equal(gotEvents, want) {
		t.Fatalf("events = %v, want %v", gotEvents, want)
	}
}
