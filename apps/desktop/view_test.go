package main

import (
	"errors"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/actions"
	"github.com/austiecodes/solax/apps/desktop/internal/data/local"
	"github.com/austiecodes/solax/apps/desktop/internal/data/profile"
	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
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

func mustClick(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	if err := tt.Click(label); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
}

func testDesktop(t *testing.T) *desktop {
	t.Helper()
	return newDesktop(testProfiles(t), local.New("", nil))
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
	if d.sh.Location() != route.Chat() || d.wf.view != "" {
		t.Fatalf("defaults: location %q view %q", d.sh.Location(), d.wf.view)
	}
	seedSample(d, nil)
	tt := ui.NewTester(d.sh.View, 1240, 820)
	d.sh.Replace(route.Workflow("wfl_1"))
	tt.Frame()
	mustClick(t, tt, "Rail")
	d.sh.Replace(route.Task("tsk_7"))
	tt.Frame()
	if err := groupBy("By agent")(tt); err != nil {
		t.Fatal(err)
	}
	mustClick(t, tt, "coder")
	d.quit()

	d2 := newDesktop(st, local.New(path, noPost))
	seedSample(d2, nil)
	tt = ui.NewTester(d2.sh.View, 1240, 820)
	if d2.sh.Location() != route.Task("tsk_7") || d2.wf.view != viewRail || !tt.HasText("reviewer") || tt.HasText("Add a README to the repo") {
		t.Fatalf("restored location %q view %q: %q", d2.sh.Location(), d2.wf.view, tt.Texts())
	}

	if err := st.Save(profile.Profile{Name: "home", Server: "http://moved"}, ""); err != nil {
		t.Fatal(err)
	}
	d3 := newDesktop(st, local.New(path, noPost))
	seedSample(d3, nil)
	tt = ui.NewTester(d3.sh.View, 1240, 820)
	if d3.sh.Location() != route.Chat() || !tt.HasText("reviewer") || !tt.HasText("Add a README to the repo") {
		t.Fatalf("after the server moved: location %q: %q", d3.sh.Location(), tt.Texts())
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
	d.wf.args = "{}"

	d.switchProfile(work.Name, work.Server)
	tt.Frame()
	if d.sh.Location() != route.Chat() || d.inb.Unread("tsk_2") {
		t.Fatalf("work: location %q unread %v", d.sh.Location(), d.inb.IDs())
	}
	if d.wf.args != "" || d.wf.confirm == nil {
		t.Fatalf("work kept the state of home: args %q confirm %v", d.wf.args, d.wf.confirm)
	}

	d.switchProfile(home.Name, home.Server)
	tt.Frame()
	if d.sh.Location() != route.Task("tsk_1") || !d.inb.Unread("tsk_2") {
		t.Fatalf("home: location %q unread %v", d.sh.Location(), d.inb.IDs())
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

	const ask, more = "Message Solax", "Send more input to coder"
	open(route.Chat())
	click(ask)
	tt.Type("hello")
	if value(ask) != "hello" {
		t.Fatalf("chat draft = %q before the switch", value(ask))
	}
	open(route.Task("tsk_3"))
	click(more)
	tt.Type("more")
	click("app")
	tt.Frame()
	if value(more) != "more" || tt.HasText("Review the auth change") {
		t.Fatalf("follow-up draft %q before the switch: %q", value(more), tt.Texts())
	}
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
	open(route.Task("tsk_1"))
	click("Cancel task")
	d.sh.Run("palette.open")
	tt.Frame()
	if !tt.HasText("Cancel this task?") || !tt.HasText("Actions") {
		t.Fatalf("no dialogs before the switch: %q", tt.Texts())
	}

	if err := d.profiles.Use(work.Name); err != nil {
		t.Fatal(err)
	}
	d.switchProfile(work.Name, work.Server)
	tt.Frame()
	if tt.HasText("Cancel this task?") || tt.HasText("Actions") {
		t.Fatalf("a dialog stays open after the switch: %q", tt.Texts())
	}
	open(route.Chat())
	if value(ask) != "" || !tt.HasText("Review the auth change") {
		t.Fatalf("after the switch: draft %q: %q", value(ask), tt.Texts())
	}
	open(route.Task("tsk_3"))
	if value(more) != "" {
		t.Fatalf("follow-up draft = %q after the switch", value(more))
	}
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

func TestLauncher(t *testing.T) {
	d := sampleDesktop(t)
	tt := ui.NewTester(d.sh.View, 1240, 820)
	d.sh.Run("palette.open")
	tt.Frame()
	tt.Type("machines")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if d.sh.Location() != route.Machines() || tt.HasText("Actions") {
		t.Fatalf("the launcher opened %q: %q", d.sh.Location(), tt.Texts())
	}
	d.sh.Run("palette.open")
	tt.Frame()
	tt.Type("review auth")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if d.sh.Location() != route.Task("tsk_2") || d.inb.Unread("tsk_2") {
		t.Fatalf("the launcher opened %q, unread %v", d.sh.Location(), d.inb.IDs())
	}
	d.sh.Run("nav.back")
	tt.Frame()
	if d.sh.Location() != route.Machines() {
		t.Fatalf("the launcher replaced the page: back opened %q", d.sh.Location())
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
