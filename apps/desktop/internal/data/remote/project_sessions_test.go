package remote

import (
	"fmt"
	"slices"
	"testing"
	"time"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/acp/v2/optional"
	"github.com/austiecodes/solax/pkg/protocol"
)

func listedSession(t *testing.T, j protocol.Task, root string) acp.SessionInfo {
	t.Helper()
	updated := j.UpdatedAt.Format(time.RFC3339Nano)
	info := acp.SessionInfo{SessionID: acp.SessionID(root), Cwd: "/app", Title: &j.Title, UpdatedAt: &updated}
	err := info.Meta.Set(protocol.ACPObjectKey, protocol.ACPObject{
		Kind: "task", ID: j.ID, RootID: root, RuntimeID: j.SessionID, Code: j.Code(), ProjectID: j.ProjectID,
		TargetKind: j.TargetKind, Bot: j.Bot, BotID: j.BotID, Machine: j.Machine, MachineID: j.MachineID, Runtime: j.Runtime,
		RequestedBy: j.RequestedBy, State: string(j.State), CreatedAt: j.CreatedAt,
	})
	if err != nil {
		t.Fatal(err)
	}
	return info
}

func TestProjectSessionsBeyondRecentTasks(t *testing.T) {
	at := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	var old protocol.Task
	sv := newServer(t, func(sv *server) {
		sv.snap.Projects = []protocol.Project{{ID: "p", Name: "app"}}
		for i := 101; i >= 1; i-- {
			id := fmt.Sprintf("t%03d", i)
			j := protocol.Task{
				ID: id, TargetKind: protocol.TargetBot, BotID: "b", Bot: "reviewer", Number: i, ProjectID: "p", Project: "app",
				SessionID: "runtime-" + id, Title: "Review " + id, Prompt: "private details", State: "done",
				RequestedBy: "human", CreatedAt: at.Add(-time.Hour), UpdatedAt: at.Add(time.Duration(i) * time.Minute),
			}
			sv.snap.roots = append(sv.snap.roots, listedSession(t, j, "opaque-"+id))
			if i > 1 {
				sv.snap.Tasks = append(sv.snap.Tasks, j)
			} else {
				sv.tasks[id], old = j, j
				sv.events["opaque-"+id] = []protocol.Event{ev(1, protocol.AgentMessage("a", "reviewed"))}
			}
		}
	})
	s, l, r := connected(t, sv)
	rows := s.ProjectSessions("p")
	if len(rows) != 101 || len(s.Tasks()) != 100 || len(s.data.extra) != 0 ||
		sv.count(acp.AgentMethodsSessionList) != 2 || sv.count("/v1/tasks/t001") != 0 {
		t.Fatalf("loaded %d summaries, %d tasks, %d detail entries", len(rows), len(s.Tasks()), len(s.data.extra))
	}
	want := old
	want.Prompt = ""
	if rows[100] != want || rows[0].Prompt != "" || rows[0].ID != "t101" {
		t.Fatalf("first = %+v, last = %+v", rows[0], rows[100])
	}
	if _, ok := s.Task(old.ID); ok {
		t.Fatal("used a summary as the full task")
	}
	l.until("selected task details", func() bool { j, ok := s.Task(old.ID); return ok && j == old })
	l.until("selected history", func() bool { return s.TaskSession(old).MessageCount() == 1 })
	if sv.count("/v1/tasks/t001") != 1 || sv.count(acp.AgentMethodsSessionResume) != 1 || len(r.errs) > 0 {
		t.Fatalf("selection repeated a fetch or failed: %v", r.errs)
	}
	sv.with(func() {
		if sv.resumes[0].SessionID != "opaque-t001" || sv.resumes[0].Cwd != "/app" {
			t.Errorf("wrong root selected: %+v", sv.resumes[0])
		}
	})
	changed := old
	changed.State, changed.UpdatedAt = protocol.TaskRunning, at.Add(3*time.Hour)
	s.apply(push(t, "task", changed))
	s.apply(push(t, "task", old))
	if got := s.ProjectSessions(""); len(got) != 101 || got[0].ID != old.ID || got[0].State != protocol.TaskRunning {
		t.Fatalf("updated project sessions = %+v", got)
	}
	s.update(inSession("opaque-t001", ev(0, acp.SessionUpdateSessionInfoUpdate{
		Title: optional.Of("Updated"), UpdatedAt: optional.Of(at.Add(4 * time.Hour).Format(time.RFC3339Nano)),
	})))
	if got := s.ProjectSessions("p")[0]; got.Title != "Updated" || got.Bot != old.Bot || got.State != changed.State {
		t.Fatalf("session update changed other metadata: %+v", got)
	}
	// Task detail cache (extra) must also reflect the updated title live.
	if got, ok := s.Task(old.ID); !ok || got.Title != "Updated" {
		t.Fatalf("Task(%s) after session_info_update = (%+v, %v), want title Updated", old.ID, got, ok)
	}
	// Empty or whitespace title must never overwrite an existing title.
	s.update(inSession("opaque-t001", ev(0, acp.SessionUpdateSessionInfoUpdate{
		Title: optional.Of("   "), UpdatedAt: optional.Of(at.Add(5 * time.Hour).Format(time.RFC3339Nano)),
	})))
	if got := s.ProjectSessions("p")[0]; got.Title != "Updated" {
		t.Fatalf("blank session_info_update overwrote title: %+v", got)
	}
	if got, ok := s.Task(old.ID); !ok || got.Title != "Updated" {
		t.Fatalf("blank session_info_update overwrote extra task title: %+v", got)
	}
}

func TestProjectSessionsExcludeChildrenAndArchives(t *testing.T) {
	s := New(newLoop(t).post)
	now := time.Now().UTC()
	tasks := []protocol.Task{
		{ID: "a", RequestedBy: "human", ProjectID: "p", CreatedAt: now},
		{ID: "b", Project: "app", CreatedAt: now},
		{ID: "c", RequestedBy: "human", ProjectID: "other", UpdatedAt: now.Add(time.Minute)},
		{ID: "d", RequestedBy: "delegate", ParentSessionID: "task/a", ProjectID: "p"},
		{ID: "e", RequestedBy: "workflow", WorkflowID: "w", ProjectID: "p"},
		{ID: "f", RequestedBy: "super", ChatID: "chat", ProjectID: "p"},
		{ID: "g", RequestedBy: "workflow", WorkflowID: "old", ProjectID: "p"},
		{ID: "h", RequestedBy: "human", ProjectID: "p"},
		{ID: "i", RequestedBy: "human", ProjectID: "p"},
		{ID: "j", RequestedBy: "human"},
		{ID: "k", RequestedBy: "super", ParentSessionID: "task/a", ProjectID: "p"},
		{ID: "l", RequestedBy: "super", ParentSessionID: "chat/c", ProjectID: "p"},
	}
	archived := listedSession(t, tasks[7], "archive")
	archived.Archived = new(true)
	s.Seed(Snapshot{
		Tasks: tasks, Projects: []protocol.Project{{ID: "p", Name: "app"}},
		Workflows: protocol.WorkflowList{Runs: []protocol.Workflow{{ID: "w"}, {ID: "old", ChatID: "chat"}}},
		roots:     []acp.SessionInfo{archived},
	})
	s.data.bind("read-only", protocol.ACPObject{ID: "i", Kind: "task", RootID: "read-only", ReadOnly: true})
	for projectID, want := range map[string][]string{"": {"c", "b", "a"}, "p": {"b", "a"}, "other": {"c"}, "missing": nil} {
		var ids []string
		for _, j := range s.ProjectSessions(projectID) {
			ids = append(ids, j.ID)
		}
		if !slices.Equal(ids, want) {
			t.Errorf("project %q sessions = %v, want %v", projectID, ids, want)
		}
	}
	for _, j := range tasks {
		if s.IsProjectChild(j) != (j.ID == "d" || j.ID == "e" || j.ID == "k") {
			t.Errorf("unexpected child classification for %+v", j)
		}
	}
}

func TestChildAndParentTasks(t *testing.T) {
	s := New(newLoop(t).post)
	now := time.Now().UTC()
	s.Seed(Snapshot{
		Projects: []protocol.Project{{ID: "p", Name: "app"}},
		Tasks: []protocol.Task{
			{ID: "parent", Number: 114, RequestedBy: "human", ProjectID: "p", State: protocol.TaskDone, CreatedAt: now},
			{ID: "done_old", Number: 115, RequestedBy: "delegate", ParentSessionID: "task/parent", ProjectID: "p", State: protocol.TaskDone, CreatedAt: now.Add(time.Minute)},
			{ID: "running", Number: 116, RequestedBy: "delegate", ParentSessionID: "task/parent", ProjectID: "p", State: protocol.TaskRunning, CreatedAt: now.Add(2 * time.Minute)},
			{ID: "done_new", Number: 117, RequestedBy: "delegate", ParentSessionID: "task/parent", ProjectID: "p", State: protocol.TaskDone, CreatedAt: now.Add(3 * time.Minute)},
			{ID: "wf_task", RequestedBy: "workflow", WorkflowID: "w1", ParentSessionID: "task/parent", ProjectID: "p", State: protocol.TaskRunning},
			{ID: "other_child", RequestedBy: "delegate", ParentSessionID: "task/other", ProjectID: "p", State: protocol.TaskRunning},
		},
	})
	s.data.bind("task/from_obj", protocol.ACPObject{
		Kind: "task", ID: "from_obj", Code: "T-118", ParentID: "task/parent", RootID: "task/parent",
		ProjectID: "p", State: string(protocol.TaskQueued), CreatedAt: now.Add(4 * time.Minute),
	})
	s.data.bind("task/ro", protocol.ACPObject{
		Kind: "task", ID: "ro", ParentID: "task/parent", RootID: "task/parent", ReadOnly: true,
	})

	kids := s.ChildTasks("parent")
	var got []string
	for _, k := range kids {
		got = append(got, k.ID)
	}
	want := []string{"from_obj", "running", "done_new", "done_old"}
	if !slices.Equal(got, want) {
		t.Fatalf("ChildTasks(parent) = %v, want %v", got, want)
	}
	par, ok := s.ParentTask(kids[1])
	if !ok || par.ID != "parent" {
		t.Fatalf("ParentTask(running) = (%+v, %v), want parent", par, ok)
	}
	if _, ok := s.ParentTask(par); ok {
		t.Fatalf("root task reported a parent")
	}
}
