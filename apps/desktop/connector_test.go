package main

import (
	"errors"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/local"
	"github.com/austiecodes/solax/apps/desktop/internal/data/profile"
	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/data/remote/remotetest"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestPrefsRoundTrip(t *testing.T) {
	st := testProfiles(t, profile.Profile{Name: "home", Server: "http://home"})
	path := t.TempDir() + "/app.json"
	cn := build(st, local.New(path, noPost), noLocal)
	if cn.sh.Location() != route.Chat {
		t.Fatalf("default location %q", cn.sh.Location())
	}
	seedSample(cn, nil)
	tt := ui.NewTester(cn.sh.View, 1360, 860)
	cn.sh.Replace(route.Workflow("wfl_1"))
	settle(tt)
	if !selectedTab(tt, locales.WorkflowGraph()) {
		t.Fatalf("the default run view is not the graph: %q", tt.Texts())
	}
	mustClick(t, tt, locales.WorkflowRail())
	cn.sh.Replace(route.Task("tsk_7"))
	settle(tt)
	mustClick(t, tt, "app")
	cn.quit()

	cn2 := build(st, local.New(path, noPost), noLocal)
	seedSample(cn2, nil)
	tt = ui.NewTester(cn2.sh.View, 1360, 860)
	if loc, shown := cn2.sh.Panel(); cn2.sh.Location() != route.ChatPath("cht_main") || loc != route.Task("tsk_7") || !shown || !tt.HasText("Review the auth change") || tt.HasText("Add a README to the repo") {
		t.Fatalf("restored %q beside %q: %q", loc, cn2.sh.Location(), tt.Texts())
	}
	cn2.sh.Open(route.Workflow("wfl_1"))
	settle(tt)
	if !selectedTab(tt, locales.WorkflowRail()) {
		t.Fatalf("the run view was not restored: %q", tt.Texts())
	}

	if err := st.Save(profile.Profile{Name: "home", Server: "http://moved"}, ""); err != nil {
		t.Fatal(err)
	}
	cn3 := build(st, local.New(path, noPost), noLocal)
	seedSample(cn3, nil)
	tt = ui.NewTester(cn3.sh.View, 1360, 860)
	if _, shown := cn3.sh.Panel(); cn3.sh.Location() != route.ChatPath("cht_main") || shown || !tt.HasText("Review the auth change") || !tt.HasText("Add a README to the repo") {
		t.Fatalf("after the server moved: location %q: %q", cn3.sh.Location(), tt.Texts())
	}
}

func TestProfileSwitch(t *testing.T) {
	home, work := profile.Profile{Name: "home", Server: "http://home"}, profile.Profile{Name: "work", Server: "http://work"}
	cn := build(testProfiles(t, home, work), local.New("", nil), noLocal)
	cn.rem.Seed(remote.Snapshot{Tasks: []protocol.Task{
		{ID: "tsk_1", Agent: "coder", State: "done", Title: "One"},
		{ID: "tsk_2", Agent: "coder", State: "failed", Title: "Two"},
	}})
	cn.sh.Replace(route.Workflows)
	tt := ui.NewTester(cn.sh.View, 1360, 860)
	cn.sh.Open(route.Task("tsk_1"))
	tt.Frame()
	cn.inb.MarkUnread("tsk_2")

	cn.switchProfile(work.Name, work.Server)
	tt.Frame()
	if loc, _ := cn.sh.Panel(); cn.sh.Location() != route.Chat || loc != "" || cn.inb.Unread("tsk_2") {
		t.Fatalf("work: %q beside %q, unread %v", loc, cn.sh.Location(), cn.inb.IDs())
	}

	cn.switchProfile(home.Name, home.Server)
	tt.Frame()
	if loc, _ := cn.sh.Panel(); cn.sh.Location() != route.Workflows || loc != route.Task("tsk_1") || !cn.inb.Unread("tsk_2") {
		t.Fatalf("home: %q beside %q, unread %v", loc, cn.sh.Location(), cn.inb.IDs())
	}
	cn.sh.Run("nav.back")
	tt.Frame()
	if cn.sh.Location() != route.Workflows {
		t.Fatalf("the switch kept the history of the last profile: back opened %q", cn.sh.Location())
	}

	cn.connected(work, "", errors.New("keychain locked"))
	tt.Frame()
	if name, _ := cn.store.Profile(); name != work.Name || cn.sh.Location() != route.Settings || !tt.HasText("keychain locked") ||
		cn.rem.Loaded() || cn.rem.Conn().State != remote.Disconnected {
		t.Fatalf("token error: profile %q location %q loaded %v conn %+v: %q", name, cn.sh.Location(), cn.rem.Loaded(), cn.rem.Conn(), tt.Texts())
	}
	cn.switchProfile(home.Name, home.Server)
	if cn.inb.SeenAt().IsZero() {
		t.Fatal("the switch did not save when home saw its tasks")
	}

	cn.connected(profile.Profile{}, "", profile.ErrNoProfile)
	tt.Frame()
	if name, _ := cn.store.Profile(); name != "" || cn.sh.Location() != route.Settings || tt.HasText("keychain locked") || cn.inb.Unread("tsk_2") {
		t.Fatalf("no profile: profile %q location %q unread %v: %q", name, cn.sh.Location(), cn.inb.IDs(), tt.Texts())
	}
}

func TestSwitchResetsPages(t *testing.T) {
	home, work := profile.Profile{Name: "home", Server: "http://home"}, profile.Profile{Name: "work", Server: "http://work"}
	cn := build(testProfiles(t, home, work), local.New("", nil), noLocal)
	seedSample(cn, nil)
	tt := ui.NewTester(cn.sh.View, 1360, 860)
	open := func(loc string) {
		t.Helper()
		cn.sh.Replace(loc)
		settle(tt)
	}
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	value := func(field string) string {
		t.Helper()
		a, ok := tt.AccessNamed(field)
		if !ok {
			t.Fatalf("no field %q: %q", field, tt.Texts())
		}
		return a.Value
	}
	textField := func(name string) ui.AccessInfo {
		t.Helper()
		a, ok := tt.AccessByRole(ui.RoleTextField, name)
		if !ok {
			t.Fatalf("no text field %q: %q", name, tt.Texts())
		}
		return a
	}
	const agentName, projectName = "coder", "my-app"
	const code, url, args = "K7QM-2XRP", "http://127.0.0.1:8740", "goal"

	ask, more := locales.ChatPlaceholder(), locales.TaskFollowUp("coder")
	open(route.Chat)
	click(ask)
	tt.Type("hello")
	if value(ask) != "hello" {
		t.Fatalf("chat draft = %q before the switch", value(ask))
	}
	open(route.Task("tsk_3"))
	click(more)
	tt.Type("more")
	click("solax")
	tt.Frame()
	if value(more) != "more" || tt.HasText("update-and-review") {
		t.Fatalf("follow-up draft %q before the switch: %q", value(more), tt.Texts())
	}
	open(route.Workflow("fix-until-pass"))
	tt.Scroll(ui.Point{X: 1100, Y: 200}, 0, 600)
	tt.Frame()
	tt.ClickAt(textField(args).Bounds.Center())
	tt.Type("add tests")
	open(route.NewAgent)
	tt.ClickAt(textField(agentName).Bounds.Center())
	tt.Type("writer")
	open(route.NewProject)
	tt.ClickAt(textField(projectName).Bounds.Center())
	tt.Type("api")
	open(route.Machines)
	click(code)
	tt.Type("ABCD")
	open(route.Settings)
	if value("local") != home.Name || value(url) != home.Server {
		t.Fatalf("settings show %q at %q, want the active profile", value("local"), value(url))
	}
	click(url)
	tt.Type("/x")
	open(route.NewAgent)
	if got := textField(agentName).Value; got != "writer" {
		t.Fatalf("new agent name = %q before the switch", got)
	}
	open(route.NewProject)
	if got := textField(projectName).Value; got != "api" {
		t.Fatalf("new project name = %q before the switch", got)
	}
	open(route.Machines)
	if value(code) != "ABCD" {
		t.Fatalf("pair code = %q before the switch", value(code))
	}
	open(route.Workflow("fix-until-pass"))
	if got := textField(args).Value; got != "add tests" {
		t.Fatalf("workflow arguments = %q before the switch", got)
	}
	open(route.Workflow("wfl_1"))
	click(locales.WorkflowCancel())
	cn.sh.Run("palette.open")
	tt.Frame()
	if !tt.HasText(locales.WorkflowCancelQuestion()) || !tt.HasText(locales.PaletteActions()) {
		t.Fatalf("no dialogs before the switch: %q", tt.Texts())
	}

	if err := cn.profiles.Use(work.Name); err != nil {
		t.Fatal(err)
	}
	cn.switchProfile(work.Name, work.Server)
	tt.Frame()
	if tt.HasText(locales.WorkflowCancelQuestion()) || tt.HasText(locales.PaletteActions()) {
		t.Fatalf("a dialog stays open after the switch: %q", tt.Texts())
	}
	open(route.Chat)
	if value(ask) != "" || !tt.HasText("Add a README to the repo") {
		t.Fatalf("after the switch: draft %q: %q", value(ask), tt.Texts())
	}
	open(route.Task("tsk_3"))
	if value(more) != "" {
		t.Fatalf("follow-up draft = %q after the switch", value(more))
	}
	open(route.NewAgent)
	if got := textField(agentName).Value; got != "" {
		t.Fatalf("new agent name = %q after the switch", got)
	}
	open(route.NewProject)
	if got := textField(projectName).Value; got != "" {
		t.Fatalf("new project name = %q after the switch", got)
	}
	open(route.Machines)
	if value(code) != "" {
		t.Fatalf("pair code = %q after the switch", value(code))
	}
	open(route.Workflow("fix-until-pass"))
	tt.Scroll(ui.Point{X: 1100, Y: 200}, 0, 600)
	tt.Frame()
	if got := textField(args).Value; got != "" {
		t.Fatalf("workflow arguments = %q after the switch", got)
	}
	open(route.Settings)
	if value("local") != work.Name || value(url) != work.Server {
		t.Fatalf("settings show %q at %q after the switch", value("local"), value(url))
	}
}

func TestUnreadAcrossRestart(t *testing.T) {
	st := testProfiles(t, profile.Profile{Name: "home", Server: "http://home"})
	path := t.TempDir() + "/app.json"
	now := time.Now()

	cn := build(st, local.New(path, noPost), noLocal)
	cn.rem.Seed(remote.Snapshot{Tasks: []protocol.Task{
		{ID: "old", State: "done", UpdatedAt: now.Add(-time.Hour)},
		{ID: "gone", State: "done", UpdatedAt: now.Add(-time.Hour)},
		{ID: "a", State: "running", UpdatedAt: now},
	}})
	cn.inb.MarkUnread("old")
	cn.inb.MarkUnread("gone")
	cn.quit()

	cn2 := build(st, local.New(path, noPost), noLocal)
	if !cn2.inb.Unread("old") || !cn2.inb.Unread("gone") || cn2.inb.SeenAt().IsZero() {
		t.Fatalf("before the first load: unread %v seen %v", cn2.inb.IDs(), cn2.inb.SeenAt())
	}
	cn2.rem.Seed(remote.Snapshot{Tasks: []protocol.Task{
		{ID: "old", State: "done", UpdatedAt: now.Add(-time.Hour)},
		{ID: "a", State: "done", UpdatedAt: time.Now().Add(time.Minute)},
		{ID: "b", State: "running", UpdatedAt: now},
	}})
	if !cn2.inb.Unread("old") || !cn2.inb.Unread("a") || cn2.inb.Unread("b") || cn2.inb.Unread("gone") {
		t.Fatalf("after restart unread = %v", cn2.inb.IDs())
	}

	cn2.rem.UpsertTask(protocol.Task{ID: "b", State: "failed", UpdatedAt: time.Now().Add(2 * time.Minute)})
	if !cn2.inb.Unread("b") {
		t.Fatalf("after the push unread = %v", cn2.inb.IDs())
	}
}

func TestAutoOpenPendingWorkflow(t *testing.T) {
	cn := sampleConnector(t)
	cn.sh.Replace(route.Chat)
	tt := ui.NewTester(cn.sh.View, 1360, 860)
	tt.Frame()

	now := time.Now()
	saved := remotetest.Snapshot(now).Items["fix-until-pass"].Saved
	pending := protocol.Workflow{
		ID:          "wfl_auto",
		Name:        saved.Name,
		Title:       saved.Name,
		RequestedBy: "super",
		State:       protocol.WorkflowPending,
		Source:      saved.Source,
		Meta:        saved.Meta,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	cn.rem.UpsertWorkflow(pending)
	tt.Advance(time.Second)
	tt.Frame()

	loc, shown := cn.sh.Panel()
	if !shown || loc != route.Workflow("wfl_auto") {
		t.Fatalf("panel after pending workflow push = (%q, %v), want (%q, true)", loc, shown, route.Workflow("wfl_auto"))
	}
	if !tt.HasText(locales.TagReview()) {
		t.Fatalf("sidebar missing Review tag for pending workflow: %q", tt.Texts())
	}
}
