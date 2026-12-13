package remote

import (
	"testing"
	"time"

	"github.com/austiecodes/solax/pkg/protocol"
)

func TestWorkflowLoad(t *testing.T) {
	now := time.Now()
	run := protocol.Workflow{ID: "wfl_1", Name: "fix", State: protocol.WorkflowRunning, UpdatedAt: now}
	saved := protocol.SavedWorkflow{Name: "fix"}
	sv := newServer(t, func(sv *server) {
		sv.snap.Workflows = protocol.WorkflowList{Saved: []protocol.SavedWorkflow{saved}, Runs: []protocol.Workflow{run}}
		sv.items["wfl_1"] = protocol.WorkflowItem{Run: &run}
		sv.items["fix"] = protocol.WorkflowItem{Saved: &saved, Runs: []protocol.Workflow{run}}
	})
	s, l, r := connected(t, sv)
	const path = "/v1/workflows/wfl_1"

	release := sv.hold(path)
	for range 3 {
		if _, ok := s.Workflow("wfl_1"); ok {
			t.Fatal("workflow found before its load")
		}
	}
	s.apply(push(t, "workflow", protocol.Workflow{ID: "wfl_1", Name: "fix", State: protocol.WorkflowWaiting, UpdatedAt: now.Add(time.Second)}))
	if !s.data.items["wfl_1"].dirty || !s.data.items["wfl_1"].loading {
		t.Fatal("a push during the load did not mark the workflow dirty")
	}
	release()
	l.until("first load", func() bool { _, ok := s.Workflow("wfl_1"); return ok })
	l.until("second load", func() bool { return !s.data.items["wfl_1"].loading })
	l.until("workflow replay", func() bool { return s.data.sessions["workflow/wfl_1"].loaded })
	if n := sv.count(path); n != 2 {
		t.Fatalf("loads = %d, want 2", n)
	}
	s.Workflow("wfl_1")
	l.idle()
	if n := sv.count(path); n != 2 {
		t.Fatalf("a clean read loaded again: %d", n)
	}
	if runs := s.Workflows().Runs; len(runs) != 1 || runs[0].State != protocol.WorkflowWaiting {
		t.Fatalf("runs = %+v", runs)
	}

	s.Workflow("fix")
	l.until("saved workflow", func() bool { _, ok := s.Workflow("fix"); return ok })
	s.apply(push(t, "workflow", protocol.Workflow{ID: "wfl_1", Name: "fix", State: protocol.WorkflowDone, UpdatedAt: now.Add(2 * time.Second)}))
	if !s.data.items["fix"].dirty {
		t.Fatal("a run push did not mark its saved workflow dirty")
	}
	s.apply(push(t, "workflow", protocol.Workflow{ID: "wfl_1", Name: "fix", State: protocol.WorkflowRunning, UpdatedAt: now}))
	if s.Workflows().Runs[0].State != protocol.WorkflowDone {
		t.Fatal("an older run push applied")
	}

	s.Workflow("wfl_1")
	l.until("idle", func() bool { return !s.data.items["wfl_1"].loading })
	s.apply(push(t, "task", protocol.Task{ID: "t1", WorkflowID: "wfl_1", State: "running", UpdatedAt: now}))
	if !s.data.items["wfl_1"].dirty {
		t.Fatal("a task push did not mark its workflow dirty")
	}

	s.Workflow("wfl_9")
	l.until("missing workflow", func() bool { return s.WorkflowNotFound("wfl_9") })
	if _, ok := s.Workflow("wfl_9"); ok || len(r.errs) != 0 {
		t.Fatalf("missing workflow: errors %v", r.errs)
	}
}

func TestWorkflowLoadFails(t *testing.T) {
	sv := newServer(t, func(sv *server) { sv.fails["/v1/workflows/wfl_1"] = 1 })
	s, l, r := connected(t, sv)
	s.Workflow("wfl_1")
	l.until("failed load", func() bool { return len(r.errs) == 1 })
	for range 3 {
		s.Workflow("wfl_1")
	}
	l.idle()
	if n := sv.count("/v1/workflows/wfl_1"); n != 1 || s.WorkflowNotFound("wfl_1") {
		t.Fatalf("after a failed load: loads %d not found %v", n, s.WorkflowNotFound("wfl_1"))
	}

	sv.with(func() { sv.items["wfl_1"] = protocol.WorkflowItem{Run: &protocol.Workflow{ID: "wfl_1"}} })
	s.ReloadWorkflows()
	l.until("list reload", func() bool { return s.data.items["wfl_1"].dirty })
	l.until("retry", func() bool { _, ok := s.Workflow("wfl_1"); return ok })
}

func TestReloadWorkflowsWithoutClient(t *testing.T) {
	l := newLoop(t)
	s := New(l.post)
	r := &record{}
	r.hook(s)
	s.ReloadWorkflows()
	s.Seed(Snapshot{})
	s.ReloadWorkflows()
	l.idle()
	if len(r.errs) != 0 {
		t.Fatalf("a reload without a client reported %v", r.errs)
	}
}

func TestRun(t *testing.T) {
	now := time.Now()
	s := New(func(fn func()) { fn() })
	if _, ok := s.Run("wfl_1"); ok {
		t.Fatal("a run found before the snapshot")
	}
	s.Seed(Snapshot{Workflows: protocol.WorkflowList{Runs: []protocol.Workflow{
		{ID: "wfl_1", State: protocol.WorkflowRunning, UpdatedAt: now},
		{ID: "wfl_2", State: protocol.WorkflowDone, UpdatedAt: now},
	}}})
	if w, ok := s.Run("wfl_2"); !ok || w.State != protocol.WorkflowDone {
		t.Fatalf("Run(wfl_2) = %+v %v", w, ok)
	}
	s.UpsertWorkflow(protocol.Workflow{ID: "wfl_1", State: protocol.WorkflowWaiting, UpdatedAt: now.Add(time.Second)})
	if w, ok := s.Run("wfl_1"); !ok || w.State != protocol.WorkflowWaiting {
		t.Fatalf("Run(wfl_1) after the push = %+v %v", w, ok)
	}
	if _, ok := s.Run("wfl_9"); ok {
		t.Fatal("an unknown run found")
	}
}
