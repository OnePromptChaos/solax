package remote

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"slices"
	"testing"
	"time"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/acp/v2/optional"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestChildFollowsSuper(t *testing.T) {
	const root, child = "opaque-root", "opaque-child"
	j := protocol.Task{ID: "code", RequestedBy: "super", TurnBy: "human", ChatID: "original", State: protocol.TaskRunning}
	sv := newServer(t, func(sv *server) {
		sv.snap.Tasks = []protocol.Task{j}
		at := time.Now().Format(time.RFC3339Nano)
		recent := acp.SessionInfo{SessionID: "other", Cwd: "/", UpdatedAt: &at}
		_ = recent.Meta.Set(protocol.ACPObjectKey, protocol.ACPObject{Kind: "chat", ID: "recent", RootID: "other", Busy: true, Queued: true})
		info := acp.SessionInfo{SessionID: root, Cwd: "/super"}
		_ = info.Meta.Set(protocol.ACPObjectKey, protocol.ACPObject{Kind: "chat", ID: "original", RootID: root, Default: true})
		sv.snap.roots = []acp.SessionInfo{recent, info}
		var meta acp.Meta
		_ = meta.Set(protocol.ACPObjectKey, protocol.ACPObject{Kind: "task", ID: "code", ParentID: root, RootID: root})
		assoc := acp.SessionUpdateSubagentUpdate{SessionID: child, Meta: optional.Of(meta), Capabilities: optional.Of(acp.SubagentSessionCapabilities{Cancel: &acp.SessionCancelCapabilities{}})}
		sv.events[root] = []protocol.Event{
			ev(0, assoc),
			inSession(child, ev(1, protocol.UserMessage("u", "fix"))),
			inSession(child, ev(0, acp.SessionUpdateReplayComplete{})),
		}
	})
	s, l, r := connected(t, sv)
	if def, ok := s.DefaultChat(); !ok || def.ID != "original" || sv.count(acp.AgentMethodsSessionList) != 2 {
		t.Fatalf("default from second page = %+v", def)
	}
	if ch, ok := s.Chat("recent"); !ok || !ch.Busy || !ch.Queued {
		t.Fatalf("chat list lost the current state: %+v", ch)
	}
	l.until("child history", func() bool { return len(s.TaskSession(j).Events) == 1 })
	if access := s.TaskAccess(j); access.ViaSuper || !access.CanPrompt || !access.CanStop || access.CanClose {
		t.Fatalf("unexpected child access %+v", access)
	}
	var replies []error
	done := func(err error) { replies = append(replies, err) }
	s.SendTask(j, "add a test", done)
	l.until("prompt accepted", func() bool { return len(replies) == 1 })
	s.InterruptTask(j, done)
	l.until("child cancel", func() bool { return len(replies) == 2 })
	s.CloseSession("chat", "original")
	l.until("root closed", func() bool { return s.link.roots[root] == nil })
	if len(r.errs) > 0 || replies[0] != nil || replies[1] != nil {
		t.Fatalf("request errors %v, %v", r.errs, replies)
	}
	sv.with(func() {
		if len(sv.resumes) != 1 || sv.resumes[0].SessionID != root || sv.resumes[0].Cwd != "/super" {
			t.Errorf("resumes %+v", sv.resumes)
		}
		if len(sv.prompts) != 1 || sv.prompts[0].SessionID != root {
			t.Errorf("prompts %+v", sv.prompts)
			return
		}
		target, ok, err := sv.prompts[0].Meta.Get[protocol.ACPTarget](protocol.ACPTargetKey)
		if err != nil || !ok || target.SessionID != child {
			t.Errorf("target %+v, %v", target, err)
		}
		if !slices.Equal(sv.stopped, []acp.SessionID{child}) || !slices.Equal(sv.closed, []acp.SessionID{root}) {
			t.Errorf("cancels %v, closes %v", sv.stopped, sv.closed)
		}
	})
	j.WorkflowID = "nested"
	if s.TaskAccess(j).CanPrompt {
		t.Fatal("workflow task accepts direct input")
	}
}

func TestPromptRetryAfterReconnect(t *testing.T) {
	ch := protocol.Chat{ID: "c"}
	sv := newServer(t, func(sv *server) {
		sv.snap.Chats = []protocol.Chat{ch}
		sv.snap.Tasks = []protocol.Task{{ID: "old", State: protocol.TaskDone}}
		sv.dropPrompt = true
		sv.events["chat/c"] = []protocol.Event{chatEvent("c", "first", 1)}
	})
	s, l, r := connected(t, sv)
	l.until("first replay", func() bool { return s.ChatSession(ch).MessageCount() == 1 })
	s.update(inSession("chat/c", ev(0, protocol.MessageChunk("a", "streaming"))))
	var replies []error
	send := func() { s.SendChat(ch, "retry", func(err error) { replies = append(replies, err) }) }
	send()
	l.until("connection loss", func() bool { return s.Conn().State == Disconnected && len(replies) == 1 })
	if replies[0] == nil || len(s.ChatSession(ch).Live) > 0 {
		t.Fatal("lost prompt or transient stream survived disconnect")
	}
	sv.with(func() { sv.events["chat/c"] = append(sv.events["chat/c"], chatEvent("c", "second", 2)) })
	l.until("replay after reconnect", func() bool { return s.ChatSession(ch).MessageCount() == 2 })
	if calls := r.take(); !slices.Equal(calls, []string{"synced false"}) {
		t.Fatalf("duplicate completion %v", calls)
	}
	if sv.count(acp.AgentMethodsSessionPrompt) != 1 {
		t.Fatal("reconnect sent an old prompt")
	}
	send()
	l.until("retry", func() bool { return len(replies) == 2 })
	send()
	l.until("new prompt", func() bool { return len(replies) == 3 })
	if replies[1] != nil || replies[2] != nil {
		t.Fatalf("retry errors: %v", replies)
	}
	sv.with(func() {
		if len(sv.prompts) != 3 {
			t.Errorf("prompts %d", len(sv.prompts))
			return
		}
		one, two, three := sv.prompts[0].IdempotencyKey, sv.prompts[1].IdempotencyKey, sv.prompts[2].IdempotencyKey
		if one == nil || two == nil || three == nil || *one == "" || *one != *two || *two == *three {
			t.Errorf("incorrect retry keys")
		}
	})
}

func TestWorkflowSetupAndDispatch(t *testing.T) {
	sv := newServer(t, nil)
	s, l, r := connected(t, sv)
	args := []byte(`{"mode":"test"}`)
	run := ""
	finished := false
	s.StartWorkflow(protocol.StartWorkflowRequest{Name: "review", Args: args}, func(w protocol.Workflow) { run = w.ID }, func(error) { finished = true })
	l.until("workflow accepted", func() bool { return finished })
	if run != "w_new" || len(r.errs) > 0 {
		t.Fatalf("workflow %q, errors %v", run, r.errs)
	}
	sv.with(func() {
		if len(sv.setup) != 1 || sv.setup[0].Kind != "workflow" || sv.setup[0].WorkflowName != "review" || len(sv.prompts) != 1 || sv.prompts[0].SessionID != "workflow/w_new" {
			t.Errorf("setup %+v, prompts %+v", sv.setup, sv.prompts)
			return
		}
		target, ok, err := sv.prompts[0].Meta.Get[protocol.ACPTarget](protocol.ACPTargetKey)
		if err != nil || !ok || string(target.Args) != string(args) {
			t.Errorf("workflow args %s, %v", target.Args, err)
		}
	})
	first := s.draft("script", submission{setup: protocol.ACPSetup{Source: "one"}})
	first.root = "workflow/old"
	next := s.draft("script", submission{setup: protocol.ACPSetup{Source: "two"}})
	if next.key == first.key || next.root != "" {
		t.Fatal("changed workflow reused a setup")
	}
}

func TestIndependentWorkflowForms(t *testing.T) {
	sv := newServer(t, func(sv *server) {
		sv.snap.Workflows.Runs = []protocol.Workflow{{ID: "w", State: protocol.WorkflowWaiting, ChatID: "c"}}
	})
	s, l, r := connected(t, sv)
	l.until("workflow attached to its chat", func() bool { return s.link.roots["chat/c"] != nil && s.link.roots["chat/c"].replay == nil })
	conn := sv.conn(t)
	type response struct {
		key string
		out acp.CreateElicitationResponseAccept
		err error
	}
	responses := make(chan response, 4)
	ask := func(key string) context.CancelFunc {
		req := acp.CreateElicitationRequestFormSession{
			SessionID: "workflow/w", Message: "Select " + key,
			RequestedSchema: acp.ElicitationSchema{Type: acp.ElicitationSchemaTypeObject,
				Properties: map[string]acp.ElicitationPropertySchema{
					"choice": acp.ElicitationPropertySchemaString{Enum: []string{"test", "release"}},
					"text":   acp.ElicitationPropertySchemaString{},
				},
				Required: []string{"choice"},
			},
		}
		_ = req.Meta.Set(protocol.ACPQuestionKey, protocol.ACPQuestion{WorkflowID: "w", StepKey: key})
		ctx, cancel := context.WithCancel(t.Context())
		t.Cleanup(cancel)
		go func() {
			var out acp.CreateElicitationResponseAccept
			err := conn.Call(ctx, acp.ClientMethodsElicitationCreate, req, &out)
			responses <- response{key, out, err}
		}()
		return cancel
	}
	ask("one")
	ask("two")
	l.until("two forms", func() bool { return len(s.link.forms) == 2 })
	q, ok := s.Question("w", protocol.WorkflowStep{Key: "two"})
	if !ok || q.Prompt != "Select two" || !slices.Equal(q.Options, []string{"test", "release"}) {
		t.Fatalf("question %+v", q)
	}
	var done []error
	reply := func(err error) { done = append(done, err) }
	s.AnswerWorkflow("w", protocol.AnswerRequest{StepKey: "two", Choice: "other"}, reply)
	if len(done) != 1 || done[0] == nil || len(s.link.forms) != 2 {
		t.Fatal("invalid answer consumed the request")
	}
	for _, key := range []string{"two", "one"} {
		count := len(done)
		s.AnswerWorkflow("w", protocol.AnswerRequest{StepKey: key, Choice: "test", Text: "  note "}, reply)
		select {
		case got := <-responses:
			choice, _ := got.out.Content["choice"].As[string]()
			text, _ := got.out.Content["text"].As[string]()
			if got.err != nil || got.key != key || choice != "test" || text != "note" {
				t.Fatalf("response %+v", got)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("no form response")
		}
		if len(done) != count {
			t.Fatal("answer cleared before acknowledgement")
		}
		if err := conn.Notify(protocol.ACPAnswerMethod, protocol.ACPAnswerResult{WorkflowID: "w", StepKey: key}); err != nil {
			t.Fatal(err)
		}
		l.until("answer committed", func() bool { return len(done) > count })
		if done[count] != nil {
			t.Fatal(done[count])
		}
	}
	cancel := ask("three")
	l.until("third form", func() bool { return len(s.link.forms) == 1 })
	cancel()
	l.until("form cancelled", func() bool { return len(s.link.forms) == 0 })
	s.AnswerWorkflow("w", protocol.AnswerRequest{StepKey: "three", Choice: "test"}, reply)
	if len(done) != 4 || done[3] == nil || len(r.errs) != 2 {
		t.Fatalf("stale answer %v, %v", done, r.errs)
	}
	if got := <-responses; !errors.Is(got.err, context.Canceled) {
		t.Fatalf("canceled request returned %v", got.err)
	}
	declined := make(chan acp.CreateElicitationResponse, 1)
	declineReq := acp.CreateElicitationRequestFormSession{
		SessionID: "workflow/w", Message: "Select four",
		RequestedSchema: acp.ElicitationSchema{Type: acp.ElicitationSchemaTypeObject,
			Properties: map[string]acp.ElicitationPropertySchema{"text": acp.ElicitationPropertySchemaString{}},
			Required:   []string{"text"},
		},
	}
	_ = declineReq.Meta.Set(protocol.ACPQuestionKey, protocol.ACPQuestion{WorkflowID: "w", StepKey: "four"})
	go func() {
		var raw jsontext.Value
		if err := conn.Call(t.Context(), acp.ClientMethodsElicitationCreate, declineReq, &raw); err != nil {
			t.Errorf("decline call: %v", err)
			return
		}
		res, err := acp.Decode[acp.CreateElicitationResponse](raw)
		if err != nil {
			t.Errorf("decode decline response: %v", err)
			return
		}
		declined <- res
	}()
	l.until("fourth form", func() bool { return len(s.link.forms) == 1 })
	s.DeclineWorkflow("w", "four")
	if len(s.link.forms) != 0 {
		t.Fatal("declined form stayed pending")
	}
	select {
	case got := <-declined:
		if _, ok := got.(acp.CreateElicitationResponseDecline); !ok {
			t.Fatalf("declined response = %T, want CreateElicitationResponseDecline", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no decline response")
	}
}

func TestNewChildAfterReplayMarker(t *testing.T) {
	s := New(newLoop(t).post)
	s.link = newConnection()
	a := &attachment{replay: map[string]*history{}}
	s.link.roots["chat/c"] = a
	s.update(inSession("chat/c", ev(0, acp.SessionUpdateReplayComplete{})))
	var meta acp.Meta
	_ = meta.Set(protocol.ACPObjectKey, protocol.ACPObject{Kind: "task", ID: "new", ParentID: "chat/c", RootID: "chat/c"})
	s.update(inSession("chat/c", ev(0, acp.SessionUpdateSubagentUpdate{SessionID: "task/new", Meta: optional.Of(meta)})))
	s.update(inSession("task/new", ev(1, protocol.UserMessage("m", "live"))))
	if err := s.commitReplay("chat/c", a); err != nil {
		t.Fatal(err)
	}
	if got := s.Session("task/new").Events; len(got) != 1 || got[0].Seq != 1 {
		t.Fatalf("new child updates %+v", got)
	}
}

func TestChatCloseAndResume(t *testing.T) {
	const root = "chat/c"
	sv := newServer(t, func(sv *server) {
		sv.snap.Chats = []protocol.Chat{{ID: "c", Busy: true, Queued: true}}
		sv.events[root] = []protocol.Event{
			ev(1, protocol.AgentMessage("m", "first")),
			ev(2, acp.SessionUpdateToolCallUpdate{ToolCallID: "t", Status: optional.Of(acp.ToolCallStatusInProgress)}),
			ev(0, turnStart),
		}
	})
	s, l, r := connected(t, sv)
	ch, _ := s.Chat("c")
	l.until("initial replay", func() bool { return s.ChatSession(ch).MessageCount() == 1 })
	if ch, _ := s.Chat("c"); !ch.Busy || !ch.Queued {
		t.Fatalf("lost busy state while a follow-up is queued: %+v", ch)
	}
	s.update(inSession(root, ev(0, protocol.MessageChunk("live", "partial"))))
	s.CloseSession("chat", ch.ID)
	l.until("close", func() bool { return s.link.roots[root] == nil })
	ch, _ = s.Chat("c")
	if ses := s.ChatSession(ch); len(ses.Live) != 0 || ch.Busy || ch.Queued || ses.MessageCount() != 1 {
		t.Fatalf("close kept work active or removed history: %+v %+v", ch, ses)
	}
	sv.with(func() {
		sv.events[root] = []protocol.Event{
			ev(1, protocol.AgentMessage("m", "first")),
			ev(2, acp.SessionUpdateToolCallUpdate{ToolCallID: "t", Status: optional.Of(acp.ToolCallStatusInProgress)}),
			ev(3, protocol.AgentMessage("m2", "second")),
			ev(0, protocol.Failed("failed while away", nil)),
		}
	})
	var done bool
	s.SendChat(ch, "continue", func(err error) {
		done = true
		if err != nil {
			t.Error(err)
		}
	})
	l.until("reopen", func() bool { return done })
	ses := s.ChatSession(ch)
	if ses.MessageCount() != 2 || len(ses.Events) != 4 || sv.count(acp.AgentMethodsSessionResume) != 2 {
		t.Fatalf("resume did not replace history: %+v", ses.Events)
	}
	state, ok := protocol.StateOf(ses.Events[3].Update).(acp.StateUpdateIdle)
	if !ok || state.Value.Tag() != "error" || len(r.calls) != 0 || len(r.errs) != 0 {
		t.Fatalf("replayed failure: %+v calls %v errors %v", state, r.calls, r.errs)
	}
}
