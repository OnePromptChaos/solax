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

func TestArchiveReplaysReadOnlyChildren(t *testing.T) {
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
	if len(s.Chats()) != 2 || sv.count(acp.AgentMethodsSessionList) != 2 {
		t.Fatalf("missing archived chat on the second page: %+v", s.Chats())
	}
	if ch, ok := s.Chat("recent"); !ok || ch.Busy || ch.Queued {
		t.Fatalf("stale archive status: %+v", ch)
	}
	l.until("child history", func() bool { return len(s.TaskSession(j).Events) == 1 })
	if access := s.TaskAccess(j); access != (TaskAccess{}) {
		t.Fatalf("unexpected archive access %+v", access)
	}
	var replies []error
	done := func(err error) { replies = append(replies, err) }
	s.SendTask(j, "add a test", done)
	s.InterruptTask(j, done)
	s.CloseSession("chat", "original")
	l.idle()
	if len(replies) != 2 || replies[0] == nil || replies[1] == nil || len(r.errs) != 3 {
		t.Fatalf("expected three denied mutations, got %v and %v", r.errs, replies)
	}
	sv.with(func() {
		if len(sv.resumes) != 1 || sv.resumes[0].SessionID != root || sv.resumes[0].Cwd != "/super" {
			t.Errorf("resumes %+v", sv.resumes)
		}
		if len(sv.prompts)+len(sv.stopped)+len(sv.closed) != 0 {
			t.Errorf("archive received writes: prompts %v, stops %v, closes %v", sv.prompts, sv.stopped, sv.closed)
		}
	})
}

func TestChildFollowsProjectSession(t *testing.T) {
	const root, child = "task/parent", "task/child"
	parent := protocol.Task{ID: "parent", RequestedBy: "human", ProjectID: "pr", State: protocol.TaskDone}
	j := protocol.Task{ID: "child", RequestedBy: "super", ParentSessionID: root, State: protocol.TaskRunning}
	sv := newServer(t, func(sv *server) {
		sv.snap.Tasks = []protocol.Task{parent, j}
		info := acp.SessionInfo{SessionID: root, Cwd: "/project"}
		_ = info.Meta.Set(protocol.ACPObjectKey, protocol.ACPObject{Kind: "task", ID: parent.ID, RootID: root, ProjectID: parent.ProjectID})
		sv.snap.roots = []acp.SessionInfo{info}
		var meta acp.Meta
		_ = meta.Set(protocol.ACPObjectKey, protocol.ACPObject{Kind: "task", ID: j.ID, ParentID: root, RootID: root})
		sv.events[root] = []protocol.Event{
			ev(0, acp.SessionUpdateSubagentUpdate{SessionID: child, Meta: optional.Of(meta),
				Capabilities: optional.Of(acp.SubagentSessionCapabilities{Cancel: &acp.SessionCancelCapabilities{}})}),
			ev(1, protocol.UserMessage("u", "review")),
			inSession(child, ev(1, protocol.UserMessage("u", "check changes"))),
			inSession(child, ev(0, acp.SessionUpdateReplayComplete{})),
		}
	})
	s, l, r := connected(t, sv)
	if got := s.TaskAccess(j); got != (TaskAccess{CanPrompt: true}) {
		t.Fatalf("child access before replay = %+v", got)
	}
	l.until("child replay", func() bool { return s.TaskSession(j).MessageCount() == 1 })
	if got := s.TaskAccess(j); got != (TaskAccess{CanPrompt: true, CanStop: true}) {
		t.Fatalf("child access after replay = %+v", got)
	}
	if got := s.TaskSession(parent); len(got.Events) != 2 || protocol.Text(message(got.Events[1].Update).Content.Or(nil)) != "review" {
		t.Fatalf("unexpected parent replay %+v", got)
	}
	var replies []error
	done := func(err error) { replies = append(replies, err) }
	s.SendTask(j, "run tests", done)
	l.until("child prompt", func() bool { return len(replies) == 1 })
	s.SendTask(parent, "summarize", done)
	l.until("root prompt", func() bool { return len(replies) == 2 })
	if len(r.errs) != 0 || replies[0] != nil || replies[1] != nil {
		t.Fatalf("errors %v, replies %v", r.errs, replies)
	}
	sv.with(func() {
		if len(sv.resumes) != 1 || sv.resumes[0].SessionID != root || sv.resumes[0].Cwd != "/project" || len(sv.prompts) != 2 {
			t.Errorf("resumes %+v, prompts %+v", sv.resumes, sv.prompts)
			return
		}
		for i, targetID := range []string{child, ""} {
			req := sv.prompts[i]
			target, ok, err := req.Meta.Get[protocol.ACPTarget](protocol.ACPTargetKey)
			if req.SessionID != root || !ok || err != nil || target.SessionID != targetID {
				t.Errorf("prompt %d = %+v, target = %+v, err = %v", i, req, target, err)
			}
		}
	})
}

func TestProjectSessionAccess(t *testing.T) {
	const root = "task/parent"
	j := protocol.Task{ID: "child", RequestedBy: "delegate", ParentSessionID: root, ChatID: "old"}
	w := protocol.Workflow{ID: "flow", ParentSessionID: root, ChatID: "old"}
	s := New(newLoop(t).post)
	s.Seed(Snapshot{Workflows: protocol.WorkflowList{Runs: []protocol.Workflow{w}}})
	s.link = newConnection()
	if s.taskRoot(j) != root || s.workflowRoot(w) != root || !s.TaskAccess(j).CanPrompt || s.CanCancelWorkflow(w) {
		t.Fatal("the explicit project parent did not take precedence")
	}
	step := protocol.Task{ID: "step", WorkflowID: w.ID, ParentSessionID: "workflow/flow", RequestedBy: "workflow"}
	if s.taskRoot(step) != root || s.TaskAccess(step) != (TaskAccess{}) {
		t.Fatal("a workflow step did not inherit its root and keep its access policy")
	}
	s.link.cancel["workflow/flow"] = true
	if !s.CanCancelWorkflow(w) {
		t.Fatal("cannot cancel an authorized child workflow")
	}
	s.data.objects[root] = protocol.ACPObject{Kind: "task", RootID: root, ReadOnly: true}
	if s.TaskAccess(j) != (TaskAccess{}) || s.CanCancelWorkflow(w) {
		t.Fatal("a read-only project session allowed a child operation")
	}
	s.data.objects[root] = protocol.ACPObject{Kind: "task", RootID: root}
	s.data.bind("task/child", protocol.ACPObject{Kind: "task", ID: "child", ParentID: "workflow/flow", RootID: root})
	if s.TaskAccess(j) != (TaskAccess{}) {
		t.Fatal("the root accepted a prompt for an indirect child")
	}
	for _, by := range []string{"super", "delegate", "workflow"} {
		if s.TaskAccess(protocol.Task{ID: "orphan", RequestedBy: by}) != (TaskAccess{}) {
			t.Errorf("an orphan from %s has root access", by)
		}
	}
}

func TestPromptRetryAfterReconnect(t *testing.T) {
	j := protocol.Task{ID: "c", RequestedBy: "human"}
	sv := newServer(t, func(sv *server) {
		sv.snap.Tasks = []protocol.Task{j, {ID: "old", State: protocol.TaskDone}}
		sv.dropPrompt = true
		sv.events["task/c"] = []protocol.Event{ev(1, protocol.UserMessage("first", "hi"))}
	})
	s, l, r := connected(t, sv)
	l.until("first replay", func() bool { return s.TaskSession(j).MessageCount() == 1 })
	s.update(inSession("task/c", ev(0, protocol.MessageChunk("a", "streaming"))))
	var replies []error
	send := func() { s.SendTask(j, "retry", func(err error) { replies = append(replies, err) }) }
	send()
	l.until("connection loss", func() bool { return s.Conn().State == Disconnected && len(replies) == 1 })
	if replies[0] == nil || len(s.TaskSession(j).Live) > 0 {
		t.Fatal("lost prompt or transient stream survived disconnect")
	}
	sv.with(func() {
		sv.events["task/c"] = append(sv.events["task/c"], ev(2, protocol.AgentMessage("second", "ok")))
	})
	l.until("replay after reconnect", func() bool { return s.TaskSession(j).MessageCount() == 2 })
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
		sv.snap.Workflows.Runs = []protocol.Workflow{{ID: "w", State: protocol.WorkflowWaiting, ParentSessionID: "task/c", RequestedBy: "delegate"}}
	})
	s, l, r := connected(t, sv)
	l.until("workflow attached to its project session", func() bool { return s.link.roots["task/c"] != nil && s.link.roots["task/c"].replay == nil })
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

func TestLiveUpdateBeforeChildReplayKeepsParentHistory(t *testing.T) {
	const root, child = "task/parent", "task/child"
	s := New(newLoop(t).post)
	s.link = newConnection()
	a := &attachment{replay: map[string]*history{}}
	s.link.roots[root] = a
	report := func(id, text string) acp.SessionUpdate {
		return acp.SessionUpdateSessionMessage{
			MessageID: acp.MessageID(id), SenderSessionID: optional.Of(acp.SessionID(child)),
			Content: optional.Of([]acp.ContentBlock{acp.ContentBlockText{Text: text}}),
		}
	}
	s.data.bind(child, protocol.ACPObject{Kind: "task", ID: "child", ParentID: root, RootID: root})
	for _, event := range []protocol.Event{
		inSession(root, ev(10, turnEnd)),
		inSession(child, ev(5, protocol.AgentMessage("b", "follow-up"))),
		inSession(root, ev(0, acp.SessionUpdateSubagentUpdate{SessionID: child})),
		inSession(root, ev(1, protocol.UserMessage("u", "first prompt"))),
		inSession(root, ev(7, report("r1", "first report"))),
		inSession(child, ev(1, protocol.UserMessage("a", "delegated work"))),
		inSession(child, ev(5, protocol.AgentMessage("b", "follow-up"))),
		inSession(root, ev(0, acp.SessionUpdateReplayComplete{})),
		inSession(child, ev(0, acp.SessionUpdateReplayComplete{})),
		inSession(root, ev(11, report("r2", "second report"))),
	} {
		s.update(event)
	}
	if err := s.commitReplay(root, a); err != nil {
		t.Fatal(err)
	}
	a.finish(nil)
	if got := s.Session(root); got.MessageCount() != 3 || !slices.Equal(seqs(got.Events), []uint64{1, 0, 7, 10, 11}) {
		t.Fatalf("lost parent history during replay: %+v", got.Events)
	}
	if got := s.Session(child); got.MessageCount() != 2 || !slices.Equal(seqs(got.Events), []uint64{1, 5}) {
		t.Fatalf("lost or duplicated child events: %+v", got.Events)
	}
}

func TestReplayPreservesStreamOrderAcrossReliableUpdates(t *testing.T) {
	var h history
	for _, e := range []protocol.Event{
		ev(9, protocol.AgentMessage("finished", "done")),
		ev(9, protocol.MessageChunk("live", "first")),
		ev(0, turnStart),
		ev(1, protocol.UserMessage("prompt", "work")),
		ev(1, protocol.MessageChunk("live", " second")),
		ev(9, protocol.AgentMessage("finished", "done")),
		ev(0, acp.SessionUpdateReplayComplete{}),
	} {
		h.stageReplay(e)
	}
	if got := seqs(h.events); !slices.Equal(got, []uint64{1, 9, 0, 9}) || h.streams()[1] != "first second" || h.upTo != 9 {
		t.Fatalf("replay = %v, streams = %v, high = %d", got, h.streams(), h.upTo)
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

func TestTaskCloseAndResume(t *testing.T) {
	const root = "task/c"
	j := protocol.Task{ID: "c", RequestedBy: "human"}
	sv := newServer(t, func(sv *server) {
		sv.snap.Tasks = []protocol.Task{j}
		sv.events[root] = []protocol.Event{
			ev(1, protocol.AgentMessage("m", "first")),
			ev(2, acp.SessionUpdateToolCallUpdate{ToolCallID: "t", Status: optional.Of(acp.ToolCallStatusInProgress)}),
			ev(0, turnStart),
		}
	})
	s, l, r := connected(t, sv)
	l.until("initial replay", func() bool { return s.TaskSession(j).MessageCount() == 1 })
	s.update(inSession(root, ev(0, protocol.MessageChunk("live", "partial"))))
	s.CloseSession("task", j.ID)
	l.until("close", func() bool { return s.link.roots[root] == nil })
	if ses := s.TaskSession(j); len(ses.Live) != 0 || ses.MessageCount() != 1 {
		t.Fatalf("close kept work active or removed history: %+v", ses)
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
	s.SendTask(j, "continue", func(err error) {
		done = true
		if err != nil {
			t.Error(err)
		}
	})
	l.until("reopen", func() bool { return done })
	ses := s.TaskSession(j)
	if ses.MessageCount() != 2 || len(ses.Events) != 4 || sv.count(acp.AgentMethodsSessionResume) != 2 {
		t.Fatalf("resume did not replace history: %+v", ses.Events)
	}
	state, ok := protocol.StateOf(ses.Events[3].Update).(acp.StateUpdateIdle)
	if !ok || state.Value.Tag() != "error" || len(r.calls) != 0 || len(r.errs) != 0 {
		t.Fatalf("replayed failure: %+v calls %v errors %v", state, r.calls, r.errs)
	}
}
