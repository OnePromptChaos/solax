package work

import (
	"testing"
	"time"

	"github.com/austiecodes/solax/apps/desktop/internal/data/local"
	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestRecentSessions(t *testing.T) {
	now := time.Now()
	rem := remote.New(func(fn func()) { fn() })
	rootA := protocol.Task{ID: "tsk_a", ProjectID: "prj_1", TargetKind: protocol.TargetDirect, Runtime: protocol.KindClaude, RequestedBy: "human", State: protocol.TaskDone, CreatedAt: now}
	childA := protocol.Task{ID: "tsk_a_child", ProjectID: "prj_1", ParentSessionID: "task/tsk_a", TargetKind: protocol.TargetDirect, Runtime: protocol.KindClaude, RequestedBy: "delegate", State: protocol.TaskRunning, CreatedAt: now}
	rootB := protocol.Task{ID: "tsk_b", ProjectID: "prj_2", TargetKind: protocol.TargetDirect, Runtime: protocol.KindCodex, RequestedBy: "human", State: protocol.TaskRunning, CreatedAt: now}
	cancelled := protocol.Task{ID: "tsk_cancel", ProjectID: "prj_1", TargetKind: protocol.TargetDirect, Runtime: protocol.KindClaude, RequestedBy: "human", State: protocol.TaskCancelled, CreatedAt: now}
	workflowTask := protocol.Task{ID: "tsk_wf", ProjectID: "prj_1", WorkflowID: "wfl_1", TargetKind: protocol.TargetDirect, Runtime: protocol.KindClaude, State: protocol.TaskRunning, CreatedAt: now}
	rem.Seed(remote.Snapshot{Tasks: []protocol.Task{rootA, childA, rootB, cancelled, workflowTask}})

	store := local.New("", nil)
	store.SetProfile("home", "http://home")
	tr := NewRecentSessions(rem, store)

	tr.RecordTask(childA.ID)
	if got := tr.Recent("prj_1"); got != "tsk_a" {
		t.Fatalf("Recent(prj_1) from child = %q, want tsk_a", got)
	}
	if got := tr.Recent(""); got != "tsk_a" {
		t.Fatalf("Recent(global) = %q, want tsk_a", got)
	}

	restarted := NewRecentSessions(rem, store)
	if got := restarted.Recent("prj_1"); got != "tsk_a" || restarted.Recent("") != "tsk_a" {
		t.Fatalf("restarted tracker lost persisted state: prj_1=%q global=%q", got, restarted.Recent(""))
	}

	store.SetProfile("work", "http://work")
	tr.Reload()
	if got := tr.Recent("prj_1"); got != "" || tr.Recent("") != "" {
		t.Fatalf("work profile leaked home state: prj_1=%q global=%q", got, tr.Recent(""))
	}
	store.SetProfile("home", "http://home")
	tr.Reload()
	if got := tr.Recent("prj_1"); got != "tsk_a" {
		t.Fatalf("home profile did not reload persisted state: got %q, want tsk_a", got)
	}

	tr.RecordTask(cancelled.ID)
	tr.RecordTask(workflowTask.ID)
	if got := tr.Recent("prj_1"); got != "tsk_a" {
		t.Fatalf("cancelled/workflow overwrote Recent(prj_1) = %q", got)
	}

	tr.RecordTask(rootB.ID)
	if got := tr.Recent("prj_2"); got != "tsk_b" {
		t.Fatalf("Recent(prj_2) = %q, want tsk_b", got)
	}
	if got := tr.Recent("prj_1"); got != "tsk_a" {
		t.Fatalf("Recent(prj_1) changed to %q, want tsk_a", got)
	}
	if got := tr.Recent(""); got != "tsk_b" {
		t.Fatalf("Recent(global) = %q, want tsk_b", got)
	}

	rootB.State = protocol.TaskCancelled
	rem.UpsertTask(rootB)
	if got := tr.Recent("prj_2"); got != "" {
		t.Fatalf("cancelled task still returned as recent: %q", got)
	}

	tr.Reset()
	if got := tr.Recent("prj_1"); got != "" || tr.Recent("") != "" {
		t.Fatalf("Reset did not clear recent tracker: prj_1=%q global=%q", got, tr.Recent(""))
	}
}

func TestRecentSessionsPreSyncBufferAndHydration(t *testing.T) {
	now := time.Now()
	rem := remote.New(func(fn func()) { fn() })
	store := local.New("", nil)
	store.SetProfile("home", "http://home")

	tr := NewRecentSessions(rem, store)
	tr.RecordTask("tsk_worker_20")

	rootCodes := protocol.Task{ID: "tsk_17", ProjectID: "prj_codes", TargetKind: protocol.TargetDirect, Runtime: protocol.KindPi, RequestedBy: "human", State: protocol.TaskDone, Title: "hello!", CreatedAt: now}
	childWorker := protocol.Task{ID: "tsk_worker_20", ProjectID: "prj_codes", ParentSessionID: "task/tsk_17", TargetKind: protocol.TargetDirect, Runtime: protocol.KindClaude, RequestedBy: "delegate", State: protocol.TaskDone, CreatedAt: now}
	rootOther := protocol.Task{ID: "tsk_other", ProjectID: "prj_other", TargetKind: protocol.TargetDirect, Runtime: protocol.KindCodex, RequestedBy: "human", State: protocol.TaskRunning, CreatedAt: now}
	rem.Seed(remote.Snapshot{Tasks: []protocol.Task{rootCodes, childWorker, rootOther}})

	tr.Hydrate([]string{"tsk_other"})
	if got := tr.Recent("prj_codes"); got != "tsk_17" {
		t.Fatalf("hydrated Recent(prj_codes) = %q, want tsk_17", got)
	}
	if got := tr.Recent("prj_other"); got != "tsk_other" {
		t.Fatalf("hydrated Recent(prj_other) = %q, want tsk_other", got)
	}
	if got := tr.Recent(""); got != "tsk_17" {
		t.Fatalf("hydrated global recent = %q, want tsk_17 (pending takes precedence)", got)
	}

	store2 := local.New("", nil)
	store2.SetProfile("home", "http://home")
	tr2 := NewRecentSessions(rem, store2)
	tr2.Hydrate([]string{"tsk_other", "tsk_worker_20"})
	if got := tr2.Recent("prj_codes"); got != "tsk_17" {
		t.Fatalf("tab-hydrated Recent(prj_codes) = %q, want tsk_17", got)
	}
	if got := tr2.Recent(""); got != "tsk_17" {
		t.Fatalf("tab-hydrated global recent = %q, want tsk_17 (active tab wins)", got)
	}
}
