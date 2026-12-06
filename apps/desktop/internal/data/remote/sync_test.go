package remote

import (
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/austiecodes/solax/pkg/ir"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestReloadKeepsPushes(t *testing.T) {
	s := New(newLoop(t).post)
	r := &record{}
	r.hook(s)
	now := time.Now()
	s.data.gen, s.data.syncing = 1, true

	s.push(push(t, "task", protocol.Task{ID: "t1", State: "running", UpdatedAt: now}))
	s.push(push(t, "task", protocol.Task{ID: "t1", State: "done", UpdatedAt: now.Add(2 * time.Second)}))
	s.push(push(t, "super.message", protocol.Message{ID: "m3", Seq: 3, Text: "Done."}))
	if len(s.Tasks()) != 0 || len(s.Messages()) != 0 {
		t.Fatalf("pushes applied during the reload: %v %v", s.Tasks(), s.Messages())
	}

	s.synced(1, Snapshot{
		Tasks:    []protocol.Task{{ID: "t1", State: "running", UpdatedAt: now.Add(time.Second)}},
		Messages: []protocol.Message{{ID: "m1", Seq: 1}, {ID: "m2", Seq: 2}},
	}, nil)
	if j, _ := s.Task("t1"); j.State != protocol.TaskDone {
		t.Fatalf("task after reload = %q, want done", j.State)
	}
	if m := s.Messages(); len(m) != 3 || m[2].ID != "m3" {
		t.Fatalf("messages after reload = %v", m)
	}
	if s.data.syncing || s.data.held != nil {
		t.Fatal("still holding pushes after the reload")
	}

	s.synced(0, Snapshot{}, nil)
	if len(s.Tasks()) != 1 || len(s.Messages()) != 3 {
		t.Fatalf("stale snapshot applied: %v %v", s.Tasks(), s.Messages())
	}

	s.data.gen, s.data.syncing = 2, true
	s.push(push(t, "super.message", protocol.Message{ID: "m4", Seq: 4}))
	s.synced(2, Snapshot{}, errors.New("offline"))
	if len(s.Messages()) != 4 || s.data.syncing || len(r.errs) != 1 {
		t.Fatalf("after a failed reload: messages %d syncing %v errors %v", len(s.Messages()), s.data.syncing, r.errs)
	}
	if !s.Loaded() || s.Conn().Err != nil {
		t.Fatalf("a failed later reload changed the connection: %+v", s.Conn())
	}
}

func TestOlderTaskPushIgnored(t *testing.T) {
	s := New(newLoop(t).post)
	now := time.Now()
	s.apply(push(t, "task", protocol.Task{ID: "t1", State: "done", UpdatedAt: now}))
	s.apply(push(t, "task", protocol.Task{ID: "t1", State: "running", UpdatedAt: now.Add(-time.Second)}))
	if j, _ := s.Task("t1"); j.State != protocol.TaskDone {
		t.Fatalf("task = %q, want done", j.State)
	}
}

func TestStreamPushes(t *testing.T) {
	l := newLoop(t)
	s := New(l.post)
	s.Seed(Snapshot{Sessions: map[string]Session{"ses_1": {}}})
	now := time.Now()
	s.apply(push(t, "super.message", protocol.Message{ID: "m2", Seq: 2, Author: protocol.Author{Kind: "super"}, Text: "On it."}))
	s.apply(push(t, "super.message", protocol.Message{ID: "m1", Seq: 1, Author: protocol.Author{Kind: "human"}, Text: "Fix the bug"}))
	s.apply(push(t, "super.message", protocol.Message{ID: "m1", Seq: 1, Author: protocol.Author{Kind: "human"}, Text: "Fix the bug"}))
	if m := s.Messages(); len(m) != 2 || m[0].ID != "m1" {
		t.Fatalf("messages = %+v", m)
	}

	s.SetSuperWaiting(true)
	s.apply(push(t, "session.event", protocol.SessionEventNote{Super: true, Event: ir.Event{Type: ir.TurnStarted}}))
	if sup := s.Super(); !sup.Busy || !sup.Waiting {
		t.Fatalf("Super Agent turn start: %+v", sup)
	}
	s.apply(push(t, "session.event", protocol.SessionEventNote{Super: true, Event: ir.Event{Type: ir.TurnCompleted}}))
	if sup := s.Super(); sup.Busy || sup.Waiting {
		t.Fatalf("Super Agent turn end: %+v", sup)
	}
	s.SetSuperWaiting(true)
	s.apply(push(t, "session.event", protocol.SessionEventNote{Super: true, Event: ir.Event{Type: ir.CommandCompleted}}))
	if sup := s.Super(); sup.Busy || sup.Waiting {
		t.Fatalf("Super Agent command end: %+v", sup)
	}

	task := protocol.Task{ID: "tsk_1", Agent: "coder", SessionID: "ses_1", State: "running", Title: "Fix the bug", CreatedAt: now}
	s.apply(push(t, "task", task))
	tool := &ir.ToolCall{Name: "Bash", Class: ir.ToolShell, Input: json.RawMessage(`{"command":"go test ./..."}`), Output: "ok"}
	for _, e := range []ir.Event{
		{Seq: 1, Type: ir.TurnStarted, Turn: &ir.Turn{Cause: ir.CauseInput}},
		{Seq: 2, Type: ir.ItemCompleted, Item: &ir.Item{ID: "t1", Kind: ir.ItemToolCall, Status: ir.StatusCompleted, Tool: tool}},
		{Seq: 0, Type: ir.ItemDelta, Delta: &ir.Delta{ItemID: "a1", Kind: "text", Text: "Fix"}},
		{Seq: 0, Type: ir.ItemDelta, Delta: &ir.Delta{ItemID: "a1", Kind: "text", Text: "ed"}},
		{Seq: 2, Type: ir.ItemStarted},
	} {
		s.apply(push(t, "session.event", protocol.SessionEventNote{SessionID: "ses_1", TaskID: "tsk_1", Agent: "coder", Event: e}))
	}
	ses := s.Session("ses_1")
	if len(ses.Events) != 2 || ses.Live["a1"] != (Live{Kind: "text", Text: "Fixed"}) {
		t.Fatalf("events = %+v live = %+v", ses.Events, ses.Live)
	}

	task.State, task.Result = "done", "All tests pass."
	s.apply(push(t, "task", task))
	if ts := s.Tasks(); len(ts) != 1 || slices.ContainsFunc(ts, func(j protocol.Task) bool { return j.State.Active() }) {
		t.Fatalf("tasks = %+v", ts)
	}
	l.idle()
}
