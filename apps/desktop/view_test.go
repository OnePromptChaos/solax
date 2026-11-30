package main

import (
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/local"
	"github.com/austiecodes/solax/apps/desktop/internal/data/profile"
	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/pkg/ir"
	"github.com/austiecodes/solax/pkg/protocol"
)

type memSecrets map[string]string

func (m memSecrets) Get(p string) (string, error) { return m[p], nil }
func (m memSecrets) Set(p, t string) error        { m[p] = t; return nil }
func (m memSecrets) Delete(p string) error        { delete(m, p); return nil }

func noPost(func()) {}

func testProfiles(t *testing.T, ps ...profile.Profile) *profile.Store {
	t.Helper()
	st, err := profile.Open(t.TempDir()+"/profiles.json", memSecrets{})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range ps {
		if err := st.Save(p, "sxc_test"); err != nil {
			t.Fatal(err)
		}
	}
	return st
}

func testDesktop(t *testing.T) *desktop {
	t.Helper()
	return newDesktop(testProfiles(t), local.New("", nil))
}

func TestTaskTranscript(t *testing.T) {
	d := testDesktop(t)
	task := protocol.Task{ID: "tsk_1", Agent: "coder", SessionID: "ses_1", State: "running", Title: "Fix the bug", Prompt: "Fix the bug", CreatedAt: time.Now()}
	tool := &ir.ToolCall{Name: "Bash", Class: ir.ToolShell, Input: json.RawMessage(`{"command":"go test ./..."}`), Output: "ok"}
	d.rem.Seed(remote.Snapshot{
		Tasks: []protocol.Task{task},
		Sessions: map[string]remote.Session{"ses_1": {
			Events: []ir.Event{
				{Seq: 1, Type: ir.TurnStarted, Turn: &ir.Turn{Cause: ir.CauseInput}},
				{Seq: 2, Type: ir.ItemCompleted, Item: &ir.Item{ID: "t1", Kind: ir.ItemToolCall, Status: ir.StatusCompleted, Tool: tool}},
			},
			Live: map[string]remote.Live{"a1": {Kind: "text", Text: "Fixed"}},
		}},
	})

	d.page, d.taskSel = pageTasks, "tsk_1"
	tt := ui.NewTester(d.view, 1240, 820)
	for _, want := range []string{"coder", "Fix the bug", "1 tool used", "Fixed"} {
		if !tt.HasText(want) {
			t.Fatalf("tasks page lacks %q: %q", want, tt.Texts())
		}
	}
	if tt.HasText("go test ./...") {
		t.Fatal("a closed group shows its steps")
	}
	tt.Click("1 tool used")
	tt.Advance(time.Second)
	if !tt.HasText("go test ./...") || !tt.HasText("Ran") {
		t.Fatalf("an open group lacks its steps: %q", tt.Texts())
	}

	task.State, task.Result = "done", "All tests pass."
	d.rem.UpsertTask(task)
	if d.countTasks(func(j protocol.Task) bool { return j.State.Active() }) != 0 || len(d.rem.Tasks()) != 1 {
		t.Fatalf("tasks = %+v", d.rem.Tasks())
	}
}

func TestActions(t *testing.T) {
	d := testDesktop(t)
	for _, p := range navPages {
		d.run(p.action)
		if d.page != p.id {
			t.Fatalf("%s opened %q", p.action, d.page)
		}
	}
	d.run("settings.open")
	if d.page != pageSettings {
		t.Fatalf("settings.open opened %q", d.page)
	}
	d.run("sidebar.toggle")
	if !d.look.SidebarHidden {
		t.Fatal("sidebar did not hide")
	}
	tt := ui.NewTester(d.view, 1240, 820)
	tt.Advance(time.Second)
	if !tt.HasText("Server URL") {
		t.Fatalf("settings page not shown: %q", tt.Texts())
	}
	if tt.HasText("Machines") {
		t.Fatal("sidebar still shows after it hid")
	}
}

func TestPrefsRoundTrip(t *testing.T) {
	st := testProfiles(t, profile.Profile{Name: "home", Server: "http://home"})
	path := t.TempDir() + "/app.json"
	d := newDesktop(st, local.New(path, noPost))
	if d.page != pageChat || d.look.SidebarWidth != defaultSidebar || d.grouping != defaultGrouping || d.look.Theme != theme.Default {
		t.Fatalf("defaults: page %q width %v grouping %q theme %q", d.page, d.look.SidebarWidth, d.grouping, d.look.Theme)
	}
	d.openTask("tsk_7")
	d.look.SidebarWidth, d.look.SidebarHidden = 300, true
	d.grouping, d.wf.view = "agent", viewRail
	d.setGroupClosed("agent:coder", true)
	d.quit()

	d2 := newDesktop(st, local.New(path, noPost))
	if d2.page != pageTasks || d2.taskSel != "tsk_7" || d2.look.SidebarWidth != 300 || !d2.look.SidebarHidden ||
		d2.grouping != "agent" || d2.wf.view != viewRail || !d2.groupClosed("agent:coder") {
		t.Fatalf("restored look %+v grouping %q view %q page %q task %q closed %v",
			d2.look, d2.grouping, d2.wf.view, d2.page, d2.taskSel, d2.closedGroups)
	}

	if err := st.Save(profile.Profile{Name: "home", Server: "http://moved"}, ""); err != nil {
		t.Fatal(err)
	}
	d3 := newDesktop(st, local.New(path, noPost))
	if d3.page != pageChat || d3.taskSel != "" || len(d3.closedGroups) != 0 || d3.look.SidebarWidth != 300 || d3.grouping != "agent" {
		t.Fatalf("after the server moved: page %q task %q closed %v width %v grouping %q",
			d3.page, d3.taskSel, d3.closedGroups, d3.look.SidebarWidth, d3.grouping)
	}
}

func TestProfileSwitch(t *testing.T) {
	home, work := profile.Profile{Name: "home", Server: "http://home"}, profile.Profile{Name: "work", Server: "http://work"}
	d := newDesktop(testProfiles(t, home, work), local.New("", nil))
	d.rem.Seed(remote.Snapshot{Tasks: []protocol.Task{
		{ID: "tsk_1", Agent: "coder", State: "done", Title: "One"},
		{ID: "tsk_2", Agent: "coder", State: "failed", Title: "Two"},
	}})
	d.openTask("tsk_1")
	d.inb.MarkUnread("tsk_2")
	d.setGroupClosed("project:", true)
	d.draft, d.pairCode, d.form.open, d.wf.args = "hello", "K7QM", true, "{}"
	d.look.SidebarHidden = true

	d.switchProfile(work.Name, work.Server)
	if d.page != pageChat || d.taskSel != "" || d.inb.Unread("tsk_2") || d.groupClosed("project:") {
		t.Fatalf("work: page %q task %q unread %v closed %v", d.page, d.taskSel, d.inb.IDs(), d.closedGroups)
	}
	if d.draft != "" || d.pairCode != "" || d.form.open || d.wf.args != "" || !d.look.SidebarHidden {
		t.Fatalf("work kept the state of home: draft %q code %q form %v args %q hidden %v",
			d.draft, d.pairCode, d.form.open, d.wf.args, d.look.SidebarHidden)
	}

	d.switchProfile(home.Name, home.Server)
	if d.page != pageTasks || d.taskSel != "tsk_1" || !d.inb.Unread("tsk_2") || !d.groupClosed("project:") {
		t.Fatalf("home: page %q task %q unread %v closed %v", d.page, d.taskSel, d.inb.IDs(), d.closedGroups)
	}

	d.connected(work, "", errors.New("keychain locked"))
	if name, _ := d.store.Profile(); name != work.Name || d.page != pageSettings || d.status != "keychain locked" ||
		d.rem.Loaded() || d.rem.Conn().State != remote.Disconnected {
		t.Fatalf("token error: profile %q page %q status %q loaded %v conn %+v", name, d.page, d.status, d.rem.Loaded(), d.rem.Conn())
	}
	d.switchProfile(home.Name, home.Server)
	if d.inb.SeenAt().IsZero() {
		t.Fatal("the switch did not save when home saw its tasks")
	}

	d.connected(profile.Profile{}, "", profile.ErrNoProfile)
	if name, _ := d.store.Profile(); name != "" || d.page != pageSettings || d.status != "" || d.inb.Unread("tsk_2") {
		t.Fatalf("no profile: profile %q page %q status %q unread %v", name, d.page, d.status, d.inb.IDs())
	}
}

func TestUnreadTasks(t *testing.T) {
	d := testDesktop(t)
	now := time.Now()
	a := protocol.Task{ID: "tsk_a", Agent: "coder", State: "running", Title: "Task A", CreatedAt: now}
	b := protocol.Task{ID: "tsk_b", Agent: "coder", State: "running", Title: "Task B", CreatedAt: now}
	d.rem.Seed(remote.Snapshot{Tasks: []protocol.Task{a, b}})
	d.openTask("tsk_a")

	a.State, b.State = "done", "failed"
	d.rem.UpsertTask(a)
	d.rem.UpsertTask(b)
	if d.inb.Unread("tsk_a") || !d.inb.Unread("tsk_b") {
		t.Fatalf("unread = %v, want only tsk_b", d.inb.IDs())
	}
	tt := ui.NewTester(d.view, 1240, 820)
	if !tt.HasText("Task B") || !tt.HasText("1") {
		t.Fatalf("sidebar lacks the unread task: %q", tt.Texts())
	}
	if err := tt.Click("1 failed"); err != nil {
		t.Fatal(err)
	}
	if d.taskSel != "tsk_b" || d.inb.Unread("tsk_b") {
		t.Fatalf("chip opened %q, unread %v", d.taskSel, d.inb.IDs())
	}
}

func TestTasksOverview(t *testing.T) {
	d := testDesktop(t)
	d.rem.Seed(remote.Snapshot{Tasks: []protocol.Task{{ID: "tsk_1", Agent: "coder", State: "queued", Title: "Write docs", CreatedAt: time.Now()}}})
	d.openTask("tsk_1")
	d.run("nav.tasks")
	if d.taskSel != "" || d.page != pageTasks {
		t.Fatalf("nav.tasks: page %q task %q", d.page, d.taskSel)
	}
	tt := ui.NewTester(d.view, 1240, 820)
	if !tt.HasText("1 task, 1 running") {
		t.Fatalf("overview not shown: %q", tt.Texts())
	}
}

func TestPalette(t *testing.T) {
	d := testDesktop(t)
	now := time.Now()
	d.rem.Seed(remote.Snapshot{Tasks: []protocol.Task{
		{ID: "tsk_2", Agent: "tester", State: "done", Title: "Run tests", CreatedAt: now},
		{ID: "tsk_1", Agent: "coder", State: "running", Title: "Add a README", CreatedAt: now},
	}})

	got := matches(d.paletteItems(), "rdme")
	if len(got) == 0 || got[0].title != "Add a README" {
		t.Fatalf("rdme matched %+v", got)
	}
	if got := matches(d.paletteItems(), "machines"); len(got) == 0 || got[0].title != "Machines" {
		t.Fatalf("machines matched %+v", got)
	}
	if got := matches(d.paletteItems(), "zzzq"); len(got) != 0 {
		t.Fatalf("zzzq matched %+v", got)
	}

	d.run("palette.open")
	tt := ui.NewTester(d.view, 1240, 820)
	if !tt.HasText("Tasks") || !tt.HasText("Actions") {
		t.Fatalf("palette groups missing: %q", tt.Texts())
	}
	tt.Type("run tests")
	tt.Key(0, ui.KeyEnter)
	if d.pal.open || d.page != pageTasks || d.taskSel != "tsk_2" {
		t.Fatalf("palette: open %v page %q task %q", d.pal.open, d.page, d.taskSel)
	}

	d.run("palette.open")
	tt.Frame()
	tt.Type("agents")
	tt.Key(0, ui.KeyEnter)
	if d.page != pageAgents {
		t.Fatalf("palette action opened %q", d.page)
	}
}

func TestConfirm(t *testing.T) {
	d := testDesktop(t)
	d.page = pageAgents
	d.rem.Seed(remote.Snapshot{Agents: []protocol.Agent{{ID: "a1", Name: "coder", Runtime: "claude", Machine: "mbp"}}})
	tt := ui.NewTester(d.view, 1240, 820)
	if err := tt.Click("Remove"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("Remove coder?") {
		t.Fatalf("no question: %q", tt.Texts())
	}
	if err := tt.Click("Cancel"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.HasText("Remove coder?") {
		t.Fatal("Cancel left the question open")
	}
}

type fakeNotes struct {
	shown []string
	count int
}

func (f *fakeNotes) notify(_, title, _ string) { f.shown = append(f.shown, title) }
func (f *fakeNotes) badge(n int)               { f.count = n }

func TestNotifications(t *testing.T) {
	d := testDesktop(t)
	notes := &fakeNotes{}
	d.notes = notes
	now := time.Now()
	tasks := []protocol.Task{
		{ID: "j1", Agent: "coder", State: "running", Title: "One", CreatedAt: now},
		{ID: "j2", Agent: "tester", State: "running", Title: "Two", CreatedAt: now},
		{ID: "j3", Agent: "coder", State: "running", Title: "Three", CreatedAt: now},
	}
	d.rem.Seed(remote.Snapshot{Tasks: slices.Clone(tasks)})

	tasks[0].State = "done"
	d.rem.UpsertTask(tasks[0])
	d.setFocused(false)
	tasks[1].State, tasks[1].Error = "failed", "exit 1"
	d.rem.UpsertTask(tasks[1])
	tasks[2].State = "cancelled"
	d.rem.UpsertTask(tasks[2])

	if len(notes.shown) != 1 || notes.shown[0] != "tester failed" {
		t.Fatalf("notifications = %q", notes.shown)
	}
	if !d.inb.Unread("j1") || !d.inb.Unread("j2") || !d.inb.Unread("j3") {
		t.Fatalf("unread = %v", d.inb.IDs())
	}
	if notes.count != 1 {
		t.Fatalf("badge = %d, want 1", notes.count)
	}
	d.openTask("j2")
	if notes.count != 0 || d.inb.Unread("j2") {
		t.Fatalf("after reading: badge %d unread %v", notes.count, d.inb.IDs())
	}
}

func TestUnreadAcrossRestart(t *testing.T) {
	st := testProfiles(t, profile.Profile{Name: "home", Server: "http://home"})
	path := t.TempDir() + "/app.json"
	now := time.Now()

	d := newDesktop(st, local.New(path, noPost))
	d.rem.Seed(remote.Snapshot{Tasks: []protocol.Task{
		{ID: "old", State: "done", UpdatedAt: now.Add(-time.Hour)},
		{ID: "gone", State: "done", UpdatedAt: now.Add(-time.Hour)},
		{ID: "a", State: "running", UpdatedAt: now},
	}})
	d.inb.MarkUnread("old")
	d.inb.MarkUnread("gone")
	d.quit()

	d2 := newDesktop(st, local.New(path, noPost))
	if !d2.inb.Unread("old") || !d2.inb.Unread("gone") || d2.inb.SeenAt().IsZero() {
		t.Fatalf("before the first load: unread %v seen %v", d2.inb.IDs(), d2.inb.SeenAt())
	}
	d2.rem.Seed(remote.Snapshot{Tasks: []protocol.Task{
		{ID: "old", State: "done", UpdatedAt: now.Add(-time.Hour)},
		{ID: "a", State: "done", UpdatedAt: time.Now().Add(time.Minute)},
		{ID: "b", State: "running", UpdatedAt: now},
	}})
	if !d2.inb.Unread("old") || !d2.inb.Unread("a") || d2.inb.Unread("b") || d2.inb.Unread("gone") {
		t.Fatalf("after restart unread = %v", d2.inb.IDs())
	}

	d2.rem.UpsertTask(protocol.Task{ID: "b", State: "failed", UpdatedAt: time.Now().Add(2 * time.Minute)})
	if !d2.inb.Unread("b") {
		t.Fatalf("after the push unread = %v", d2.inb.IDs())
	}
}

func TestAgentsPage(t *testing.T) {
	d := testDesktop(t)
	d.page = pageAgents
	d.rem.Seed(remote.Snapshot{Agents: []protocol.Agent{
		{ID: "a1", Name: "coder", Runtime: "pi", Description: "Writes code"},
		{ID: "a2", Name: "solax", Runtime: "pi", Role: "super"},
	}})
	tt := ui.NewTester(d.view, 1240, 820)
	if !tt.HasText("Make it Solax") || tt.HasText("Add agent") {
		t.Fatalf("want coder's detail, got %q", tt.Texts())
	}
	if err := tt.Click("New agent"); err != nil {
		t.Fatal(err)
	}
	if !d.form.open || !tt.HasText("Add agent") {
		t.Fatalf("form did not open: %q", tt.Texts())
	}
	if err := tt.Click("Close"); err != nil {
		t.Fatal(err)
	}
	if d.form.open {
		t.Fatal("form did not close")
	}
	if err := tt.Click("solax"); err != nil {
		t.Fatal(err)
	}
	if d.agentSel != "solax" || tt.HasText("Make it Solax") {
		t.Fatalf("solax not shown: sel %q", d.agentSel)
	}
}

func TestProjectsPage(t *testing.T) {
	d := testDesktop(t)
	d.page = pageProjects
	snap := remote.Snapshot{
		Machines: []protocol.Machine{{ID: "mac_1", Name: "mbp", State: protocol.MachineApproved}},
		Projects: []protocol.Project{
			{ID: "prj_1", Name: "solax", Machine: "mbp", Path: "~/codes/solax", Description: "The server"},
			{ID: "prj_2", Name: "app", Machine: "mbp", Path: "~/src/app"},
		},
	}
	d.rem.Seed(snap)
	tt := ui.NewTester(d.view, 1240, 820)
	if !tt.HasText("~/codes/solax") || tt.HasText("Add project") {
		t.Fatalf("want the detail of solax, got %q", tt.Texts())
	}
	if err := tt.Click("Edit"); err != nil {
		t.Fatal(err)
	}
	f := d.pform
	if !f.open || f.editing != "prj_1" || f.Name != "solax" || f.Path != "~/codes/solax" || !tt.HasText("Edit project") {
		t.Fatalf("edit form = %+v: %q", f, tt.Texts())
	}
	if err := tt.Click("Cancel"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("New project"); err != nil {
		t.Fatal(err)
	}
	if !d.pform.open || d.pform.editing != "" || d.pform.Machine != "mbp" || !tt.HasText("Add project") {
		t.Fatalf("new form = %+v: %q", d.pform, tt.Texts())
	}
	if err := tt.Click("Close"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("app"); err != nil {
		t.Fatal(err)
	}
	if d.projectSel != "prj_2" || d.pform.open || !tt.HasText("~/src/app") {
		t.Fatalf("app not shown: sel %q", d.projectSel)
	}

	snap.Projects = append(snap.Projects, protocol.Project{ID: "prj_3", Name: "notes", Kind: "managed", Machine: "mbp", Path: "~/.solax/projects/notes"})
	d.rem.Seed(snap)
	d.projectSel = "prj_3"
	tt.Frame()
	if err := tt.Click("Edit"); err != nil {
		t.Fatal(err)
	}
	if !d.pform.managed || !tt.HasText("~/.solax/projects/notes") || tt.HasText("~/src/my-app") {
		t.Fatalf("managed edit form = %+v: %q", d.pform, tt.Texts())
	}
}

func TestProjectPatch(t *testing.T) {
	old := protocol.Project{Name: "solax", Path: "~/codes/solax", Description: "The server"}
	r := projectPatch(old, "solax", "~/src/solax", "The server")
	if r.Name != nil || r.Description != nil || r.Path == nil || *r.Path != "~/src/solax" {
		t.Fatalf("patch = %+v", r)
	}
	if r := projectPatch(old, old.Name, old.Path, old.Description); r != (protocol.UpdateProjectRequest{}) {
		t.Fatalf("no change gave %+v", r)
	}
}

func TestStepsWindowFollowsEnd(t *testing.T) {
	d := testDesktop(t)
	d.page, d.taskSel = pageTasks, "tsk_1"
	now := time.Now()
	evs := longSteps(now)
	seedSample(d, liveSession(evs))
	tt := ui.NewTester(d.view, 1000, 640)
	tt.Advance(time.Second)
	if !tt.HasText("solax task send tester step 8") || tt.HasText("solax task send tester step 0") {
		t.Fatalf("the window does not show the newest step: %q", tt.Texts())
	}
	add := func(id, cmd string) {
		evs = append(evs, done(uint64(len(evs)+1), ir.Item{ID: id, Kind: ir.ItemToolCall, Tool: shell(cmd)}, now))
		seedSample(d, liveSession(evs))
		tt.Frame()
		tt.Advance(time.Second)
	}
	add("t9", "echo newest")
	if r, ok := tt.Find("echo newest"); !ok || r.H == 0 {
		t.Fatalf("the window does not slide to a new step: %q", tt.Texts())
	}
	r, _ := tt.Find("echo newest")
	tt.Scroll(r.X, r.Y, 0, -400)
	tt.Advance(time.Second)
	add("t10", "echo hidden")
	if tt.HasText("echo hidden") {
		t.Fatalf("the window follows the end after the user scrolled up")
	}
}

func TestEventCardsOpen(t *testing.T) {
	d := testDesktop(t)
	d.page = pageChat
	seedSample(d, func(s *remote.Snapshot) {
		s.Messages = append(s.Messages,
			protocol.Message{ID: "e1", Seq: 10, Author: protocol.Author{Kind: "system"}, Text: "[task tsk_3] agent coder: done"},
			protocol.Message{ID: "e2", Seq: 11, Author: protocol.Author{Kind: "system"}, Text: "[workflow wfl_1] fix-until-pass: asks: Ship it?"})
	})
	tt := ui.NewTester(d.view, 1000, 900)
	tt.Advance(time.Second)
	if !tt.HasText("Answer") || !tt.HasText("You are doing a README pass") {
		t.Fatalf("the cards lack their lines: %q", tt.Texts())
	}
	if err := tt.Click("Answer"); err != nil || d.page != pageWorkflows || d.wf.sel != "wfl_1" {
		t.Fatalf("the workflow card opens %v %q", d.page, d.wf.sel)
	}
	d.page = pageChat
	tt.Frame()
	if err := tt.Click("You are doing a README pass"); err != nil || d.page != pageTasks || d.taskSel != "tsk_3" {
		t.Fatalf("the task card opens %v %q", d.page, d.taskSel)
	}
}
