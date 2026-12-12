package remote

import (
	"slices"
	"testing"
	"time"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/ir"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestTaskHooks(t *testing.T) {
	s := New(newLoop(t).post)
	r := &record{}
	r.hook(s)
	now := time.Now()
	task := func(id string, state protocol.TaskState, at time.Duration) protocol.Task {
		return protocol.Task{ID: id, State: state, UpdatedAt: now.Add(at)}
	}

	s.data.gen = 1
	s.synced(1, Snapshot{Tasks: []protocol.Task{task("a", "running", 0), task("b", "done", 0), task("c", "failed", 0)}}, nil)
	if got := r.take(); !slices.Equal(got, []string{"ended b false", "ended c false", "synced true"}) {
		t.Fatalf("first snapshot hooks = %q", got)
	}

	s.data.gen = 2
	s.synced(2, Snapshot{Tasks: []protocol.Task{task("d", "done", 0), task("a", "done", 1), task("b", "done", 0), task("c", "failed", 0)}}, nil)
	if got := r.take(); !slices.Equal(got, []string{"ended d true", "ended a true", "synced false"}) {
		t.Fatalf("later snapshot hooks = %q", got)
	}

	s.UpsertTask(task("e", "running", 0))
	s.UpsertTask(task("e", "queued", 1))
	if got := r.take(); len(got) != 0 {
		t.Fatalf("hooks for an active task = %q", got)
	}
	s.UpsertTask(task("e", "cancelled", 2))
	s.UpsertTask(task("e", "done", 3))
	if got := r.take(); !slices.Equal(got, []string{"ended e true"}) {
		t.Fatalf("push hooks = %q", got)
	}
}

func TestOlderTask(t *testing.T) {
	now := time.Now()
	sv := newServer(t, func(sv *server) {
		sv.snap.Tasks = []protocol.Task{{ID: "t1", State: "done", UpdatedAt: now}}
		sv.tasks["old"] = protocol.Task{ID: "old", State: "running", SessionID: "ses_old", UpdatedAt: now}
	})
	s, l, r := connected(t, sv)

	if _, ok := s.Task("old"); ok || s.TaskNotFound("old") {
		t.Fatal("older task found before its load")
	}
	l.until("older task", func() bool { _, ok := s.Task("old"); return ok })
	if n := sv.count("/v1/tasks/old"); n != 1 {
		t.Fatalf("task loads = %d, want 1", n)
	}

	s.apply(push(t, "task", protocol.Task{ID: "old", State: "done", SessionID: "ses_old", UpdatedAt: now.Add(time.Second)}))
	if j, _ := s.Task("old"); j.State != protocol.TaskDone {
		t.Fatalf("older task after push = %q", j.State)
	}
	if ts := s.Tasks(); len(ts) != 1 || ts[0].ID != "t1" {
		t.Fatalf("push added an older task to Tasks: %+v", ts)
	}
	if got := r.take(); !slices.Equal(got, []string{"ended old true"}) {
		t.Fatalf("hooks = %q", got)
	}

	s.Task("gone")
	l.until("missing task", func() bool { return s.TaskNotFound("gone") })
	if len(r.errs) != 0 {
		t.Fatalf("not found reported as an error: %v", r.errs)
	}

	s.Reload()
	l.until("resync", func() bool { return !s.data.syncing })
	r.take()
	s.Task("old")
	s.Task("gone")
	l.until("reload of older tasks", func() bool { return !s.data.extra["old"].loading && !s.data.extra["gone"].loading })
	if sv.count("/v1/tasks/old") != 2 || sv.count("/v1/tasks/gone") != 2 {
		t.Fatalf("loads after resync: old %d gone %d", sv.count("/v1/tasks/old"), sv.count("/v1/tasks/gone"))
	}
	if j, _ := s.Task("old"); j.State != protocol.TaskDone {
		t.Fatalf("an older load replaced a newer push: %q", j.State)
	}

	s.UpsertTask(protocol.Task{ID: "gone", State: "running"})
	if ts := s.Tasks(); len(ts) != 2 || ts[0].ID != "gone" || s.TaskNotFound("gone") {
		t.Fatalf("a task that was not found did not go first: %+v", ts)
	}

	mid := protocol.Task{ID: "mid", State: "done", UpdatedAt: now}
	sv.with(func() {
		sv.tasks["mid"] = mid
		sv.snap.Tasks = append(sv.snap.Tasks, mid)
	})
	release := sv.hold("/v1/tasks/mid")
	s.Task("mid")
	e := s.data.extra["mid"]
	s.Reload()
	l.until("snapshot with the task", func() bool { return !s.data.syncing })
	release()
	l.until("late task load", func() bool { return !e.loading })
	if _, ok := s.Task("mid"); !ok || s.data.extra["mid"] != nil {
		t.Fatal("a late load of a listed task made an entry")
	}
}

func TestReadsWithoutClient(t *testing.T) {
	l := newLoop(t)
	s := New(l.post)
	r := &record{}
	r.hook(s)
	run := protocol.Workflow{ID: "wfl_1", State: protocol.WorkflowRunning}
	s.Seed(Snapshot{
		Tasks:    []protocol.Task{{ID: "t1", State: "failed", SessionID: "ses_1"}},
		Items:    map[string]protocol.WorkflowItem{"wfl_1": {Run: &run}},
		Sessions: map[string]Session{"ses_1": {Events: []ir.Event{{Seq: 1, UpdateSessionNotification: acp.UpdateSessionNotification{Update: ir.Running("")}}}, Live: map[string]Live{"a1": {Kind: "text", Text: "Hi"}}}},
	})
	if got := r.take(); !slices.Equal(got, []string{"ended t1 false", "synced true"}) {
		t.Fatalf("Seed hooks = %q", got)
	}
	if c := s.Conn(); !s.Loaded() || c.State != Connected {
		t.Fatalf("after Seed: loaded %v conn %+v", s.Loaded(), c)
	}
	for range 3 {
		if _, ok := s.Task("nope"); ok || !s.TaskNotFound("nope") {
			t.Fatal("unknown task without a client")
		}
		if it, ok := s.Workflow("wfl_1"); !ok || it.Run.ID != "wfl_1" || s.WorkflowNotFound("wfl_1") {
			t.Fatal("seeded workflow not found")
		}
		if _, ok := s.Workflow("wfl_9"); ok || !s.WorkflowNotFound("wfl_9") {
			t.Fatal("unknown workflow without a client")
		}
		if ses := s.Session("ses_1"); len(ses.Events) != 1 || ses.Live["a1"].Text != "Hi" {
			t.Fatalf("seeded session = %+v", ses)
		}
		if ses := s.Session("ses_9"); ses.Events != nil {
			t.Fatalf("unknown session = %+v", ses)
		}
	}
	s.apply(push(t, "workflow", protocol.Workflow{ID: "wfl_1", State: protocol.WorkflowDone, UpdatedAt: time.Now()}))
	s.Workflow("wfl_1")
	l.idle()
	if len(r.errs) != 0 || len(s.data.extra) != 0 || len(s.data.sessions) != 1 {
		t.Fatalf("reads without a client: errors %v extra %v sessions %d", r.errs, s.data.extra, len(s.data.sessions))
	}
}
