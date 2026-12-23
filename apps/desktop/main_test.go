package main

import (
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/actions"
	"github.com/austiecodes/solax/apps/desktop/internal/data/local"
	"github.com/austiecodes/solax/apps/desktop/internal/data/profile"
	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/data/remote/remotetest"
	"github.com/austiecodes/solax/apps/desktop/internal/feature/projects"
	"github.com/austiecodes/solax/apps/desktop/internal/feature/tasks"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/internal/shell"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/protocol"
)

func noPost(func()) {}

func testProfiles(t *testing.T, ps ...profile.Profile) *profile.Store {
	t.Helper()
	st, err := profile.Open(t.TempDir()+"/profiles.json", profile.Keychain{Binary: "testdata/security", Service: t.TempDir()})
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

func noLocal() (profile.Local, error) { return profile.Local{}, profile.ErrNoLocal }

func testConnector(t *testing.T) *connector {
	t.Helper()
	return build(testProfiles(t), local.New("", nil), noLocal)
}

func sampleConnector(t *testing.T) *connector {
	cn := testConnector(t)
	seedSample(cn, nil)
	return cn
}

func seedSample(cn *connector, edit func(*remote.Snapshot)) {
	s := remotetest.Snapshot(time.Now())
	if edit != nil {
		edit(&s)
	}
	cn.rem.Seed(s)
	cn.inb.MarkUnread("tsk_2")
}

func selectedTab(tt *ui.Tester, name string) bool {
	a, ok := tt.AccessByRole(ui.RoleTab, name)
	return ok && a.Selected
}

func TestActionsHaveHandlers(t *testing.T) {
	cn := testConnector(t)
	for _, a := range actions.All {
		if !cn.sh.Handles(a.ID) {
			t.Errorf("action %s has no handler", a.ID)
		}
	}
}

func TestActions(t *testing.T) {
	cn := testConnector(t)
	for _, tc := range []struct{ id, loc string }{
		{"nav.projects", route.Projects},
		{"nav.home", route.Home},
	} {
		if !cn.sh.Run(tc.id) || cn.sh.Location() != tc.loc {
			t.Fatalf("%s opened %q", tc.id, cn.sh.Location())
		}
	}
	if !cn.sh.Run("settings.open") || !cn.settings.PeekOpen() || cn.sh.Location() != route.Home {
		t.Fatalf("settings.open: open=%v loc=%q", cn.settings.PeekOpen(), cn.sh.Location())
	}
	for _, tab := range cn.sh.Tabs() {
		if tab == route.Settings {
			t.Fatalf("settings should not enter workbench tabs: %q", cn.sh.Tabs())
		}
	}
	cn.sh.Run("sidebar.toggle")
	tt := ui.NewTester(cn.sh.View, 1240, 820)
	tt.Advance(time.Second)
	if !tt.HasText(locales.SettingsSearchPlaceholder()) || !tt.HasText(locales.Look()) {
		t.Fatalf("settings modal not shown: %q", tt.Texts())
	}
	// Toggling settings.open closes the modal without touching main history.
	cn.sh.Run("settings.open")
	tt.Frame()
	if cn.settings.PeekOpen() || tt.HasText(locales.SettingsSearchPlaceholder()) {
		t.Fatalf("settings modal did not close on toggle: open=%v texts=%q", cn.settings.PeekOpen(), tt.Texts())
	}
	cn.sh.Run("nav.back")
	tt.Frame()
	settle(tt)
	if cn.sh.Location() != route.Projects {
		t.Fatalf("nav.back opened %q, want %q", cn.sh.Location(), route.Projects)
	}
	checkClean(t, tt)
}

func TestUnreadTasks(t *testing.T) {
	cn := testConnector(t)
	now := time.Now()
	a := protocol.Task{ID: "tsk_a", TargetKind: protocol.TargetDirect, Runtime: protocol.KindClaude, State: "running", Title: "Task A", CreatedAt: now}
	b := protocol.Task{ID: "tsk_b", TargetKind: protocol.TargetBot, Bot: "coder", State: "running", Title: "Task B", CreatedAt: now}
	cn.rem.Seed(remote.Snapshot{Tasks: []protocol.Task{a, b}})
	cn.sh.Open(route.Task("tsk_a"))

	a.State, b.State = "done", "failed"
	cn.rem.UpsertTask(a)
	cn.rem.UpsertTask(b)
	if cn.inb.Unread("tsk_a") || !cn.inb.Unread("tsk_b") {
		t.Fatalf("unread = %v, want only tsk_b", cn.inb.IDs())
	}
	tt := ui.NewTester(cn.sh.View, 1360, 860)
	if !tt.HasText("Task B") || !tt.HasText(locales.SideNeedsYou()) || !tt.HasText(locales.TagFailed()) {
		t.Fatalf("sidebar lacks the unread task: %q", tt.Texts())
	}
	if err := tt.Click("Task B"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if loc, _ := cn.sh.Panel(); loc != route.Task("tsk_b") || cn.inb.Unread("tsk_b") || cn.sh.Location() != route.Home {
		t.Fatalf("chip opened %q beside %q, unread %v", loc, cn.sh.Location(), cn.inb.IDs())
	}
}

func TestLauncher(t *testing.T) {
	cn := sampleConnector(t)
	tt := ui.NewTester(cn.sh.View, 1240, 820)
	cn.sh.Run("palette.open")
	tt.Frame()
	tt.Type("machines")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if !cn.settings.PeekOpen() || cn.sh.Location() != route.Home || len(cn.sh.Tabs()) != 0 || tt.HasText(locales.PaletteActions()) || !tt.HasText("build-box") {
		t.Fatalf("the launcher did not open settings modal on machines: open=%v loc=%q tabs=%q texts=%q", cn.settings.PeekOpen(), cn.sh.Location(), cn.sh.Tabs(), tt.Texts())
	}
	cn.sh.Run("palette.open")
	tt.Frame()
	tt.Type("review auth")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if loc, shown := cn.sh.Panel(); loc != route.Task("tsk_2") || !shown || cn.inb.Unread("tsk_2") || cn.settings.PeekOpen() || cn.sh.Location() != route.Home {
		t.Fatalf("the launcher opened %q beside %q (settingsOpen=%v), unread %v", loc, cn.sh.Location(), cn.settings.PeekOpen(), cn.inb.IDs())
	}
	checkClean(t, tt)
}

func TestSettingsModalSectionsAndWorkbenchTabs(t *testing.T) {
	t.Cleanup(func() { theme.Set(theme.Default) })
	theme.Set(theme.GitHub)

	cn := sampleConnector(t)
	// Open multiple workbench tabs before opening Settings so we verify tabs stay untouched.
	cn.sh.OpenSession("tsk_3")
	cn.sh.OpenInTab(route.FileTab("mac_1", "~/codes/solax/apps/desktop/main.go"))
	cn.sh.OpenSession("tsk_1")

	tt := ui.NewTester(cn.sh.View, 1280, 860)
	tt.SetTitleBar(ui.TitleBar{Height: 28, Left: 78})
	tt.SetDark(true)
	settle(tt)

	tabsBefore := cn.sh.Tabs()
	locBefore := cn.sh.Location()

	cn.sh.Open(route.Settings)
	settle(tt)

	if !cn.settings.PeekOpen() {
		t.Fatal("settings modal did not open")
	}
	if cn.sh.Location() != locBefore {
		t.Fatalf("settings modal changed main location: got %q, want %q", cn.sh.Location(), locBefore)
	}
	if len(cn.sh.Tabs()) != len(tabsBefore) {
		t.Fatalf("settings modal modified tabs: got %q, want %q", cn.sh.Tabs(), tabsBefore)
	}
	if !tt.HasText(locales.SettingsSearchPlaceholder()) || !tt.HasText(locales.Look()) {
		t.Fatalf("settings modal content missing: %q", tt.Texts())
	}

	savePNG := func(envKey string) {
		outPath := os.Getenv(envKey)
		if outPath == "" {
			return
		}
		if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
			t.Fatal(err)
		}
		f, err := os.Create(outPath)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, tt.Image()); err != nil {
			t.Fatal(err)
		}
	}

	// Capture default centered floating modal over open workbench tabs.
	savePNG("SOLAX_SETTINGS_MODAL_SCREENSHOT")

	// Switch sections inside the modal.
	mustClick(t, tt, locales.NavMachines())
	settle(tt)
	if !tt.HasText("build-box") || !tt.HasText(locales.MachinesApproved()) {
		t.Fatalf("machines panel missing items: %q", tt.Texts())
	}

	mustClick(t, tt, locales.NavBots())
	settle(tt)
	if !tt.HasText("coder") || !tt.HasText("reviewer") {
		t.Fatalf("bots panel missing items: %q", tt.Texts())
	}

	mustClick(t, tt, locales.NavWorkflows())
	settle(tt)
	if !tt.HasText("fix-until-pass") || !tt.HasText(locales.WorkflowSaved()) {
		t.Fatalf("workflows panel missing items: %q", tt.Texts())
	}

	mustClick(t, tt, locales.ArchivedChats())
	settle(tt)
	if !tt.HasText(locales.ChatUntitled()) {
		t.Fatalf("archived chats panel missing items: %q", tt.Texts())
	}

	// Search filters settings inside the modal.
	mustClick(t, tt, locales.SettingsSearchPlaceholder())
	tt.Type("machines")
	settle(tt)
	if !tt.HasText("build-box") {
		t.Fatalf("modal search did not match machines: %q", tt.Texts())
	}
	mustClick(t, tt, locales.ClearFilter())
	settle(tt)

	// Toggle Expand: modal fills the workbench area between TopBarH and StatusBarH.
	mustClick(t, tt, locales.SettingsExpand())
	settle(tt)
	if !cn.settings.Expanded() {
		t.Fatal("expected settings modal to be expanded")
	}
	if dialog, ok := tt.AccessByRole(ui.RoleDialog, locales.Settings()); ok {
		wantH := float32(860 - shell.TopBarH - shell.StatusBarH)
		if dialog.Bounds.Y != shell.TopBarH || dialog.Bounds.H != wantH {
			t.Fatalf("expanded modal bounds = %+v, want Y=%d H=%.0f", dialog.Bounds, shell.TopBarH, wantH)
		}
	}
	savePNG("SOLAX_SETTINGS_MODAL_EXPANDED_SCREENSHOT")

	// Restore back to centered floating size.
	mustClick(t, tt, locales.SettingsRestore())
	settle(tt)
	if cn.settings.Expanded() {
		t.Fatal("expected settings modal to restore from expanded")
	}

	// Close button dismisses the modal; Escape also dismisses when reopened.
	mustClick(t, tt, locales.Close())
	tt.MoveTo(ui.Point{})
	settle(tt)
	if cn.settings.PeekOpen() || tt.HasText(locales.SettingsSearchPlaceholder()) {
		t.Fatalf("close button did not dismiss settings modal")
	}
	cn.sh.Open(route.SettingsSection(route.SettingsServer))
	tt.Frame()
	if !cn.settings.PeekOpen() || !tt.HasText(locales.SaveConnect()) {
		t.Fatalf("reopening settings modal on server failed: open=%v texts=%q", cn.settings.PeekOpen(), tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if cn.settings.PeekOpen() {
		t.Fatal("Escape did not dismiss settings modal")
	}

	checkClean(t, tt)
}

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

func settle(tt *ui.Tester) {
	tt.Frame()
	tt.Advance(time.Second)
}

func TestProjectSessionTabs(t *testing.T) {
	cn := sampleConnector(t)
	tt := ui.NewTester(cn.sh.View, 1360, 860)
	cn.sh.Open(route.Sessions)
	settle(tt)
	mustClick(t, tt, locales.SessionSearch())
	tt.Type("no-match")
	settle(tt)
	if !tt.HasText(locales.SessionNoMatches()) {
		t.Fatalf("session search: %q", tt.Texts())
	}
	cn.sh.Open(route.Project("prj_1"))
	settle(tt)
	cn.sh.OpenSession("tsk_1")
	settle(tt)
	if cn.sh.Location() != route.Task("tsk_1") || !tt.HasText(locales.TaskQueue("claude")) {
		t.Fatalf("session tab: %s %q", cn.sh.Location(), tt.Texts())
	}
	cn.sh.OpenSession("tsk_1")
	settle(tt)
	n := 0
	for _, loc := range cn.sh.Tabs() {
		if loc == route.Task("tsk_1") {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("duplicate session tabs: %q", cn.sh.Tabs())
	}
	cn.sh.Run("session.new")
	settle(tt)
	if cn.sh.Location() != route.NewSessionIn("prj_1") || !tt.HasText(locales.ProjectSessionPrompt()) || !tt.HasText("claude") {
		t.Fatalf("new session did not open direct conversation tab: loc=%q texts=%q", cn.sh.Location(), tt.Texts())
	}
}

func TestSessionHistoryPagination(t *testing.T) {
	cn := testConnector(t)
	snap := remote.Snapshot{Projects: []protocol.Project{{ID: "project", Name: "app"}}}
	for i := 1; i <= 64; i++ {
		id := fmt.Sprintf("tsk_%02d", i)
		snap.Tasks = append(snap.Tasks, protocol.Task{ID: id, Title: "Session " + id, TargetKind: protocol.TargetDirect, Runtime: protocol.KindClaude, ProjectID: "project", RequestedBy: "human", State: protocol.TaskDone, UpdatedAt: time.Unix(int64(i), 0)})
	}
	cn.rem.Seed(snap)
	cn.sh.Open(route.Sessions)
	tt := ui.NewTester(cn.sh.View, 1360, 1024)
	settle(tt)
	if !tt.HasText(locales.ShowMore(30)) || tt.HasText("Session tsk_01") {
		t.Fatalf("wrong first page: %q", tt.Texts())
	}
	mustClick(t, tt, locales.SessionSearch())
	tt.Type("tsk_01")
	settle(tt)
	if !tt.HasText("Session tsk_01") || tt.HasText(locales.ShowMore(30)) {
		t.Fatal("search did not reach last session")
	}
	mustClick(t, tt, "Session tsk_01")
	settle(tt)
	if cn.sh.Location() != route.Task("tsk_01") {
		t.Fatalf("wrong session %s", cn.sh.Location())
	}
}

func TestProjectIDForLocationMatchesNestedAndTildePaths(t *testing.T) {
	projects := []protocol.Project{
		{ID: "prj_codes", Name: "codes", MachineID: "m1", Path: "~/codes"},
		{ID: "prj_solax", Name: "solax", MachineID: "m1", Path: "~/codes/OnePromptChaos/solax"},
		{ID: "prj_other_box", Name: "solax", MachineID: "m2", Path: "~/codes/OnePromptChaos/solax"},
	}
	tasks := map[string]protocol.Task{
		"tsk_1": {ID: "tsk_1", ProjectID: "prj_solax"},
	}
	taskByID := func(id string) (protocol.Task, bool) {
		tk, ok := tasks[id]
		return tk, ok
	}

	cases := []struct {
		name string
		loc  string
		want string
	}{
		{name: "nested tilde file prefers deepest project", loc: route.FileTab("m1", "~/codes/OnePromptChaos/solax/apps/desktop/main.go"), want: "prj_solax"},
		{name: "nested absolute macOS file matches tilde project", loc: route.FileTab("m1", "/Users/austie/codes/OnePromptChaos/solax/go.mod"), want: "prj_solax"},
		{name: "parent project file matches parent", loc: route.FileTab("m1", "~/codes/notes.md"), want: "prj_codes"},
		{name: "diff tab matches deepest project", loc: route.DiffTab("m1", "~/codes/OnePromptChaos/solax", "main.go", false), want: "prj_solax"},
		{name: "other machine matches its own project", loc: route.FileTab("m2", "~/codes/OnePromptChaos/solax/main.go"), want: "prj_other_box"},
		{name: "outside project returns empty", loc: route.FileTab("m1", "/tmp/scratch.txt"), want: ""},
		{name: "task route still resolves project", loc: route.Task("tsk_1"), want: "prj_solax"},
	}
	for _, tc := range cases {
		if got := projectIDForLocation(tc.loc, projects, taskByID); got != tc.want {
			t.Errorf("%s: projectIDForLocation(%q) = %q, want %q", tc.name, tc.loc, got, tc.want)
		}
	}
}

func TestSuperchatTracker(t *testing.T) {
	now := time.Now()
	rem := remote.New(func(fn func()) { fn() })
	rootA := protocol.Task{ID: "tsk_a", ProjectID: "prj_1", TargetKind: protocol.TargetDirect, Runtime: protocol.KindClaude, RequestedBy: "human", State: protocol.TaskDone, CreatedAt: now}
	childA := protocol.Task{ID: "tsk_a_child", ProjectID: "prj_1", ParentSessionID: "task/tsk_a", TargetKind: protocol.TargetDirect, Runtime: protocol.KindClaude, RequestedBy: "delegate", State: protocol.TaskRunning, CreatedAt: now}
	rootB := protocol.Task{ID: "tsk_b", ProjectID: "prj_2", TargetKind: protocol.TargetDirect, Runtime: protocol.KindCodex, RequestedBy: "human", State: protocol.TaskRunning, CreatedAt: now}
	cancelled := protocol.Task{ID: "tsk_cancel", ProjectID: "prj_1", TargetKind: protocol.TargetDirect, Runtime: protocol.KindClaude, RequestedBy: "human", State: protocol.TaskCancelled, CreatedAt: now}
	workflowTask := protocol.Task{ID: "tsk_wf", ProjectID: "prj_1", WorkflowID: "wfl_1", TargetKind: protocol.TargetDirect, Runtime: protocol.KindClaude, State: protocol.TaskRunning, CreatedAt: now}
	rem.Seed(remote.Snapshot{Tasks: []protocol.Task{rootA, childA, rootB, cancelled, workflowTask}})

	tr := newSuperchatTracker(rem)

	// Opening a child worker records its root superchat.
	tr.recordLocation(route.TaskInfo(childA.ID))
	if got := tr.recent("prj_1"); got != "tsk_a" {
		t.Fatalf("recent(prj_1) from child = %q, want tsk_a", got)
	}
	if got := tr.recent(""); got != "tsk_a" {
		t.Fatalf("recent(global) = %q, want tsk_a", got)
	}

	// Cancelled and non-promptable workflow tasks do not overwrite recent superchat.
	tr.recordTask(cancelled.ID)
	tr.recordTask(workflowTask.ID)
	if got := tr.recent("prj_1"); got != "tsk_a" {
		t.Fatalf("cancelled/workflow overwrote recent(prj_1) = %q", got)
	}

	// Another project records separately while updating global recent.
	tr.recordLocation(route.Task(rootB.ID))
	if got := tr.recent("prj_2"); got != "tsk_b" {
		t.Fatalf("recent(prj_2) = %q, want tsk_b", got)
	}
	if got := tr.recent("prj_1"); got != "tsk_a" {
		t.Fatalf("recent(prj_1) changed to %q, want tsk_a", got)
	}
	if got := tr.recent(""); got != "tsk_b" {
		t.Fatalf("recent(global) = %q, want tsk_b", got)
	}

	// Cancelling a previously recorded task invalidates it.
	rootB.State = protocol.TaskCancelled
	rem.UpsertTask(rootB)
	if got := tr.recent("prj_2"); got != "" {
		t.Fatalf("cancelled task still returned as recent: %q", got)
	}

	tr.reset()
	if got := tr.recent("prj_1"); got != "" || tr.recent("") != "" {
		t.Fatalf("reset did not clear recent tracker: prj_1=%q global=%q", got, tr.recent(""))
	}
}

func TestCodeQuoteHostWiringEndToEnd(t *testing.T) {
	cn := testConnector(t)
	now := time.Now()
	snap := remote.Snapshot{
		Machines: []protocol.Machine{{
			ID: "mac_1", Name: "devbox", State: protocol.MachineApproved, Online: true,
			Runtimes: []protocol.RuntimeProbe{{Kind: protocol.KindClaude, Version: "2.1.0", OK: true}},
		}},
		Projects: []protocol.Project{{
			ID: "prj_solax", Name: "solax", MachineID: "mac_1", Machine: "devbox",
			Path: "~/codes/solax", Online: true,
		}},
		Tasks: []protocol.Task{
			{ID: "tsk_root", ProjectID: "prj_solax", Project: "solax", TargetKind: protocol.TargetDirect, Runtime: protocol.KindClaude, RequestedBy: "human", State: protocol.TaskDone, Title: "Main chat", CreatedAt: now},
			{ID: "tsk_worker", ProjectID: "prj_solax", Project: "solax", ParentSessionID: "task/tsk_root", TargetKind: protocol.TargetDirect, Runtime: protocol.KindClaude, RequestedBy: "delegate", State: protocol.TaskRunning, Title: "Sub worker", CreatedAt: now},
		},
	}
	cn.rem.Seed(snap)

	sh := shell.New(cn.rem, cn.inb, local.New("", nil))
	recent := newSuperchatTracker(cn.rem)
	sh.OnRoute(recent.recordLocation)
	openSession := func(id string) {
		recent.recordTask(id)
		sh.OpenSession(id)
	}
	confirm := &widget.Confirm{}
	projectsPage := projects.New(cn.rem, confirm, sh.Open)
	projectsPage.SetOpenSession(openSession)
	projectsPage.SetOpenTab(sh.OpenInTab)
	tasksPage := tasks.New(cn.rem, confirm, shell.ErrorText, sh.Open)
	tasksPage.SetOpenTab(sh.OpenInTab)
	tasksPage.SetOnOpenTask(recent.recordTask)

	sh.Add(shell.Main, route.Home, func(*ui.Route) {})
	sh.Add(shell.Main, route.NewSession, projectsPage.NewSessionView)
	sh.Add(shell.Main, route.File, func(*ui.Route) {})
	sh.Add(shell.Detail, "/tasks/{id}", tasksPage.View)

	host := makeCodeQuoteHost(cn.rem, recent, tasksPage, projectsPage, sh, openSession)

	// ProjectForFile resolves both tilde and expanded macOS paths.
	pr, ok := host.ProjectForFile("mac_1", "/Users/austie/codes/solax/apps/desktop/main.go")
	if !ok || pr.ID != "prj_solax" {
		t.Fatalf("ProjectForFile = (%+v, %v), want prj_solax", pr, ok)
	}

	tt := ui.NewTester(sh.View, 1280, 820)
	// Opening child worker in detail panel updates recent superchat to root task.
	sh.Open(route.Task("tsk_worker"))
	settle(tt)
	if got := host.RecentSuperchat("prj_solax"); got != "tsk_root" {
		t.Fatalf("RecentSuperchat after opening child worker = %q, want tsk_root", got)
	}

	q := widget.CodeQuote{
		MachineID: "mac_1",
		FilePath:  "/Users/austie/codes/solax/apps/desktop/main.go",
		RelPath:   "apps/desktop/main.go",
		Language:  "go",
		StartLine: 18,
		EndLine:   25,
		Text:      "func build() {}",
	}
	// AttachToTask opens chat and renders the code quote chip; clicking chip opens file tab.
	host.AttachToTask("tsk_root", q, true)
	settle(tt)
	if sh.Location() != route.Task("tsk_root") || !tt.HasText("main.go:18-25") {
		t.Fatalf("AttachToTask: loc=%q texts=%q", sh.Location(), tt.Texts())
	}
	mustClick(t, tt, "main.go:18-25")
	settle(tt)
	wantFileLoc := route.FileTabAt("mac_1", q.FilePath, 18, 1)
	if sh.Location() != wantFileLoc {
		t.Fatalf("clicking quote chip opened %q, want %q", sh.Location(), wantFileLoc)
	}

	// AttachToNewSession opens new session for project with quote chip attached.
	host.AttachToNewSession("prj_solax", q, true)
	settle(tt)
	if sh.Location() != route.NewSessionIn("prj_solax") || !tt.HasText("main.go:18-25") {
		t.Fatalf("AttachToNewSession: loc=%q texts=%q", sh.Location(), tt.Texts())
	}
	checkClean(t, tt)
}
