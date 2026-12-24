package shell

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/actions"
	"github.com/austiecodes/solax/apps/desktop/internal/data/inbox"
	"github.com/austiecodes/solax/apps/desktop/internal/data/local"
	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/text"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/protocol"
)

var testLocale atomic.Pointer[string]

func TestMain(m *testing.M) {
	setTestLocale("en")
	i18n.SetLocaleFunc(func() string { return *testLocale.Load() })
	os.Exit(m.Run())
}

func setTestLocale(tag string) { testLocale.Store(&tag) }

func checkClean(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("static effects: %v", se)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("owned writes: %v", ow)
	}
}

func sample(title string) Page {
	return func(r *ui.Route) {
		r.Title(title)
		widget.Header(widget.PageSpec{Title: title})
		ui.Text("page " + r.Path())
	}
}

func newShell(store *local.Store) *Shell {
	rem := remote.New(func(fn func()) { fn() })
	s := New(rem, inbox.New(store), store)
	rem.OnTaskEnded, rem.OnRunStopped, rem.OnSynced, rem.OnChanged = s.TaskEnded, s.RunStopped, s.TasksSynced, s.DataChanged
	s.Add(Main, route.Home, sample("Home"))
	s.Add(Main, route.NewSession, sample("New session"))
	s.Add(Main, "/projects", sample("Projects"))
	s.Add(Main, "/chat/{id}", sample("Archived chat"))
	s.AddNav(NavItem{Path: route.Projects, Action: "nav.projects", Icon: icon.Folder})
	s.Add(Main, "/workflows", sample("Workflows"))
	s.AddNav(NavItem{Path: route.Workflows, Action: "nav.workflows", Icon: icon.Workflow})
	s.Add(Detail, "/workflows/{ref}", sample("Run"))
	s.Add(Detail, "/tasks/{id}", sample("Task"))
	s.Add(Main, "/settings", sample("Settings"))
	return s
}

func settle(tt *ui.Tester) {
	tt.Frame()
	tt.Advance(time.Second)
}

func profileStore() *local.Store {
	store := local.New("", nil)
	store.SetProfile("home", "http://home")
	return store
}

func TestRouteEdge(t *testing.T) {
	store := profileStore()
	s := newShell(store)
	var edges []string
	s.OnRoute(func(loc string) { edges = append(edges, loc) })
	tt := ui.NewTester(s.View, 1300, 700)
	tt.Frame()
	s.Open(route.Task("tsk_1"))
	settle(tt)
	if !tt.HasText("page /tasks/tsk_1") || !tt.HasText("page /home") || s.Location() != route.Home {
		t.Fatalf("the task did not open beside home: %q", tt.Texts())
	}
	if want := []string{route.Home}; !slices.Equal(edges, want) {
		t.Fatalf("edges = %q, want %q", edges, want)
	}
	again := newShell(store)
	if loc, shown := again.Panel(); again.Location() != route.Home || loc != route.Task("tsk_1") || !shown {
		t.Fatalf("a new shell opens %q and %q (%v)", again.Location(), loc, shown)
	}

	s.Open(route.Workflows)
	tt.Frame()
	if want := []string{route.Home, route.Workflows}; !slices.Equal(edges, want) || !tt.HasText("page /tasks/tsk_1") {
		t.Fatalf("edges = %q: %q", edges, tt.Texts())
	}

	s.ReportError("boom")
	tt.Frame()
	tt.Frame()
	if !tt.HasText("boom") {
		t.Fatalf("no banner: %q", tt.Texts())
	}
	s.Open(route.Settings)
	tt.Frame()
	if tt.HasText("boom") {
		t.Fatal("the banner stays after the route moved")
	}

	s.Replace(route.Projects)
	s.ReportError("locked")
	tt.Frame()
	if !tt.HasText("locked") {
		t.Fatalf("the edge to the error location cleared the banner: %q", tt.Texts())
	}
	s.Open(route.Task("tsk_2"))
	tt.Frame()
	if !tt.HasText("locked") {
		t.Fatalf("a panel change cleared the banner: %q", tt.Texts())
	}
	if err := tt.Click(locales.Dismiss()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.HasText("locked") {
		t.Fatal("Dismiss left the banner")
	}
	checkClean(t, tt)
}

func TestPanel(t *testing.T) {
	store := profileStore()
	sh := newShell(store)
	sh.Add(Detail, "/probe/{id}", func(r *ui.Route) {
		rt := widget.Router()
		widget.Header(widget.PageSpec{Title: "probe " + r.Param("id")})
		widget.Button("Open step", widget.PlainButton, false, func() {
			rt.Push("/probe/7")
		})
	})
	tt := ui.NewTester(sh.View, 1300, 700)
	if tt.HasText(text.Tip(locales.ShowPanel(), "panel.toggle")) || sh.Run("panel.toggle") && sh.panel.shown.Peek() {
		t.Fatalf("an empty panel can show: %q", tt.Texts())
	}

	sh.Open("/probe/1")
	settle(tt)
	if !tt.HasText("probe 1") {
		t.Fatalf("no panel: %q", tt.Texts())
	}
	if err := tt.Click("Open step"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if loc, _ := sh.Panel(); loc != "/probe/7" || sh.Location() != route.Home {
		t.Fatalf("the step opened %q, the middle shows %q", loc, sh.Location())
	}
	back := locales.ActionBack()
	if err := tt.Click(back); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if loc, _ := sh.Panel(); loc != "/probe/1" {
		t.Fatalf("back in the panel opened %q", loc)
	}

	sh.Open("/probe/2")
	tt.Frame()
	if sh.panel.router.Peek().CanGoBack() {
		t.Fatalf("a panel opened from outside keeps the history of the one before: %q", tt.Texts())
	}

	if err := tt.Click(locales.WidenPanel()); err != nil || !sh.panel.wide.Peek() {
		t.Fatalf("widen: %v", err)
	}
	settle(tt)
	if _, ok := tt.Find(locales.NarrowPanel()); !ok {
		t.Fatalf("a wide panel offers no way back: %q", tt.Texts())
	}
	if err := tt.Click(text.Tip(locales.ClosePanel(), "panel.toggle")); err != nil {
		t.Fatal(err)
	}
	settle(tt)
	if tt.HasText("probe 2") {
		t.Fatalf("the closed panel shows: %q", tt.Texts())
	}
	if loc, shown := sh.Panel(); shown || loc != "/probe/2" {
		t.Fatalf("after close: %q %v", loc, shown)
	}
	if err := tt.Click(text.Tip(locales.ShowPanel(), "panel.toggle")); err != nil {
		t.Fatal(err)
	}
	settle(tt)
	if !tt.HasText("probe 2") {
		t.Fatalf("show did not bring the panel back: %q", tt.Texts())
	}
	sh.Run("panel.toggle")
	settle(tt)
	if tt.HasText("probe 2") {
		t.Fatalf("the action did not hide the panel: %q", tt.Texts())
	}
	checkClean(t, tt)
}

func TestSwitchProfile(t *testing.T) {
	store := profileStore()
	s := newShell(store)
	var edges []string
	s.OnRoute(func(loc string) { edges = append(edges, loc) })
	tt := ui.NewTester(s.View, 1300, 700)
	s.Open(route.Workflows)
	s.Open(route.Task("tsk_1"))
	tt.Frame()
	s.ReportError("boom")
	tt.Frame()

	store.SetProfile("work", "http://work")
	s.SwitchProfile()
	tt.Frame()
	if loc, shown := s.Panel(); tt.HasText("boom") || shown || loc != "" || s.Location() != route.Home {
		t.Fatalf("work opened %q and %q: %q", s.Location(), loc, tt.Texts())
	}
	store.SetProfile("home", "http://home")
	s.SwitchProfile()
	tt.Frame()
	if loc, _ := s.Panel(); s.Location() != route.Workflows || loc != route.Task("tsk_1") {
		t.Fatalf("home opened %q and %q", s.Location(), loc)
	}
	s.Run("nav.back")
	tt.Key(0, ui.KeyBack)
	tt.Frame()
	if s.Location() != route.Workflows {
		t.Fatalf("the switch kept the history: back opened %q", s.Location())
	}
}

func TestUnmatchedPath(t *testing.T) {
	sh := newShell(profileStore())
	sh.main.Peek().Replace("/nowhere")
	tt := ui.NewTester(sh.View, 1300, 700)
	tt.Frame()
	if sh.Location() != route.Home || !tt.HasText("page /home") {
		t.Fatalf("an unknown path opened %q: %q", sh.Location(), tt.Texts())
	}

	sh.main.Peek().Push(route.Task("tsk_1"))
	settle(tt)
	if loc, shown := sh.Panel(); sh.Location() != route.Home || loc != route.Task("tsk_1") || !shown {
		t.Fatalf("a panel path in the middle: %q and %q (%v)", sh.Location(), loc, shown)
	}

	sh.panel.router.Peek().Push(route.Settings)
	settle(tt)
	if loc, shown := sh.Panel(); sh.Location() != route.Settings || shown || loc != "" {
		t.Fatalf("a middle path in the panel: %q and %q (%v)", sh.Location(), loc, shown)
	}
	checkClean(t, tt)
}

func TestRestoreHomeAndArchive(t *testing.T) {
	store := profileStore()
	archive := route.ChatPath("cht_old")
	store.WriteProfile(placeSection, place{Location: route.Chat, Tabs: []string{route.Chat, archive, route.Projects}})
	sh := newShell(store)
	if sh.Location() != route.Home || !slices.Equal(sh.Tabs(), []string{archive, route.Projects}) {
		t.Fatalf("restored location %q and tabs %q", sh.Location(), sh.Tabs())
	}
	sh.CloseTab(route.Projects)
	if !slices.Equal(sh.Tabs(), []string{archive}) {
		t.Fatalf("archive was not kept: %q", sh.Tabs())
	}
	sh.Open(archive)
	sh.CloseTab(archive)
	if sh.Location() != route.Home || len(sh.Tabs()) != 0 {
		t.Fatalf("closing the last tab opened %q with tabs %q", sh.Location(), sh.Tabs())
	}
}

func TestSingleDeduplicatedSettingsTab(t *testing.T) {
	sh := newShell(profileStore())
	tt := ui.NewTester(sh.View, 1300, 700)
	sh.Open(route.SettingsSection(route.SettingsAppearance))
	tt.Frame()
	sh.Open(route.SettingsSection(route.SettingsMachines))
	tt.Frame()
	if tabs := sh.Tabs(); len(tabs) != 1 || tabs[0] != route.SettingsSection(route.SettingsMachines) {
		t.Fatalf("settings tabs were duplicated: %q", tabs)
	}
	sh.CloseTab(route.Settings)
	tt.Frame()
	if sh.Location() != route.Home || len(sh.Tabs()) != 0 {
		t.Fatalf("closing settings tab left loc=%q tabs=%q", sh.Location(), sh.Tabs())
	}
}

func TestSettingsModalHandlerAndLegacyTabStrip(t *testing.T) {
	store := profileStore()
	// Persist legacy /settings location and tab to confirm SetSettingsHandler strips them cleanly.
	store.WriteProfile(placeSection, place{
		Location: route.Settings,
		Tabs:     []string{route.Settings, route.Projects},
	})
	sh := newShell(store)

	openSig := ui.NewSignal(false)
	var lastSection string
	sh.SetSettingsHandler(
		func(sec string) { lastSection = sec; openSig.Set(true) },
		func() { openSig.Set(!openSig.Peek()) },
		func() { openSig.Set(false) },
		openSig.Get,
	)

	if sh.Location() != route.Projects || !slices.Equal(sh.Tabs(), []string{route.Projects}) {
		t.Fatalf("legacy settings tab not stripped: loc=%q tabs=%q", sh.Location(), sh.Tabs())
	}

	tt := ui.NewTester(sh.View, 1300, 700)
	defer tt.Close()
	tt.Frame()

	// Opening /settings?section=machines routes to modal without changing location or tabs.
	sh.Open(route.SettingsSection(route.SettingsMachines))
	tt.Frame()
	if !openSig.Peek() || lastSection != route.SettingsMachines || sh.Location() != route.Projects || !slices.Equal(sh.Tabs(), []string{route.Projects}) {
		t.Fatalf("modal open state mismatch: open=%v sec=%q loc=%q tabs=%q", openSig.Peek(), lastSection, sh.Location(), sh.Tabs())
	}

	// Opening a non-settings route auto-closes the Settings modal.
	sh.Open(route.Workflows)
	tt.Frame()
	if openSig.Peek() || sh.Location() != route.Workflows {
		t.Fatalf("opening non-settings route did not auto-close modal: open=%v loc=%q", openSig.Peek(), sh.Location())
	}

	// settings.open toggles the modal on and off.
	sh.Run("settings.open")
	tt.Frame()
	if !openSig.Peek() {
		t.Fatal("settings.open did not open modal")
	}
	sh.Run("settings.open")
	tt.Frame()
	if openSig.Peek() {
		t.Fatal("second settings.open did not toggle modal closed")
	}

	checkClean(t, tt)
}

func TestNewSessionTabReplacesInPlace(t *testing.T) {
	sh := newShell(profileStore())
	tt := ui.NewTester(sh.View, 1300, 700)
	sh.Open(route.NewSessionIn("prj_1"))
	tt.Frame()
	sh.Open(route.NewSessionIn("prj_2"))
	tt.Frame()
	if tabs := sh.Tabs(); len(tabs) != 1 || tabs[0] != route.NewSessionIn("prj_2") {
		t.Fatalf("new-session tabs were duplicated: %q", tabs)
	}
	sh.OpenSession("tsk_42")
	tt.Frame()
	if sh.Location() != route.Task("tsk_42") || !slices.Equal(sh.Tabs(), []string{route.Task("tsk_42")}) {
		t.Fatalf("OpenSession did not replace draft tab in place: loc=%q tabs=%q", sh.Location(), sh.Tabs())
	}
}

func TestMatch(t *testing.T) {
	for _, tc := range []struct {
		pattern, path string
		want          bool
	}{
		{"/chat", "/chat", true},
		{"/chat", "/chat/", true},
		{"/chat", "/chats", false},
		{"/tasks/{id}", "/tasks/tsk_1", true},
		{"/tasks/{id}", "/tasks", false},
		{"/tasks/{id}", "/tasks/a/b", false},
		{"/workflows", "/workflows/wfl_1", false},
		{"/files/{path...}", "/files", true},
		{"/files/{path...}", "/files/a/b", true},
		{"/files/{path...}", "/other", false},
	} {
		if got := match(tc.pattern, tc.path); got != tc.want {
			t.Errorf("match(%q, %q) = %v", tc.pattern, tc.path, got)
		}
	}
	s := newShell(profileStore())
	if s.paneOf(route.Task("tsk_1")) != Detail || s.paneOf(route.Workflows+"?x=1") != Main || s.paneOf(route.Workflow("wfl_1")) != Detail {
		t.Fatal("paneOf picks the wrong pane")
	}
}

func TestSections(t *testing.T) {
	sh := newShell(profileStore())
	sh.AddSection(func(shown func(string) bool) {
		ui.Text(func() string { return fmt.Sprintf("task %v", shown(route.Task("tsk_1"))) })
		ui.Text(func() string { return fmt.Sprintf("chat %v", shown(route.Home)) })
	})
	sh.AddSection(func(_ func(string) bool) { ui.Text("two") })
	tt := ui.NewTester(sh.View, 1300, 700)
	if !tt.HasText("task false") || !tt.HasText("chat true") || !tt.HasText("two") {
		t.Fatalf("sections: %q", tt.Texts())
	}
	sh.Open(route.Task("tsk_1"))
	settle(tt)
	if !tt.HasText("task true") || !tt.HasText("chat true") {
		t.Fatalf("the section does not see the panel and the main page: %q", tt.Texts())
	}
	sh.Run("panel.toggle")
	settle(tt)
	if !tt.HasText("task false") || !tt.HasText("chat true") {
		t.Fatalf("a hidden panel still counts: %q", tt.Texts())
	}
	checkClean(t, tt)
}

func TestMenuGroups(t *testing.T) {
	s := newShell(profileStore())
	for menu, ids := range map[string][]string{
		actions.MenuApp:  {"settings.open"},
		actions.MenuGo:   {"palette.open", "session.new", "nav.home", "", "nav.back", "nav.forward"},
		actions.MenuView: {"sidebar.toggle", "panel.toggle", "files.toggle", "changes.toggle", "tab.close", "theme.toggle", "data.reload"},
	} {
		var got, want []string
		for _, it := range s.items(menu) {
			if it.Type == mygo.MenuItemSeparator {
				got = append(got, "-")
				continue
			}
			got = append(got, it.Label)
		}
		for _, id := range ids {
			if id == "" {
				want = append(want, "-")
				continue
			}
			want = append(want, text.ActionTitle(id))
		}
		if !slices.Equal(got, want) {
			t.Errorf("menu %s = %q, want %q", menu, got, want)
		}
	}
}

func TestBackForward(t *testing.T) {
	s := newShell(profileStore())
	tt := ui.NewTester(s.View, 1300, 700)
	if !s.Run("nav.workflows") || s.Run("no.such") {
		t.Fatal("Run reports the wrong handlers")
	}
	tt.Frame()
	if err := tt.Click(locales.NavProjects()); err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		do   func()
		want string
	}{
		{func() { s.Run("nav.back") }, route.Workflows},
		{func() { s.Run("nav.back") }, route.Home},
		{func() { s.Run("nav.forward") }, route.Workflows},
		{func() { tt.Key(0, ui.KeyForward) }, route.Projects},
		{func() { tt.Key(0, ui.KeyBack) }, route.Workflows},
	} {
		step.do()
		tt.Frame()
		if s.Location() != step.want || !tt.HasText("page "+step.want) {
			t.Fatalf("at %q, want %q: %q", s.Location(), step.want, tt.Texts())
		}
	}
}

func TestNotifications(t *testing.T) {
	s := newShell(profileStore())
	var shown []string
	badge := -1
	var locs []string
	s.sendNote = func(loc, title, _ string) { shown, locs = append(shown, title), append(locs, loc) }
	s.setBadge = func(n int) { badge = n }
	now := time.Now()
	tasks := []protocol.Task{
		{ID: "j1", TargetKind: protocol.TargetBot, Bot: "coder", State: "running", Title: "One", CreatedAt: now},
		{ID: "j2", TargetKind: protocol.TargetBot, Bot: "tester", State: "running", Title: "Two", CreatedAt: now},
		{ID: "j3", TargetKind: protocol.TargetBot, Bot: "coder", State: "running", Title: "Three", CreatedAt: now},
	}
	s.rem.Seed(remote.Snapshot{Tasks: slices.Clone(tasks)})

	tasks[0].State = "done"
	s.rem.UpsertTask(tasks[0])
	s.setFocused(false)
	tasks[1].State, tasks[1].Error = "failed", "exit 1"
	s.rem.UpsertTask(tasks[1])
	tasks[2].State = "cancelled"
	s.rem.UpsertTask(tasks[2])
	if len(shown) != 1 || shown[0] != locales.NotifyFailed("tester") {
		t.Fatalf("notifications = %q", shown)
	}
	if !s.inb.Unread("j1") || !s.inb.Unread("j2") || !s.inb.Unread("j3") || badge != 1 {
		t.Fatalf("unread %v badge %d", s.inb.IDs(), badge)
	}

	tt := ui.NewTester(s.View, 1300, 700)
	s.Open(route.Task("j2"))
	tt.Frame()
	if !s.inb.Unread("j2") || badge != 1 {
		t.Fatalf("a blurred window read j2: unread %v badge %d", s.inb.IDs(), badge)
	}
	s.setFocused(true)
	if s.inb.Unread("j2") || badge != 0 {
		t.Fatalf("focus did not read j2: unread %v badge %d", s.inb.IDs(), badge)
	}
	s.Open(route.Task("j1"))
	tt.Frame()
	if s.inb.Unread("j1") {
		t.Fatalf("the route edge did not read j1: unread %v", s.inb.IDs())
	}

	tasks[2].State = "failed"
	s.rem.UpsertTask(tasks[2])
	s.setFocused(false)
	s.rem.UpsertTask(protocol.Task{ID: "j4", TargetKind: protocol.TargetBot, Bot: "coder", State: "running", WorkflowID: "w1", CreatedAt: now})
	s.rem.UpsertTask(protocol.Task{ID: "j4", TargetKind: protocol.TargetBot, Bot: "coder", State: "failed", WorkflowID: "w1", CreatedAt: now, UpdatedAt: now.Add(time.Second)})
	if len(shown) != 1 || locs[0] != route.Task("j2") || s.inb.Unread("j4") {
		t.Fatalf("a focused window notified: %q at %q", shown, locs)
	}
}

func TestRunNotifications(t *testing.T) {
	s := newShell(profileStore())
	var shown, locs []string
	badge := -1
	s.sendNote = func(loc, title, _ string) { shown, locs = append(shown, title), append(locs, loc) }
	s.setBadge = func(n int) { badge = n }
	runs := []protocol.Workflow{
		{ID: "w1", Title: "fix-until-pass", State: "running"},
		{ID: "w2", Title: "release", State: "running"},
		{ID: "w3", Title: "docs", State: "running"},
	}
	s.rem.Seed(remote.Snapshot{Workflows: protocol.WorkflowList{Runs: slices.Clone(runs)}})
	s.setFocused(false)
	runs[0].State = "waiting"
	s.rem.UpsertWorkflow(runs[0])
	runs[1].State, runs[1].Error = "failed", "exit 1"
	s.rem.UpsertWorkflow(runs[1])
	runs[2].State = "cancelled"
	s.rem.UpsertWorkflow(runs[2])
	if want := []string{locales.NotifyRunAsks(), locales.NotifyRunFailed()}; !slices.Equal(shown, want) {
		t.Fatalf("notifications = %q, want %q", shown, want)
	}
	if locs[0] != route.Workflow("w1") || badge != 2 || !s.inb.Unread("w2") || !s.inb.Unread("w3") {
		t.Fatalf("locs %q badge %d unread %v", locs, badge, s.inb.IDs())
	}

	tt := ui.NewTester(s.View, 1300, 700)
	s.setFocused(true)
	s.Open(route.Workflow("w2"))
	settle(tt)
	if s.inb.Unread("w2") || badge != 1 {
		t.Fatalf("opening w2 did not read it: unread %v badge %d", s.inb.IDs(), badge)
	}
	runs[0].State = "running"
	s.rem.UpsertWorkflow(runs[0])
	if badge != 0 {
		t.Fatalf("an answered run still counts: badge %d", badge)
	}

	s.rem.Seed(remote.Snapshot{Workflows: protocol.WorkflowList{Runs: runs[:2]}})
	s.TasksSynced(false)
	if s.inb.Unread("w3") {
		t.Fatalf("a gone run stays unread: %v", s.inb.IDs())
	}
}

func TestThemeSwitch(t *testing.T) {
	t.Cleanup(func() { theme.Set(theme.Default) })
	store := profileStore()
	store.Write(lookSection, look{Theme: "monochrome", Appearance: "dark", SidebarWidth: 310})
	sh := newShell(store)
	tt := ui.NewTester(sh.LookView, 640, 460)
	if !tt.HasText("GitHub") || theme.Name() != theme.GitHub {
		t.Fatalf("old theme did not fall back to GitHub: %v", tt.Texts())
	}
	for _, label := range []string{"GitHub", "VS Code Default"} {
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	got := loadLook(store)
	if theme.Name() != theme.VSCode || got.Theme != theme.VSCode || got.Appearance != "dark" || got.SidebarWidth != 310 {
		t.Fatalf("look after theme change = %+v", got)
	}
	checkClean(t, tt)
}

func TestFontSizeSetting(t *testing.T) {
	t.Cleanup(func() { theme.SetFontSize(theme.DefaultFontSize) })
	path := filepath.Join(t.TempDir(), "app.json")
	noPost := func(func()) {}
	store := local.New(path, noPost)
	sh := newShell(store)
	tt := ui.NewTester(sh.LookView, 640, 480)
	if !tt.HasText("12") || sh.look.FontSize != 12 {
		t.Fatalf("default font size = %d", sh.look.FontSize)
	}
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	click(locales.StepMore())
	click(locales.StepMore())
	if !tt.HasText("14") || theme.BaseFontSize() != 14 {
		t.Fatal("the new font size was not applied")
	}
	if err := store.Flush(); err != nil {
		t.Fatal(err)
	}
	if got := loadLook(local.New(path, noPost)).FontSize; got != 14 {
		t.Fatalf("saved font size = %d", got)
	}
	click(locales.StepLess())
	click(locales.StepLess())
	if theme.BaseFontSize() != 12 {
		t.Fatal("the font size did not decrease")
	}
	click(locales.StepLess())
	if theme.BaseFontSize() != theme.MinFontSize {
		t.Fatal("the minimum font size is not available")
	}
	for i := theme.MinFontSize; i < theme.MaxFontSize; i++ {
		click(locales.StepMore())
	}
	if theme.BaseFontSize() != theme.MaxFontSize {
		t.Fatal("the maximum font size is not available")
	}
	tt.Resize(280, 720)
	tt.Frame()
	help, hasHelp := tt.Find(locales.FontSizeHelp(theme.DefaultFontSize))
	reset, hasReset := tt.Find(locales.ResetFontSize())
	if !hasHelp || !hasReset || reset.Y < help.Y+help.H {
		t.Fatalf("narrow settings layout: help = %+v, reset = %+v", help, reset)
	}
	click(locales.ResetFontSize())
	if !tt.HasText("12") || theme.BaseFontSize() != 12 || loadLook(store).FontSize != 12 {
		t.Fatal("reset did not restore the default font size")
	}
	checkClean(t, tt)
}

func TestLookRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.json")
	noPost := func(func()) {}
	store := local.New(path, noPost)
	store.SetProfile("home", "http://home")
	s := newShell(store)
	if s.look.SidebarWidth != defaultSidebar || s.look.SidebarHidden || s.look.Theme != theme.Default || s.look.PanelWidth != defaultPanel {
		t.Fatalf("defaults = %+v", s.look)
	}
	s.Run("sidebar.toggle")
	s.look.SidebarWidth, s.look.PanelWidth = 300, 520
	s.saveLook()
	tt := ui.NewTester(s.View, 1300, 700)
	settle(tt)
	if tt.HasText(locales.NavWorkflows()) {
		t.Fatalf("the sidebar shows after it hid: %q", tt.Texts())
	}
	if err := store.Flush(); err != nil {
		t.Fatal(err)
	}

	again := local.New(path, noPost)
	again.SetProfile("work", "http://work")
	if l := newShell(again).look; l.SidebarWidth != 300 || !l.SidebarHidden || l.PanelWidth != 520 {
		t.Fatalf("restored look = %+v", l)
	}
}

func TestActivityBarViews(t *testing.T) {
	store := profileStore()
	sh := newShell(store)
	var selected int
	sh.AddSidebarView(SidebarView{
		ID:     "chats",
		Group:  RailWork,
		Action: "nav.chat",
		Path:   route.Projects,
		Icon:   icon.Chat,
		Badge:  func() Badge { return Badge{Count: 2, Mark: widget.MarkWarn} },
		View:   func(func(string) bool) { ui.Text("chats body") },
	})
	sh.AddSidebarView(SidebarView{
		ID:       "workflows",
		Group:    RailWork,
		Action:   "nav.workflows",
		Path:     route.Workflows,
		Icon:     icon.Workflow,
		OnSelect: func() { selected++ },
		View:     func(func(string) bool) { ui.Text("workflows body") },
	})
	sh.AddSidebarView(SidebarView{
		ID:     "bots",
		Group:  RailSetup,
		Action: "nav.bots",
		Path:   route.Bots,
		Icon:   icon.Bot,
		View:   func(func(string) bool) { ui.Text("bots body") },
	})
	sh.SetDefaultView("chats")

	tt := ui.NewTester(sh.View, 1300, 700)
	if !tt.HasText("chats body") || !tt.HasText("2") {
		t.Fatalf("default chats view missing: %q", tt.Texts())
	}
	if err := tt.Click(locales.NavWorkflows()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if sh.ActiveView() != "workflows" || selected != 1 || !tt.HasText("workflows body") {
		t.Fatalf("switching top icon view failed: active=%q selected=%d texts=%q", sh.ActiveView(), selected, tt.Texts())
	}
	sh.Run("sidebar.toggle")
	settle(tt)
	if !sh.sidebarHidden.Peek() || tt.HasText("workflows body") {
		t.Fatalf("sidebar.toggle did not collapse sidebar: %q", tt.Texts())
	}
	sh.Run("sidebar.toggle")
	settle(tt)
	if sh.sidebarHidden.Peek() || sh.ActiveView() != "workflows" || !tt.HasText("workflows body") {
		t.Fatalf("reopening sidebar failed: hidden=%v active=%q", sh.sidebarHidden.Peek(), sh.ActiveView())
	}
	checkClean(t, tt)
}

func TestEditorTabsAndPromote(t *testing.T) {
	store := profileStore()
	sh := newShell(store)
	sh.AddSidebarView(SidebarView{
		ID: "chats", Group: RailWork, Action: "nav.chat", Icon: icon.Chat,
		View: func(func(string) bool) { ui.Text("chats") },
	})
	sh.rem.Seed(remote.Snapshot{
		Tasks: []protocol.Task{{ID: "tsk_1", Number: 21, Title: "Add README", State: "running"}},
	})
	tt := ui.NewTester(sh.View, 1360, 860)
	tt.Frame()

	sh.Open(route.Workflows)
	tt.Frame()
	if want := []string{route.Workflows}; !slices.Equal(sh.Tabs(), want) {
		t.Fatalf("tabs = %q, want %q", sh.Tabs(), want)
	}

	sh.Open(route.Task("tsk_1"))
	settle(tt)
	if err := tt.Click(locales.PromoteToTab()); err != nil {
		t.Fatal(err)
	}
	settle(tt)
	if sh.Location() != route.Task("tsk_1") || !tt.HasText("page /tasks/tsk_1") {
		t.Fatalf("promote failed: loc=%q texts=%q", sh.Location(), tt.Texts())
	}
	if _, shown := sh.Panel(); shown {
		t.Fatal("right panel stayed open after promote")
	}
	if !slices.Contains(sh.Tabs(), route.Task("tsk_1")) {
		t.Fatalf("promoted task missing from tabs: %q", sh.Tabs())
	}

	sh.Run("tab.close")
	tt.Frame()
	if slices.Contains(sh.Tabs(), route.Task("tsk_1")) || sh.Location() != route.Workflows {
		t.Fatalf("after close tab: loc=%q tabs=%q", sh.Location(), sh.Tabs())
	}
	checkClean(t, tt)
}

func TestRightSidebarTaskInfoAndToggle(t *testing.T) {
	store := profileStore()
	sh := newShell(store)
	sh.AddSidebarView(SidebarView{
		ID: "chats", Group: RailWork, Action: "nav.chat", Icon: icon.Chat,
		View: func(func(string) bool) { ui.Text("chats") },
	})
	sh.rem.Seed(remote.Snapshot{
		Tasks: []protocol.Task{{ID: "tsk_1", Number: 21, Title: "Add README", TargetKind: protocol.TargetBot, Bot: "coder", State: "running"}},
	})
	tt := ui.NewTester(sh.View, 1360, 860)
	tt.Frame()

	sh.Run("panel.toggle")
	settle(tt)
	if loc, shown := sh.Panel(); !shown || loc != route.Task("tsk_1") {
		t.Fatalf("panel.toggle did not open active task: loc=%q shown=%v", loc, shown)
	}
	if err := tt.Click(locales.PanelInfo()); err != nil {
		t.Fatal(err)
	}
	settle(tt)
	if loc, shown := sh.Panel(); !shown || loc != route.TaskInfo("tsk_1") {
		t.Fatalf("clicking Info pill failed: loc=%q shown=%v", loc, shown)
	}
	if err := tt.Click("T-21"); err != nil {
		t.Fatal(err)
	}
	settle(tt)
	if loc, shown := sh.Panel(); !shown || loc != route.Task("tsk_1") {
		t.Fatalf("clicking T-21 pill failed: loc=%q shown=%v", loc, shown)
	}
	checkClean(t, tt)
}

func TestLanguage(t *testing.T) {
	setTestLocale("zh-Hans")
	t.Cleanup(func() { setTestLocale("en") })
	var labels []string
	for _, tag := range languages() {
		labels = append(labels, languageLabel(tag))
	}
	if !slices.Equal(labels, []string{"跟随系统", "English", "简体中文"}) {
		t.Fatalf("labels = %q", labels)
	}
	if theme.AppearanceLabel("dark") != "深色" || theme.AppearanceLabel("") != "跟随系统" {
		t.Fatal("appearance labels are not in Chinese")
	}

	value := ui.NewSignal(langSystem)
	tt := ui.NewTester(func() {
		ui.Row().Style(s.Width(180)).Children(func() {
			widget.Choose(value, languages(), languageLabel)
		})
	}, 500, 400)
	if err := tt.Click("跟随系统"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("简体中文"); err != nil {
		t.Fatal(err)
	}
	sh := newShell(profileStore())
	sh.setLanguage(value.Peek())
	if sh.lang != "zh-Hans" {
		t.Fatalf("lang = %q", sh.lang)
	}
	checkClean(t, tt)
}

func TestEscapedIDRead(t *testing.T) {
	s := newShell(profileStore())
	now := time.Now()
	s.rem.Seed(remote.Snapshot{Tasks: []protocol.Task{{ID: "a b/c", TargetKind: protocol.TargetBot, Bot: "coder", State: "running", CreatedAt: now}}})
	s.setFocused(false)
	s.rem.UpsertTask(protocol.Task{ID: "a b/c", TargetKind: protocol.TargetBot, Bot: "coder", State: "done", CreatedAt: now, UpdatedAt: now.Add(time.Second)})
	if !s.inb.Unread("a b/c") {
		t.Fatalf("unread = %v", s.inb.IDs())
	}
	tt := ui.NewTester(s.View, 1300, 700)
	s.setFocused(true)
	s.Open(route.Task("a b/c"))
	settle(tt)
	if s.inb.Unread("a b/c") {
		t.Fatalf("opening the task did not read it: %v", s.inb.IDs())
	}
}

func TestPanelWidth(t *testing.T) {
	for _, tc := range []struct {
		room, wanted, want float32
	}{
		{1092, 460, 460},
		{1092, 2000, 1092 - minMain},
		{692, 460, 692 - minMain},
		{520, 460, 234},
		{1400, 200, minPanel},
	} {
		got := panelWidth(tc.room, tc.wanted)
		if got != tc.want {
			t.Errorf("panelWidth(%v, %v) = %v, want %v", tc.room, tc.wanted, got, tc.want)
		}
		if tc.room-got < minMain && got > minPanel {
			t.Errorf("panelWidth(%v, %v) leaves the middle %v", tc.room, tc.wanted, tc.room-got)
		}
	}
}

func TestTopBarAlignment(t *testing.T) {
	t.Cleanup(func() { theme.SetFontSize(theme.DefaultFontSize) })
	sh := newShell(profileStore())
	sh.Handle("palette.open", func() {})
	tt := ui.NewTester(sh.View, 1360, 700)
	tt.SetTitleBar(ui.TitleBar{Height: 28, Left: 68})
	action, _ := actions.Find("palette.open")
	for _, width := range []float32{1360, 960} {
		tt.Resize(width, 700)
		for _, size := range []int{theme.MinFontSize, theme.DefaultFontSize, theme.MaxFontSize} {
			theme.SetFontSize(size)
			settle(tt)
			title, ok := tt.Find(locales.NavChat())
			if !ok || title.X != 88 {
				t.Fatalf("title after the window controls = %+v", title)
			}
			button, foundButton := tt.Find(locales.GoTo())
			hint, foundHint := tt.Find(locales.CommandCenterHint())
			key, foundKey := tt.Find(actions.Glyphs(action.Keys))
			if !foundButton || !foundHint || !foundKey || hint.X+hint.W >= key.X {
				t.Fatalf("invalid search layout: button=%+v hint=%+v key=%+v", button, hint, key)
			}
			if dx := button.Center().X - width/2; dx < 49.5 || dx > 50.5 {
				t.Fatalf("width %v, font %d: search bar offset = %v, want 50", width, size, dx)
			}
			if dx := hint.Center().X - button.Center().X; dx < -0.5 || dx > 0.5 {
				t.Fatalf("width %v, font %d: search text offset = %v", width, size, dx)
			}
		}
	}
	checkClean(t, tt)
}

func TestPaneGaps(t *testing.T) {
	const winW = 1360
	sh := newShell(profileStore())
	tt := ui.NewTester(sh.View, winW, 700)
	sh.Open(route.Task("tsk_1"))
	settle(tt)

	for _, scale := range []int{1, 2} {
		tt.SetScale(float32(scale))
		img := tt.Image()
		for _, start := range []int{stagePad + defaultSidebar, winW - stagePad - defaultPanel - paneGap} {
			left, right, y := start*scale, (start+paneGap)*scale, 300*scale
			gap := img.RGBAAt(left, y)
			for x := left + 1; x < right; x++ {
				if img.RGBAAt(x, y) != gap {
					t.Fatalf("scale %d: uneven gap at x=%d", scale, x)
				}
			}
			for _, edge := range []struct{ x, step int }{{left - 1, -1}, {right, 1}} {
				line := img.RGBAAt(edge.x, y)
				fill := img.RGBAAt(edge.x+edge.step, y)
				if line == gap || line == fill || fill != img.RGBAAt(edge.x+2*edge.step, y) {
					t.Fatalf("scale %d: expected a one-pixel border at x=%d", scale, edge.x)
				}
			}
		}
	}
	for _, center := range []float32{stagePad + defaultSidebar + paneGap/2, winW - stagePad - defaultPanel - paneGap/2} {
		for _, offset := range []float32{-4, 0, 4} {
			tt.MoveTo(ui.Point{X: center + offset, Y: 300})
			tt.Frame()
			if tt.Cursor() != s.CursorResizeColumn {
				t.Fatalf("resize cursor missing at x=%v", center+offset)
			}
		}
	}
	checkClean(t, tt)
}

func TestPanelResizeDrag(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.json")
	noPost := func(func()) {}
	store := local.New(path, noPost)
	store.SetProfile("home", "http://home")
	sh := newShell(store)
	const winW = 1800
	tt := ui.NewTester(sh.View, winW, 700)
	sh.Open(route.Task("tsk_1"))
	settle(tt)

	seamX := float32(winW - stagePad - defaultPanel - paneGap/2)
	for _, y := range []float32{TopBarH + 20, 300} {
		tt.MoveTo(ui.Point{X: seamX, Y: y})
		tt.Frame()
		if got := tt.Cursor(); got != s.CursorResizeColumn {
			t.Fatalf("cursor at (%v,%v) = %v, want resize-col", seamX, y, got)
		}
	}

	tt.Drag(ui.Point{X: seamX, Y: 300}, ui.Point{X: seamX - 600, Y: 300})
	tt.Frame()
	wantWide := float32(defaultPanel + 600)
	if got := sh.panelWidthSig.Peek(); got != wantWide {
		t.Fatalf("width after widening drag = %v, want %v", got, wantWide)
	}
	if err := store.Flush(); err != nil {
		t.Fatal(err)
	}
	reloaded := local.New(path, noPost)
	reloaded.SetProfile("home", "http://home")
	if got := newShell(reloaded).look.PanelWidth; got != wantWide {
		t.Fatalf("reloaded PanelWidth = %v, want %v", got, wantWide)
	}

	seamX = winW - stagePad - wantWide - paneGap/2
	tt.Drag(ui.Point{X: seamX, Y: 300}, ui.Point{X: winW - 50, Y: 300})
	tt.Frame()
	if got := sh.panelWidthSig.Peek(); got != minPanel {
		t.Fatalf("width after shrinking drag = %v, want %v", got, minPanel)
	}

	sh.panel.widen()
	tt.Frame()
	wideW := panelWidth(winW-2*stagePad-defaultSidebar-2*paneGap, winW-2*stagePad)
	seamX = winW - stagePad - wideW - paneGap/2
	tt.Drag(ui.Point{X: seamX, Y: 300}, ui.Point{X: seamX + 100, Y: 300})
	tt.Frame()
	if sh.panel.wide.Peek() {
		t.Fatal("dragging did not leave wide mode")
	}
	if got, want := sh.panelWidthSig.Peek(), wideW-100; got != want {
		t.Fatalf("width after dragging from wide mode = %v, want %v", got, want)
	}

	seamX = winW - stagePad - sh.panelWidthSig.Peek() - paneGap/2
	tt.ClickCount(ui.Point{X: seamX, Y: 300}, 2)
	tt.Frame()
	if got := sh.panelWidthSig.Peek(); got != defaultPanel {
		t.Fatalf("width after double-click reset = %v, want %v", got, defaultPanel)
	}
	checkClean(t, tt)
}

func TestFileInRightPanelAlongsideDiffAndPromote(t *testing.T) {
	sh := newShell(profileStore())
	sh.AddSidebarView(SidebarView{
		ID: "projects", Group: RailWork, Action: "nav.projects", Icon: icon.Folder,
		View: func(func(string) bool) { ui.Text("projects sidebar") },
	})
	sh.Add(Detail, route.Files, sample("Files"))
	sh.Add(Detail, route.Changes, sample("Changes"))
	sh.Add(Main, route.Diff, sample("Diff"))
	sh.Add(Main, route.File, sample("File"))
	sh.Add(Detail, route.File, sample("File"))

	tt := ui.NewTester(sh.View, 1360, 860)
	tt.Frame()

	// Normal sh.Open on /file opens in the Right Editor Group without touching Left Group.
	notesLoc := route.FileTab("mch_1", "/repo/notes.md")
	sh.Open(notesLoc)
	tt.Frame()
	if sh.EditorLocation() != notesLoc || sh.Location() != route.Home {
		t.Fatalf("sh.Open(/file) editor=%q main=%q", sh.EditorLocation(), sh.Location())
	}
	if _, shown := sh.Panel(); shown {
		t.Fatal("sh.Open(/file) unexpectedly opened the right panel")
	}

	// Open /diff in the Right Editor Group and /file in the Right Detail Panel simultaneously.
	diffLoc := route.DiffTab("mch_1", "/repo", "app.go", false)
	fileLoc := route.FileTab("mch_1", "/repo/app.go")
	sh.OpenInTab(diffLoc)
	sh.OpenPanel(fileLoc)
	settle(tt)

	if sh.EditorLocation() != diffLoc || sh.Location() != route.Home {
		t.Fatalf("routes after OpenPanel: editor=%q main=%q, want editor=%q main=/home", sh.EditorLocation(), sh.Location(), diffLoc)
	}
	if loc, shown := sh.Panel(); !shown || loc != fileLoc {
		t.Fatalf("right panel = (%q, %v), want (%q, true)", loc, shown, fileLoc)
	}
	if !tt.HasText("page /diff") || !tt.HasText("page /file") || !tt.HasText("app.go") {
		t.Fatalf("expected /diff in editor group and /file with app.go pill in panel: %q", tt.Texts())
	}

	// Switch right panel to Files and then back via the app.go mode pill.
	if err := tt.Click(locales.PanelFiles()); err != nil {
		t.Fatal(err)
	}
	settle(tt)
	if loc, shown := sh.Panel(); !shown || loc != route.Files {
		t.Fatalf("clicking Files pill opened (%q, %v)", loc, shown)
	}
	if err := tt.Click("app.go"); err != nil {
		t.Fatal(err)
	}
	settle(tt)
	if loc, shown := sh.Panel(); !shown || loc != fileLoc || sh.EditorLocation() != diffLoc {
		t.Fatalf("clicking app.go pill failed: editor=%q panel=(%q, %v)", sh.EditorLocation(), loc, shown)
	}

	// Promote /file from the right panel into the Right Editor Group.
	if err := tt.Click(locales.PromoteToTab()); err != nil {
		t.Fatal(err)
	}
	settle(tt)
	if sh.EditorLocation() != fileLoc || sh.Location() != route.Home {
		t.Fatalf("PromoteToTab did not open file in editor group: editor=%q main=%q", sh.EditorLocation(), sh.Location())
	}
	if _, shown := sh.Panel(); shown {
		t.Fatal("right panel stayed open after PromoteToTab")
	}
	if !slices.Contains(sh.EditorTabs(), fileLoc) || !slices.Contains(sh.EditorTabs(), diffLoc) {
		t.Fatalf("editor tabs after promote = %q", sh.EditorTabs())
	}
	checkClean(t, tt)
}

func TestFileTabReusesSlotAcrossLineJumps(t *testing.T) {
	sh := newShell(profileStore())
	sh.AddSidebarView(SidebarView{
		ID: "projects", Group: RailWork, Action: "nav.projects", Icon: icon.Folder,
		View: func(func(string) bool) { ui.Text("projects sidebar") },
	})
	sh.Add(Main, route.File, sample("File"))

	tt := ui.NewTester(sh.View, 1360, 860)
	tt.Frame()

	fileA := route.FileTab("m1", "/repo/a.go")
	fileALine10 := route.FileTabAt("m1", "/repo/a.go", 10, 0)
	fileALine42 := route.FileTabAt("m1", "/repo/a.go", 42, 5)
	fileB := route.FileTab("m1", "/repo/b.go")
	fileAOtherMachine := route.FileTabAt("m2", "/repo/a.go", 42, 5)

	sh.Open(fileA)
	tt.Frame()
	sh.Open(fileB)
	tt.Frame()
	sh.Open(fileALine10)
	tt.Frame()
	sh.Open(fileALine42)
	tt.Frame()

	if want := []string{fileALine42, fileB}; !slices.Equal(sh.EditorTabs(), want) {
		t.Fatalf("editor tabs after line jumps = %q, want %q", sh.EditorTabs(), want)
	}
	if sh.EditorLocation() != fileALine42 || sh.Location() != route.Home || len(sh.Tabs()) != 0 {
		t.Fatalf("editor=%q main=%q mainTabs=%q, want editor=%q main=/home", sh.EditorLocation(), sh.Location(), sh.Tabs(), fileALine42)
	}

	// Same path on another machine keeps its own tab slot.
	sh.Open(fileAOtherMachine)
	tt.Frame()
	if want := []string{fileALine42, fileB, fileAOtherMachine}; !slices.Equal(sh.EditorTabs(), want) {
		t.Fatalf("editor tabs with second machine = %q, want %q", sh.EditorTabs(), want)
	}

	// Closing with the base file route matches the line-qualified tab.
	sh.Open(fileALine42)
	tt.Frame()
	sh.CloseTab(fileA)
	tt.Frame()
	if want := []string{fileB, fileAOtherMachine}; !slices.Equal(sh.EditorTabs(), want) {
		t.Fatalf("editor tabs after close = %q, want %q", sh.EditorTabs(), want)
	}
	if sh.EditorLocation() != fileB {
		t.Fatalf("editor location after closing active file tab = %q, want %q", sh.EditorLocation(), fileB)
	}
	checkClean(t, tt)
}

func TestComputeTabRowsPacking(t *testing.T) {
	tabs := []string{"t0", "t1", "t2", "t3", "t4", "t5", "t6", "t7", "t8", "t9"}
	widths := []float32{140, 140, 140, 110, 120, 110, 100, 100, 110, 130}

	// Narrow bar packs all 10 tabs cleanly across multiple rows without dropping any.
	lay := computeTabRows(520, tabs, widths, true)
	if len(lay.rows) < 2 {
		t.Fatalf("expected multi-row packing at 520px, got %d row(s): %+v", len(lay.rows), lay.rows)
	}
	var seen []int
	for _, r := range lay.rows {
		seen = append(seen, r...)
	}
	if !slices.Equal(seen, []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9}) {
		t.Fatalf("packed indices = %v, want 0..9", seen)
	}

	// Wide bar keeps all tabs on 1 row with room for the trailing '+' button.
	wide := computeTabRows(2200, tabs, widths, true)
	if len(wide.rows) != 1 || wide.actionOwnRow {
		t.Fatalf("expected 1 row with inline action at 2200px: %+v", wide)
	}

	// When the last row is full, actionOwnRow flips true so '+' never clips.
	full := computeTabRows(300, []string{"a", "b"}, []float32{140, 140}, true)
	if len(full.rows) != 1 || !full.actionOwnRow {
		t.Fatalf("expected actionOwnRow=true when last row is full: %+v", full)
	}

	// Fallback width (0) produces valid rows containing all tabs.
	zero := computeTabRows(0, tabs, widths, true)
	if len(zero.rows) == 0 {
		t.Fatalf("expected non-empty rows on 0-width fallback: %+v", zero)
	}
}

func TestFileExtIconColorThemeSafe(t *testing.T) {
	dark := theme.ForDark(true)
	light := theme.ForDark(false)
	for _, fp := range []string{"/repo/main.go", "/repo/README.md", "/repo/config.json", "/repo/ci.yaml", "/repo/app.ts", "/repo/index.js"} {
		fn := fileExtIconColor(fp)
		if fn == nil {
			t.Fatalf("expected icon color for %q", fp)
		}
		if fn(dark).A == 0 || fn(light).A == 0 {
			t.Fatalf("transparent icon color for %q", fp)
		}
	}
	if fn := fileExtIconColor("/repo/Makefile"); fn != nil {
		t.Fatalf("expected nil tint for plain Makefile")
	}
}

func TestVSCodeWrappedTabsHoverCloseAndDividers(t *testing.T) {
	sh := newShell(profileStore())
	sh.sidebarHidden.Set(true)
	sh.AddSidebarView(SidebarView{
		ID: "projects", Group: RailWork, Action: "nav.projects", Icon: icon.Folder,
		View: func(func(string) bool) { ui.Text("projects sidebar") },
	})
	sh.Add(Main, route.File, sample("File"))
	sh.Add(Main, route.Projects, sample("Projects"))
	newTabClicks := 0
	sh.OnNewTab(func() { newTabClicks++ })

	tt := ui.NewTester(sh.View, 1120, 640)
	defer tt.Close()
	theme.Set(theme.GitHub)
	tt.SetDark(true)
	tt.Advance(220 * time.Millisecond)

	// Open a Left Group tab so its trailing '+' button is also rendered.
	sh.Open(route.Projects)
	names := []string{
		"daemon.go",
		"pi.go",
		"README.md",
		"auth.go",
		"owner.sql.go",
		"conn.go",
		"setup.go",
		"AGENTS.md",
		"server.go",
		"codex.go",
	}
	for _, name := range names {
		sh.Open(route.FileTab("m1", "/repo/"+name))
	}
	// Make a mid-row tab active so inactive tabs appear on both sides.
	sh.Open(route.FileTab("m1", "/repo/AGENTS.md"))
	tt.Frame()
	tt.Frame()

	// All 10 editor tabs must be visible immediately across multiple rows.
	var minY, maxY float32 = 1e9, -1
	for _, name := range names {
		r, ok := tt.Find(name)
		if !ok || r.W <= 0 {
			t.Fatalf("wrapped tab %q not visible: texts=%q", name, tt.Texts())
		}
		if r.Y < minY {
			minY = r.Y
		}
		if r.Y > maxY {
			maxY = r.Y
		}
	}
	if maxY-minY < 20 {
		t.Fatalf("expected 10 editor tabs to wrap onto multiple rows: minY=%.1f maxY=%.1f", minY, maxY)
	}

	// Left Group trailing '+' button works while Right Editor Group is open.
	newRect, okNew := tt.Find(locales.ProjectNewSession())
	if !okNew || newRect.W <= 0 || newRect.X+newRect.W > 1120 {
		t.Fatalf("left group trailing + button misplaced: rect=%+v", newRect)
	}
	if err := tt.Click(locales.ProjectNewSession()); err != nil {
		t.Fatalf("click trailing +: %v", err)
	}
	if newTabClicks != 1 {
		t.Fatalf("newTabClicks = %d, want 1", newTabClicks)
	}

	// Right Editor Group trailing Close button sits on or below the last wrapped row.
	closeGroupRect, okCloseGroup := tt.Find(locales.Close())
	if !okCloseGroup || closeGroupRect.W <= 0 || closeGroupRect.X+closeGroupRect.W > 1120 || closeGroupRect.Y < maxY-4 {
		t.Fatalf("editor group close button misplaced: rect=%+v maxY=%.1f", closeGroupRect, maxY)
	}

	// Locate the inactive tab "daemon.go" and its close button slot.
	daemonRect, ok := tt.Find("daemon.go")
	if !ok {
		t.Fatal("daemon.go tab missing")
	}
	var closeRect ui.Rect
	for _, n := range tt.AccessAll() {
		if n.Role == ui.RoleButton && n.Name == locales.CloseTab() &&
			n.Bounds.Y >= daemonRect.Y-8 && n.Bounds.Y <= daemonRect.Y+daemonRect.H+8 &&
			n.Bounds.X >= daemonRect.X && n.Bounds.X <= daemonRect.X+daemonRect.W+36 {
			closeRect = n.Bounds
			break
		}
	}
	if closeRect.W == 0 {
		t.Fatalf("could not locate close button for daemon.go (daemonRect=%+v)", daemonRect)
	}

	// Helper counting non-uniform pixels inside a rect to verify close-icon visibility.
	rectContrast := func(r ui.Rect) int {
		img := tt.Image()
		x0 := max(int(r.X)+3, img.Bounds().Min.X)
		x1 := min(int(r.X+r.W)-3, img.Bounds().Max.X)
		y0 := max(int(r.Y)+3, img.Bounds().Min.Y)
		y1 := min(int(r.Y+r.H)-3, img.Bounds().Max.Y)
		if x1 <= x0 || y1 <= y0 {
			return 0
		}
		base := img.RGBAAt(x0, y0)
		diff := 0
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				px := img.RGBAAt(x, y)
				if px != base {
					diff++
				}
			}
		}
		return diff
	}

	// Resting inactive tab must hide its '×' button (zero ink inside close slot).
	tt.MoveTo(ui.Point{X: 10, Y: 600})
	tt.Frame()
	if c := rectContrast(closeRect); c != 0 {
		t.Fatalf("resting inactive tab close button should be invisible, got %d differing pixels", c)
	}

	// Hovering the inactive tab label reveals '×' with zero layout shift.
	tt.MoveTo(ui.Point{X: daemonRect.X + daemonRect.W/2, Y: daemonRect.Y + daemonRect.H/2})
	tt.Frame()
	daemonRectHovered, _ := tt.Find("daemon.go")
	if daemonRectHovered.X != daemonRect.X || daemonRectHovered.Y != daemonRect.Y {
		t.Fatalf("hover shifted tab layout: before=%+v after=%+v", daemonRect, daemonRectHovered)
	}
	if c := rectContrast(closeRect); c == 0 {
		t.Fatalf("expected close icon to appear when hovering inactive tab label")
	}

	// Moving onto the close button keeps '×' visible and clicking closes daemon.go.
	tt.MoveTo(ui.Point{X: closeRect.X + closeRect.W/2, Y: closeRect.Y + closeRect.H/2})
	tt.Frame()
	if c := rectContrast(closeRect); c == 0 {
		t.Fatalf("expected close icon to remain visible when hovering close button")
	}
	tt.ClickAt(ui.Point{X: closeRect.X + closeRect.W/2, Y: closeRect.Y + closeRect.H/2})
	tt.Frame()
	if slices.Contains(sh.EditorTabs(), route.FileTab("m1", "/repo/daemon.go")) {
		t.Fatalf("clicking hover-revealed close icon did not close daemon.go: %q", sh.EditorTabs())
	}

	checkClean(t, tt)
}

func TestSplitCenterWorkbenchLifecycleAndActiveGroup(t *testing.T) {
	store := profileStore()
	sh := newShell(store)
	sh.sidebarHidden.Set(true)
	sh.AddSidebarView(SidebarView{
		ID: "projects", Group: RailWork, Action: "nav.projects", Icon: icon.Folder,
		View: func(func(string) bool) { ui.Text("projects sidebar") },
	})
	sh.Add(Main, route.Projects, sample("Projects"))
	sh.Add(Main, route.Workflows, sample("Workflows"))
	sh.Add(Main, route.File, sample("File"))
	sh.Add(Main, route.Diff, sample("Diff"))
	sh.Add(Detail, "/tasks/{id}", sample("Task"))

	var edges []string
	sh.OnRoute(func(loc string) { edges = append(edges, loc) })

	tt := ui.NewTester(sh.View, 1200, 800)
	defer tt.Close()
	settle(tt)

	// Open two non-editor tabs on the Left Group.
	sh.Open(route.Projects)
	sh.OpenSession("tsk_1")
	settle(tt)
	if sh.Location() != route.Task("tsk_1") || len(sh.EditorTabs()) != 0 || sh.EditorLocation() != "" {
		t.Fatalf("initial split state: main=%q editor=%q editorTabs=%q", sh.Location(), sh.EditorLocation(), sh.EditorTabs())
	}

	// Open /file and /diff into the Right Editor Group; Left Group stays undisturbed.
	fileA := route.FileTab("m1", "/repo/main.go")
	diffA := route.DiffTab("m1", "/repo", "main.go", false)
	sh.Open(fileA)
	settle(tt)
	if sh.Location() != route.Task("tsk_1") || sh.EditorLocation() != fileA || !slices.Equal(sh.EditorTabs(), []string{fileA}) {
		t.Fatalf("after opening file: main=%q editor=%q tabs=%q", sh.Location(), sh.EditorLocation(), sh.EditorTabs())
	}
	if !tt.HasText("page /tasks/tsk_1") || !tt.HasText("page /file") {
		t.Fatalf("both panes should be visible side-by-side: %q", tt.Texts())
	}
	if !ui.Untrack(func() bool { return sh.shown(route.Task("tsk_1")) }) || !ui.Untrack(func() bool { return sh.shown(fileA) }) {
		t.Fatal("shown() should return true for both main and editor active routes")
	}
	if !slices.Contains(edges, fileA) {
		t.Fatalf("expected OnRoute edge for editor route %q, got %q", fileA, edges)
	}

	// Opening a second editor tab pushes onto editor history; nav.back / nav.forward navigate editor while active.
	sh.Open(diffA)
	settle(tt)
	if sh.EditorLocation() != diffA || sh.activeGroup.Peek() != groupEditor {
		t.Fatalf("editor=%q activeGroup=%q", sh.EditorLocation(), sh.activeGroup.Peek())
	}
	sh.Run("nav.back")
	settle(tt)
	if sh.EditorLocation() != fileA || sh.Location() != route.Task("tsk_1") {
		t.Fatalf("nav.back in editor group: editor=%q main=%q", sh.EditorLocation(), sh.Location())
	}
	sh.Run("nav.forward")
	settle(tt)
	if sh.EditorLocation() != diffA {
		t.Fatalf("nav.forward in editor group: editor=%q", sh.EditorLocation())
	}

	// tab.close while activeGroup == editor closes the active editor tab, not main.
	sh.Run("tab.close")
	settle(tt)
	if sh.EditorLocation() != fileA || !slices.Equal(sh.EditorTabs(), []string{fileA}) || sh.Location() != route.Task("tsk_1") {
		t.Fatalf("tab.close in editor: editor=%q tabs=%q main=%q", sh.EditorLocation(), sh.EditorTabs(), sh.Location())
	}

	// Clicking inside Left Group switches activeGroup back to main without closing Right Editor Group.
	mainRect, ok := tt.Find("page /tasks/tsk_1")
	if !ok {
		t.Fatal("left pane content not found")
	}
	tt.ClickAt(ui.Point{X: mainRect.X + mainRect.W/2, Y: mainRect.Y + mainRect.H/2})
	tt.Frame()
	if sh.activeGroup.Peek() != groupMain {
		t.Fatalf("clicking left pane set activeGroup=%q, want main", sh.activeGroup.Peek())
	}
	// nav.back now navigates main history while keeping Right Editor Group open.
	sh.Run("nav.back")
	settle(tt)
	if sh.Location() != route.Projects || sh.EditorLocation() != fileA {
		t.Fatalf("nav.back in main group: main=%q editor=%q", sh.Location(), sh.EditorLocation())
	}

	// Clicking inside Right Editor Group activates it again; Close button collapses the group in 1 click.
	edRect, ok := tt.Find("page /file")
	if !ok {
		t.Fatal("editor pane content not found")
	}
	tt.ClickAt(ui.Point{X: edRect.X + edRect.W/2, Y: edRect.Y + edRect.H/2})
	tt.Frame()
	if sh.activeGroup.Peek() != groupEditor {
		t.Fatalf("clicking editor pane set activeGroup=%q, want editor", sh.activeGroup.Peek())
	}
	if err := tt.Click(locales.Close()); err != nil {
		t.Fatalf("click Close editor group: %v", err)
	}
	settle(tt)
	if sh.EditorLocation() != "" || len(sh.EditorTabs()) != 0 || sh.activeGroup.Peek() != groupMain || tt.HasText("page /file") {
		t.Fatalf("CloseEditorGroup did not collapse editor pane: editor=%q tabs=%q active=%q", sh.EditorLocation(), sh.EditorTabs(), sh.activeGroup.Peek())
	}
	if sh.Location() != route.Projects {
		t.Fatalf("main location changed after CloseEditorGroup: %q", sh.Location())
	}

	// Closing the last editor tab via CloseTab also auto-collapses the editor group.
	sh.Open(fileA)
	settle(tt)
	sh.CloseTab(fileA)
	settle(tt)
	if sh.EditorLocation() != "" || len(sh.EditorTabs()) != 0 || sh.activeGroup.Peek() != groupMain {
		t.Fatalf("closing last editor tab did not collapse: editor=%q tabs=%q active=%q", sh.EditorLocation(), sh.EditorTabs(), sh.activeGroup.Peek())
	}

	// SwitchProfile resets and restores both groups cleanly.
	sh.Open(fileA)
	settle(tt)
	store.SetProfile("other", "http://other.local")
	sh.SwitchProfile()
	settle(tt)
	if sh.EditorLocation() != "" || len(sh.EditorTabs()) != 0 || sh.Location() != route.Home {
		t.Fatalf("SwitchProfile did not reset editor group: main=%q editor=%q tabs=%q", sh.Location(), sh.EditorLocation(), sh.EditorTabs())
	}

	checkClean(t, tt)
}

func TestSplitCenterLegacyMigrationAndEditorRatio(t *testing.T) {
	// Verify ratio clamping and responsive split width math.
	if got := clampEditorRatio(0); got != defaultEditorRatio {
		t.Fatalf("clampEditorRatio(0) = %v, want %v", got, defaultEditorRatio)
	}
	if got := clampEditorRatio(0.10); got != minEditorRatio {
		t.Fatalf("clampEditorRatio(0.10) = %v, want %v", got, minEditorRatio)
	}
	if got := clampEditorRatio(0.95); got != maxEditorRatio {
		t.Fatalf("clampEditorRatio(0.95) = %v, want %v", got, maxEditorRatio)
	}
	if got := editorWidth(1003, 0.50); got != 500 {
		t.Fatalf("editorWidth(1003, 0.50) = %v, want 500", got)
	}
	if got := editorWidth(1003, 0.25); got != 260 {
		t.Fatalf("editorWidth(1003, 0.25) = %v, want 260 (minSplitPaneWidth)", got)
	}
	if got := editorWidth(403, 0.70); got != 200 {
		t.Fatalf("narrow editorWidth(403, 0.70) = %v, want 200 (half-split)", got)
	}

	// Legacy place with /file active in Location and mixed Tabs migrates cleanly into EditorTabs.
	fileLoc := route.FileTab("m1", "/repo/main.go")
	diffLoc := route.DiffTab("m1", "/repo", "main.go", false)
	taskLoc := route.Task("tsk_7")
	store := profileStore()
	store.WriteProfile(placeSection, place{
		Location: fileLoc,
		Tabs:     []string{taskLoc, fileLoc, diffLoc},
	})
	sh := newShell(store)
	if sh.Location() != taskLoc || !slices.Equal(sh.Tabs(), []string{taskLoc}) {
		t.Fatalf("migrated main = %q tabs = %q, want %q", sh.Location(), sh.Tabs(), taskLoc)
	}
	if sh.EditorLocation() != fileLoc || !slices.Equal(sh.EditorTabs(), []string{fileLoc, diffLoc}) {
		t.Fatalf("migrated editor = %q tabs = %q, want %q / [%q %q]", sh.EditorLocation(), sh.EditorTabs(), fileLoc, fileLoc, diffLoc)
	}

	// Legacy place with only an editor tab falls main back to /home.
	onlyEditorStore := profileStore()
	onlyEditorStore.WriteProfile(placeSection, place{
		Location: fileLoc,
		Tabs:     []string{fileLoc},
	})
	shOnly := newShell(onlyEditorStore)
	if shOnly.Location() != route.Home || len(shOnly.Tabs()) != 0 || shOnly.EditorLocation() != fileLoc {
		t.Fatalf("only-editor migration: main=%q tabs=%q editor=%q", shOnly.Location(), shOnly.Tabs(), shOnly.EditorLocation())
	}

	// Dragging editor-resize updates and persists EditorRatio; double-click resets to 0.50.
	sh.toggleSidebar()
	sh.Add(Main, route.File, sample("File"))
	sh.Add(Detail, "/tasks/{id}", sample("Task"))
	const winW = 1200
	tt := ui.NewTester(sh.View, winW, 800)
	defer tt.Close()
	settle(tt)

	centerW := float32(winW - 2*stagePad)
	initW := editorWidth(centerW, defaultEditorRatio)
	seamX := winW - stagePad - initW - paneGap/2
	tt.MoveTo(ui.Point{X: seamX, Y: 300})
	tt.Frame()
	if got := tt.Cursor(); got != s.CursorResizeColumn {
		t.Fatalf("cursor at editor seam (%v,300) = %v, want resize-col", seamX, got)
	}
	tt.Drag(ui.Point{X: seamX, Y: 300}, ui.Point{X: seamX - 120, Y: 300})
	tt.Frame()
	dragged := sh.editorRatio.Peek()
	if dragged <= defaultEditorRatio || dragged > maxEditorRatio {
		t.Fatalf("ratio after dragging left = %v, want in (%v, %v]", dragged, defaultEditorRatio, maxEditorRatio)
	}
	// Reload from store to confirm EditorRatio persisted.
	reloaded := newShell(store)
	if reloaded.editorRatio.Peek() != dragged {
		t.Fatalf("persisted EditorRatio = %v, want %v", reloaded.editorRatio.Peek(), dragged)
	}

	// Double-clicking the divider resets EditorRatio to 0.50.
	newW := editorWidth(centerW, dragged)
	seamX = winW - stagePad - newW - paneGap/2
	tt.ClickCount(ui.Point{X: seamX, Y: 300}, 2)
	tt.Frame()
	if got := sh.editorRatio.Peek(); got != defaultEditorRatio {
		t.Fatalf("ratio after double-click reset = %v, want %v", got, defaultEditorRatio)
	}
	checkClean(t, tt)
}
