package main

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/actions"
	"github.com/austiecodes/solax/apps/desktop/internal/data/local"
	"github.com/austiecodes/solax/apps/desktop/internal/data/profile"
	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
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

	d.sh.Replace(route.Task("tsk_1"))
	tt := ui.NewTester(d.sh.View, 1240, 820)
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

func TestActionsHaveHandlers(t *testing.T) {
	d := testDesktop(t)
	for _, a := range actions.All {
		if !d.sh.Handles(a.ID) {
			t.Errorf("action %s has no handler", a.ID)
		}
	}
}

func TestActions(t *testing.T) {
	d := testDesktop(t)
	for _, tc := range []struct{ id, loc string }{
		{"nav.tasks", route.Tasks()},
		{"nav.workflows", route.Workflows()},
		{"nav.agents", route.Agents()},
		{"nav.projects", route.Projects()},
		{"nav.machines", route.Machines()},
		{"nav.chat", route.Chat()},
		{"settings.open", route.Settings()},
	} {
		if !d.sh.Run(tc.id) || d.sh.Location() != tc.loc {
			t.Fatalf("%s opened %q", tc.id, d.sh.Location())
		}
	}
	d.sh.Run("sidebar.toggle")
	tt := ui.NewTester(d.sh.View, 1240, 820)
	tt.Advance(time.Second)
	if !tt.HasText("Server URL") {
		t.Fatalf("settings page not shown: %q", tt.Texts())
	}
	if tt.HasText("Machines") {
		t.Fatal("sidebar still shows after it hid")
	}
	d.sh.Run("nav.back")
	tt.Frame()
	if d.sh.Location() != route.Chat() || !tt.HasText("Solax is not set up") {
		t.Fatalf("nav.back opened %q: %q", d.sh.Location(), tt.Texts())
	}
}

func TestPrefsRoundTrip(t *testing.T) {
	st := testProfiles(t, profile.Profile{Name: "home", Server: "http://home"})
	path := t.TempDir() + "/app.json"
	d := newDesktop(st, local.New(path, noPost))
	if d.sh.Location() != route.Chat() || d.grouping != defaultGrouping {
		t.Fatalf("defaults: location %q grouping %q", d.sh.Location(), d.grouping)
	}
	d.sh.Replace(route.Task("tsk_7"))
	ui.NewTester(d.sh.View, 1240, 820)
	d.grouping, d.wf.view = "agent", viewRail
	d.setGroupClosed("agent:coder", true)
	d.quit()

	d2 := newDesktop(st, local.New(path, noPost))
	if d2.sh.Location() != route.Task("tsk_7") || d2.grouping != "agent" || d2.wf.view != viewRail || !d2.groupClosed("agent:coder") {
		t.Fatalf("restored location %q grouping %q view %q closed %v", d2.sh.Location(), d2.grouping, d2.wf.view, d2.closedGroups)
	}

	if err := st.Save(profile.Profile{Name: "home", Server: "http://moved"}, ""); err != nil {
		t.Fatal(err)
	}
	d3 := newDesktop(st, local.New(path, noPost))
	if d3.sh.Location() != route.Chat() || len(d3.closedGroups) != 0 || d3.grouping != "agent" {
		t.Fatalf("after the server moved: location %q closed %v grouping %q", d3.sh.Location(), d3.closedGroups, d3.grouping)
	}
}

func TestProfileSwitch(t *testing.T) {
	home, work := profile.Profile{Name: "home", Server: "http://home"}, profile.Profile{Name: "work", Server: "http://work"}
	d := newDesktop(testProfiles(t, home, work), local.New("", nil))
	d.rem.Seed(remote.Snapshot{Tasks: []protocol.Task{
		{ID: "tsk_1", Agent: "coder", State: "done", Title: "One"},
		{ID: "tsk_2", Agent: "coder", State: "failed", Title: "Two"},
	}})
	d.sh.Replace(route.Tasks())
	tt := ui.NewTester(d.sh.View, 1240, 820)
	d.sh.Push(route.Task("tsk_1"))
	tt.Frame()
	d.inb.MarkUnread("tsk_2")
	d.setGroupClosed("project:prj_9", true)
	d.draft, d.wf.args = "hello", "{}"

	d.switchProfile(work.Name, work.Server)
	tt.Frame()
	if d.sh.Location() != route.Chat() || d.inb.Unread("tsk_2") || d.groupClosed("project:prj_9") {
		t.Fatalf("work: location %q unread %v closed %v", d.sh.Location(), d.inb.IDs(), d.closedGroups)
	}
	if d.draft != "" || d.wf.args != "" {
		t.Fatalf("work kept the state of home: draft %q args %q", d.draft, d.wf.args)
	}

	d.switchProfile(home.Name, home.Server)
	tt.Frame()
	if d.sh.Location() != route.Task("tsk_1") || !d.inb.Unread("tsk_2") || !d.groupClosed("project:prj_9") {
		t.Fatalf("home: location %q unread %v closed %v", d.sh.Location(), d.inb.IDs(), d.closedGroups)
	}
	d.sh.Run("nav.back")
	tt.Frame()
	if d.sh.Location() != route.Task("tsk_1") {
		t.Fatalf("the switch kept the history of the last profile: back opened %q", d.sh.Location())
	}

	d.connected(work, "", errors.New("keychain locked"))
	tt.Frame()
	if name, _ := d.store.Profile(); name != work.Name || d.sh.Location() != route.Settings() || !tt.HasText("keychain locked") ||
		d.rem.Loaded() || d.rem.Conn().State != remote.Disconnected {
		t.Fatalf("token error: profile %q location %q loaded %v conn %+v: %q", name, d.sh.Location(), d.rem.Loaded(), d.rem.Conn(), tt.Texts())
	}
	d.switchProfile(home.Name, home.Server)
	if d.inb.SeenAt().IsZero() {
		t.Fatal("the switch did not save when home saw its tasks")
	}

	d.connected(profile.Profile{}, "", profile.ErrNoProfile)
	tt.Frame()
	if name, _ := d.store.Profile(); name != "" || d.sh.Location() != route.Settings() || tt.HasText("keychain locked") || d.inb.Unread("tsk_2") {
		t.Fatalf("no profile: profile %q location %q unread %v: %q", name, d.sh.Location(), d.inb.IDs(), tt.Texts())
	}
}

func TestSwitchResetsPages(t *testing.T) {
	home, work := profile.Profile{Name: "home", Server: "http://home"}, profile.Profile{Name: "work", Server: "http://work"}
	d := newDesktop(testProfiles(t, home, work), local.New("", nil))
	seedSample(d, nil)
	tt := ui.NewTester(d.sh.View, 1240, 820)
	open := func(loc string) {
		t.Helper()
		d.sh.Replace(loc)
		tt.Frame()
	}
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	value := func(field string) string {
		t.Helper()
		a, ok := tt.Access(field)
		if !ok {
			t.Fatalf("no field %q: %q", field, tt.Texts())
		}
		return a.Value
	}
	const code, url = "K7QM-2XRP", "http://127.0.0.1:8740"

	open(route.Agents())
	click("New agent")
	open(route.Projects())
	click("New project")
	open(route.Machines())
	click(code)
	tt.Type("ABCD")
	open(route.Settings())
	if value("local") != home.Name || value(url) != home.Server {
		t.Fatalf("settings show %q at %q, want the active profile", value("local"), value(url))
	}
	click(url)
	tt.Type("/x")
	open(route.Agents())
	if !tt.HasText("Add agent") {
		t.Fatalf("the agent form closed before the switch: %q", tt.Texts())
	}
	open(route.Machines())
	if value(code) != "ABCD" {
		t.Fatalf("pair code = %q before the switch", value(code))
	}

	if err := d.profiles.Use(work.Name); err != nil {
		t.Fatal(err)
	}
	d.switchProfile(work.Name, work.Server)
	open(route.Agents())
	if tt.HasText("Add agent") {
		t.Fatal("the agent form stays open after the switch")
	}
	open(route.Projects())
	if tt.HasText("Add project") {
		t.Fatal("the project form stays open after the switch")
	}
	open(route.Machines())
	if value(code) != "" {
		t.Fatalf("pair code = %q after the switch", value(code))
	}
	open(route.Settings())
	if value("local") != work.Name || value(url) != work.Server {
		t.Fatalf("settings show %q at %q after the switch", value("local"), value(url))
	}
}

func TestUnreadTasks(t *testing.T) {
	d := testDesktop(t)
	now := time.Now()
	a := protocol.Task{ID: "tsk_a", Agent: "coder", State: "running", Title: "Task A", CreatedAt: now}
	b := protocol.Task{ID: "tsk_b", Agent: "coder", State: "running", Title: "Task B", CreatedAt: now}
	d.rem.Seed(remote.Snapshot{Tasks: []protocol.Task{a, b}})
	d.sh.Push(route.Task("tsk_a"))

	a.State, b.State = "done", "failed"
	d.rem.UpsertTask(a)
	d.rem.UpsertTask(b)
	if d.inb.Unread("tsk_a") || !d.inb.Unread("tsk_b") {
		t.Fatalf("unread = %v, want only tsk_b", d.inb.IDs())
	}
	tt := ui.NewTester(d.sh.View, 1240, 820)
	if !tt.HasText("Task B") || !tt.HasText("1") {
		t.Fatalf("sidebar lacks the unread task: %q", tt.Texts())
	}
	if err := tt.Click("1 failed"); err != nil {
		t.Fatal(err)
	}
	if d.sh.Location() != route.Task("tsk_b") || d.inb.Unread("tsk_b") {
		t.Fatalf("chip opened %q, unread %v", d.sh.Location(), d.inb.IDs())
	}
	d.sh.Run("nav.back")
	tt.Frame()
	if d.sh.Location() != route.Chat() {
		t.Fatalf("the chip pushed a second task: back opened %q", d.sh.Location())
	}
}

func TestTasksOverview(t *testing.T) {
	d := testDesktop(t)
	d.rem.Seed(remote.Snapshot{Tasks: []protocol.Task{{ID: "tsk_1", Agent: "coder", State: "queued", Title: "Write docs", CreatedAt: time.Now()}}})
	d.sh.Replace(route.Task("tsk_1"))
	d.sh.Run("nav.tasks")
	if d.sh.Location() != route.Tasks() {
		t.Fatalf("nav.tasks opened %q", d.sh.Location())
	}
	tt := ui.NewTester(d.sh.View, 1240, 820)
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

	d.sh.Run("palette.open")
	tt := ui.NewTester(d.sh.View, 1240, 820)
	if !tt.HasText("Tasks") || !tt.HasText("Actions") {
		t.Fatalf("palette groups missing: %q", tt.Texts())
	}
	tt.Type("run tests")
	tt.Key(0, ui.KeyEnter)
	if d.pal.open || d.sh.Location() != route.Task("tsk_2") {
		t.Fatalf("palette: open %v location %q", d.pal.open, d.sh.Location())
	}

	d.sh.Run("palette.open")
	tt.Frame()
	tt.Type("agents")
	tt.Key(0, ui.KeyEnter)
	if d.sh.Location() != route.Agents() {
		t.Fatalf("palette action opened %q", d.sh.Location())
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

func TestMissingTask(t *testing.T) {
	d := sampleDesktop(t)
	d.sh.Replace(route.Tasks())
	tt := ui.NewTester(d.sh.View, 1240, 820)
	d.sh.Push(route.Task("tsk_gone"))
	tt.Frame()
	if !tt.HasText("Task not found") || !tt.HasText("tsk_gone") {
		t.Fatalf("no not-found page: %q", tt.Texts())
	}
	if err := tt.Click("All tasks"); err != nil {
		t.Fatal(err)
	}
	if d.sh.Location() != route.Tasks() || !tt.HasText("3 tasks, 1 running") {
		t.Fatalf("All tasks opened %q: %q", d.sh.Location(), tt.Texts())
	}
	d.sh.Run("nav.back")
	tt.Frame()
	if d.sh.Location() != route.Tasks() {
		t.Fatalf("All tasks pushed: back opened %q", d.sh.Location())
	}
}

func TestOfflineTask(t *testing.T) {
	d := testDesktop(t)
	d.sh.Replace(route.Task("tsk_1"))
	tt := ui.NewTester(d.sh.View, 1240, 820)
	if !tt.HasText("Cannot reach the server") || tt.HasText("Loading…") {
		t.Fatalf("no offline page: %q", tt.Texts())
	}
	if err := tt.Click("Open Settings"); err != nil {
		t.Fatal(err)
	}
	if d.sh.Location() != route.Settings() {
		t.Fatalf("Open Settings opened %q", d.sh.Location())
	}
}

func TestStepsWindowFollowsEnd(t *testing.T) {
	d := testDesktop(t)
	d.sh.Replace(route.Task("tsk_1"))
	now := time.Now()
	evs := longSteps(now)
	seedSample(d, liveSession(evs))
	tt := ui.NewTester(d.sh.View, 1000, 640)
	tt.Advance(time.Second)
	if !tt.HasText("solax task send tester step 8") || tt.HasText("solax task send tester step 0") {
		t.Fatalf("the window does not show the newest step: %q", tt.Texts())
	}
	add := func(id, cmd string) {
		evs = append(evs, done(uint64(len(evs)+1), ir.Item{ID: id, Kind: ir.ItemToolCall, Tool: bash(cmd)}, now))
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
	seedSample(d, func(s *remote.Snapshot) {
		s.Messages = append(s.Messages,
			protocol.Message{ID: "e1", Seq: 10, Author: protocol.Author{Kind: "system"}, Text: "[task tsk_3] agent coder: done"},
			protocol.Message{ID: "e2", Seq: 11, Author: protocol.Author{Kind: "system"}, Text: "[workflow wfl_1] fix-until-pass: asks: Ship it?"})
	})
	tt := ui.NewTester(d.sh.View, 1000, 900)
	tt.Advance(time.Second)
	if !tt.HasText("Answer") || !tt.HasText("You are doing a README pass") {
		t.Fatalf("the cards lack their lines: %q", tt.Texts())
	}
	if err := tt.Click("Answer"); err != nil || d.sh.Location() != route.Workflow("wfl_1") {
		t.Fatalf("the workflow card opens %q: %v", d.sh.Location(), err)
	}
	d.sh.Run("nav.back")
	tt.Frame()
	if err := tt.Click("You are doing a README pass"); err != nil || d.sh.Location() != route.Task("tsk_3") {
		t.Fatalf("the task card opens %q: %v", d.sh.Location(), err)
	}
}
