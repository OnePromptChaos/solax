package remote

import (
	"fmt"
	"slices"
	"testing"

	"github.com/austiecodes/solax/pkg/protocol"
)

func TestRunStopped(t *testing.T) {
	s := New(func(fn func()) { fn() })
	var calls []string
	changes := 0
	s.OnRunStopped = func(w protocol.Workflow, notify bool) {
		calls = append(calls, fmt.Sprintf("%s %s %v", w.ID, w.State, notify))
	}
	s.OnChanged = func() { changes++ }
	s.Seed(Snapshot{Workflows: protocol.WorkflowList{Runs: []protocol.Workflow{
		{ID: "w1", State: "running"},
		{ID: "w2", State: "done"},
	}}})
	for _, w := range []protocol.Workflow{
		{ID: "w1", State: "waiting"},
		{ID: "w1", State: "waiting"},
		{ID: "w1", State: "running"},
		{ID: "w1", State: "failed"},
		{ID: "w3", State: "running"},
		{ID: "w3", State: "cancelled"},
		{ID: "w4", State: "waiting"},
	} {
		s.UpsertWorkflow(w)
	}
	want := []string{"w2 done false", "w1 waiting true", "w1 failed true", "w3 cancelled true", "w4 waiting true"}
	if !slices.Equal(calls, want) {
		t.Fatalf("calls = %q, want %q", calls, want)
	}
	if changes != 7 {
		t.Fatalf("changes = %d, want one for each upsert", changes)
	}
}

func TestNewEndedTask(t *testing.T) {
	s := New(func(fn func()) { fn() })
	var calls []string
	s.OnTaskEnded = func(j protocol.Task, notify bool) {
		calls = append(calls, fmt.Sprintf("%s %s %v", j.ID, j.State, notify))
	}
	s.Seed(Snapshot{})
	s.UpsertTask(protocol.Task{ID: "t1", State: "running"})
	s.UpsertTask(protocol.Task{ID: "t2", State: "done"})
	if want := []string{"t2 done true"}; !slices.Equal(calls, want) {
		t.Fatalf("calls = %q, want %q", calls, want)
	}
}

func TestReloadWorkflowsReportsStops(t *testing.T) {
	sv := newServer(t, func(sv *server) {
		sv.snap.Workflows = protocol.WorkflowList{Runs: []protocol.Workflow{{ID: "w1", State: "running"}}}
	})
	s, l, _ := connected(t, sv)
	var calls []string
	s.OnRunStopped = func(w protocol.Workflow, notify bool) {
		calls = append(calls, fmt.Sprintf("%s %s %v", w.ID, w.State, notify))
	}
	sv.with(func() {
		sv.snap.Workflows = protocol.WorkflowList{Runs: []protocol.Workflow{{ID: "w1", State: "done"}, {ID: "w2", State: "running"}}}
	})
	s.ReloadWorkflows()
	l.until("list reload", func() bool { return len(s.Workflows().Runs) == 2 })
	if want := []string{"w1 done true"}; !slices.Equal(calls, want) {
		t.Fatalf("calls = %q, want %q", calls, want)
	}
}
