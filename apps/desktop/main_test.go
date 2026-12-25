package main

import (
	"encoding/json"
	"fmt"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/actions"
	"github.com/austiecodes/solax/apps/desktop/internal/data/inbox"
	"github.com/austiecodes/solax/apps/desktop/internal/data/local"
	"github.com/austiecodes/solax/apps/desktop/internal/data/profile"
	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/data/remote/remotetest"
	"github.com/austiecodes/solax/apps/desktop/internal/feature/files"
	"github.com/austiecodes/solax/apps/desktop/internal/feature/projects"
	"github.com/austiecodes/solax/apps/desktop/internal/feature/tasks"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/internal/shell"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/client"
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

	savePNG("SOLAX_SETTINGS_MODAL_SCREENSHOT")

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

	mustClick(t, tt, locales.SettingsSearchPlaceholder())
	tt.Type("machines")
	settle(tt)
	if !tt.HasText("build-box") {
		t.Fatalf("modal search did not match machines: %q", tt.Texts())
	}
	mustClick(t, tt, locales.ClearFilter())
	settle(tt)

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

	mustClick(t, tt, locales.SettingsRestore())
	settle(tt)
	if cn.settings.Expanded() {
		t.Fatal("expected settings modal to restore from expanded")
	}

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

	store := local.New("", nil)
	store.SetProfile("home", "http://home")
	tr := newSuperchatTracker(rem, store)

	tr.recordLocation(route.TaskInfo(childA.ID))
	if got := tr.recent("prj_1"); got != "tsk_a" {
		t.Fatalf("recent(prj_1) from child = %q, want tsk_a", got)
	}
	if got := tr.recent(""); got != "tsk_a" {
		t.Fatalf("recent(global) = %q, want tsk_a", got)
	}

	restarted := newSuperchatTracker(rem, store)
	if got := restarted.recent("prj_1"); got != "tsk_a" || restarted.recent("") != "tsk_a" {
		t.Fatalf("restarted tracker lost persisted state: prj_1=%q global=%q", got, restarted.recent(""))
	}

	store.SetProfile("work", "http://work")
	tr.reload()
	if got := tr.recent("prj_1"); got != "" || tr.recent("") != "" {
		t.Fatalf("work profile leaked home state: prj_1=%q global=%q", got, tr.recent(""))
	}
	store.SetProfile("home", "http://home")
	tr.reload()
	if got := tr.recent("prj_1"); got != "tsk_a" {
		t.Fatalf("home profile did not reload persisted state: got %q, want tsk_a", got)
	}

	tr.recordTask(cancelled.ID)
	tr.recordTask(workflowTask.ID)
	if got := tr.recent("prj_1"); got != "tsk_a" {
		t.Fatalf("cancelled/workflow overwrote recent(prj_1) = %q", got)
	}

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

func TestSuperchatTrackerPreSyncBufferAndTabHydration(t *testing.T) {
	now := time.Now()
	rem := remote.New(func(fn func()) { fn() })
	store := local.New("", nil)
	store.SetProfile("home", "http://home")

	tr := newSuperchatTracker(rem, store)
	tr.recordTask("tsk_worker_20")

	rootCodes := protocol.Task{ID: "tsk_17", ProjectID: "prj_codes", TargetKind: protocol.TargetDirect, Runtime: protocol.KindPi, RequestedBy: "human", State: protocol.TaskDone, Title: "hello!", CreatedAt: now}
	childWorker := protocol.Task{ID: "tsk_worker_20", ProjectID: "prj_codes", ParentSessionID: "task/tsk_17", TargetKind: protocol.TargetDirect, Runtime: protocol.KindClaude, RequestedBy: "delegate", State: protocol.TaskDone, CreatedAt: now}
	rootOther := protocol.Task{ID: "tsk_other", ProjectID: "prj_other", TargetKind: protocol.TargetDirect, Runtime: protocol.KindCodex, RequestedBy: "human", State: protocol.TaskRunning, CreatedAt: now}
	rem.Seed(remote.Snapshot{Tasks: []protocol.Task{rootCodes, childWorker, rootOther}})

	tr.hydrate([]string{route.Task("tsk_other"), route.FileTab("m1", "~/codes/solax/AGENTS.md")}, route.FileTab("m1", "~/codes/solax/AGENTS.md"))
	if got := tr.recent("prj_codes"); got != "tsk_17" {
		t.Fatalf("hydrated recent(prj_codes) = %q, want tsk_17", got)
	}
	if got := tr.recent("prj_other"); got != "tsk_other" {
		t.Fatalf("hydrated recent(prj_other) = %q, want tsk_other", got)
	}
	if got := tr.recent(""); got != "tsk_17" {
		t.Fatalf("hydrated global recent = %q, want tsk_17 (pending takes precedence)", got)
	}

	store2 := local.New("", nil)
	store2.SetProfile("home", "http://home")
	tr2 := newSuperchatTracker(rem, store2)
	tr2.hydrate([]string{route.Task("tsk_other"), route.Task("tsk_worker_20")}, route.Task("tsk_worker_20"))
	if got := tr2.recent("prj_codes"); got != "tsk_17" {
		t.Fatalf("tab-hydrated recent(prj_codes) = %q, want tsk_17", got)
	}
	if got := tr2.recent(""); got != "tsk_17" {
		t.Fatalf("tab-hydrated global recent = %q, want tsk_17 (active tab wins)", got)
	}
}

func TestProjectsForMachinePathDeepestFirst(t *testing.T) {
	projs := []protocol.Project{
		{ID: "prj_home", Name: "home", MachineID: "m1", Path: "~"},
		{ID: "prj_codes", Name: "codes", MachineID: "m1", Path: "/Users/austie/codes"},
		{ID: "prj_solax", Name: "solax", MachineID: "m1", Path: "~/codes/OnePromptChaos/solax"},
		{ID: "prj_other_machine", Name: "solax-remote", MachineID: "m2", Path: "~/codes/OnePromptChaos/solax"},
	}
	got := projectsForMachinePath(projs, "m1", "/Users/austie/codes/OnePromptChaos/solax/.dockerignore")
	if len(got) != 3 || got[0].ID != "prj_solax" || got[1].ID != "prj_codes" || got[2].ID != "prj_home" {
		t.Fatalf("projectsForMachinePath = %+v, want [prj_solax, prj_codes, prj_home]", got)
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

	store := local.New("", nil)
	sh := shell.New(cn.rem, cn.inb, store)
	recent := newSuperchatTracker(cn.rem, store)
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

	pr, ok := host.ProjectForFile("mac_1", "/Users/austie/codes/solax/apps/desktop/main.go")
	if !ok || pr.ID != "prj_solax" {
		t.Fatalf("ProjectForFile = (%+v, %v), want prj_solax", pr, ok)
	}

	tt := ui.NewTester(sh.View, 1280, 820)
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
	host.AttachToTask("tsk_root", q, true)
	settle(tt)
	if sh.Location() != route.Task("tsk_root") || !tt.HasText("main.go:18-25") {
		t.Fatalf("AttachToTask: loc=%q texts=%q", sh.Location(), tt.Texts())
	}
	if active, ok := host.ActiveChat(); !ok || active.TaskID != "tsk_root" || active.IsNewSession {
		t.Fatalf("ActiveChat on task = (%+v, %v), want tsk_root", active, ok)
	}
	mustClick(t, tt, "main.go:18-25")
	settle(tt)
	wantFileLoc := route.FileTabAt("mac_1", q.FilePath, 18, 1)
	if sh.EditorLocation() != wantFileLoc || sh.Location() != route.Task("tsk_root") {
		t.Fatalf("clicking quote chip opened editor=%q main=%q, want editor=%q main=%q", sh.EditorLocation(), sh.Location(), wantFileLoc, route.Task("tsk_root"))
	}

	host.AttachToNewSession("prj_solax", q, true)
	settle(tt)
	if sh.Location() != route.NewSessionIn("prj_solax") || !tt.HasText("main.go:18-25") {
		t.Fatalf("AttachToNewSession: loc=%q texts=%q", sh.Location(), tt.Texts())
	}
	if active, ok := host.ActiveChat(); !ok || !active.IsNewSession || active.NewProjectID != "prj_solax" {
		t.Fatalf("ActiveChat on /sessions/new = (%+v, %v), want new session prj_solax", active, ok)
	}

	sh.Open(route.Home)
	settle(tt)
	if active, ok := host.ActiveChat(); ok {
		t.Fatalf("ActiveChat on /home = (%+v, true), want false", active)
	}
	checkClean(t, tt)
}

func TestSplitWorkbenchDirectQuoteAttachAndVisual(t *testing.T) {
	t.Cleanup(func() { theme.Set(theme.Default) })
	theme.Set(theme.VSCode)

	lspSrc := strings.Join([]string{
		"package files",
		"",
		"import (",
		"\t\"context\"",
		"\t\"unicode/utf16\"",
		")",
		"",
		"// requestDefinition resolves the symbol under the cursor via remote LSP.",
		"func (p *Page) requestDefinition(paneKey string, offset int) {",
		"\tdoc := p.activeDocument(paneKey)",
		"\tpos := byteOffsetToUTF16(doc.content, offset)",
		"\tp.rem.DoQuiet(context.Background(), pos)",
		"}",
		"",
		"func byteOffsetToUTF16(src string, offset int) int {",
		"\tvar col int",
		"\tfor _, r := range src[:offset] {",
		"\t\tcol += len(utf16.Encode([]rune{r}))",
		"\t}",
		"\treturn col",
		"}",
		"",
	}, "\n")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/file"):
			_ = json.NewEncoder(w).Encode(protocol.FileReadResult{
				AbsolutePath: "/Users/austie/codes/OnePromptChaos/solax/apps/desktop/internal/feature/files/lsp.go",
				Kind:         "text",
				MimeType:     "text/x-go",
				Size:         14540,
				Permissions:  "-rw-r--r--",
				Content:      lspSrc,
			})
		case strings.HasSuffix(r.URL.Path, "/git/status"):
			_ = json.NewEncoder(w).Encode(protocol.GitStatusResult{
				IsRepo: true,
				Root:   "/Users/austie/codes/OnePromptChaos/solax",
				Branch: "feat/bots-direct-sessions-workbench",
				Changes: []protocol.GitFileChange{
					{Path: "apps/desktop/internal/feature/files/lsp.go", Status: "M", Additions: 18, Deletions: 4},
				},
			})
		case strings.HasSuffix(r.URL.Path, "/lsp/diagnostics"):
			_ = json.NewEncoder(w).Encode(protocol.LSPDiagnosticsResult{
				Available: true,
				Language:  "go",
				Server:    "gopls",
				Diagnostics: []protocol.LSPDiagnostic{
					{
						Severity: 1,
						Message:  "undefined: p.activeDocument",
						Range:    protocol.LSPRange{Start: protocol.LSPPosition{Line: 9, Character: 8}, End: protocol.LSPPosition{Line: 9, Character: 24}},
					},
					{
						Severity: 2,
						Message:  "context.Background could be replaced by pane ctx",
						Range:    protocol.LSPRange{Start: protocol.LSPPosition{Line: 11, Character: 15}, End: protocol.LSPPosition{Line: 11, Character: 35}},
					},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	queue := make(chan func(), 128)
	rem := remote.New(func(fn func()) { queue <- fn })
	defer rem.Disconnect()
	now := time.Now()
	rem.Seed(remote.Snapshot{
		Client: client.New(srv.URL, "tok"),
		Machines: []protocol.Machine{{
			ID: "mch_1", Name: "AustiedeMacBook-Pro.local", State: protocol.MachineApproved, Online: true,
			Runtimes: []protocol.RuntimeProbe{{Kind: protocol.KindClaude, Version: "2.1.0", OK: true}},
		}},
		Projects: []protocol.Project{{
			ID: "prj_1", Name: "solax", MachineID: "mch_1", Machine: "AustiedeMacBook-Pro.local",
			Path: "/Users/austie/codes/OnePromptChaos/solax", Online: true,
		}},
		Tasks: []protocol.Task{
			{ID: "tsk_17", Number: 17, ProjectID: "prj_1", Project: "solax", RequestedBy: "human", TargetKind: protocol.TargetDirect, Runtime: protocol.KindClaude, Title: "Phase 2 remote LSP", State: protocol.TaskDone, CreatedAt: now.Add(-10 * time.Minute), UpdatedAt: now.Add(-1 * time.Minute)},
			{ID: "tsk_20", Number: 20, ProjectID: "prj_1", Project: "solax", RequestedBy: "human", TargetKind: protocol.TargetDirect, Runtime: protocol.KindCodex, Title: "Audit workbench tabs", State: protocol.TaskDone, CreatedAt: now.Add(-20 * time.Minute), UpdatedAt: now.Add(-5 * time.Minute)},
		},
	})
	drain := func() {
		for {
			select {
			case fn := <-queue:
				fn()
			default:
				return
			}
		}
	}

	store := local.New("", nil)
	store.SetProfile("local", srv.URL)
	sh := shell.New(rem, inbox.New(store), store)
	recent := newSuperchatTracker(rem, store)
	sh.OnRoute(recent.recordLocation)
	openSession := func(id string) {
		recent.recordTask(id)
		sh.OpenSession(id)
	}
	confirm := &widget.Confirm{}
	projectsPage := projects.New(rem, confirm, sh.Open, store)
	projectsPage.SetOpenSession(openSession)
	projectsPage.SetOpenTab(sh.OpenInTab)
	tasksPage := tasks.New(rem, confirm, shell.ErrorText, sh.Open)
	tasksPage.SetOpenTab(sh.OpenInTab)
	tasksPage.SetOnOpenTask(recent.recordTask)
	filesPage := files.New(rem, sh.Open, sh.OpenInTab, func() (protocol.Project, bool) {
		return protocol.Project{ID: "prj_1", Name: "solax", MachineID: "mch_1", Path: "/Users/austie/codes/OnePromptChaos/solax", Online: true}, true
	})
	filesPage.SetOpenPanel(sh.OpenPanel)
	filesPage.SetCodeQuoteHost(makeCodeQuoteHost(rem, recent, tasksPage, projectsPage, sh, openSession))

	sh.AddSidebarView(shell.SidebarView{
		ID: "projects", Group: shell.RailWork, Action: "nav.projects", Icon: icon.Folder,
		View: func(shown func(string) bool) { projectsPage.Sidebar(shown) },
	})
	sh.Add(shell.Main, route.Home, func(*ui.Route) { ui.Text("Home") })
	sh.Add(shell.Main, route.Projects, projectsPage.View)
	sh.Add(shell.Main, route.NewSession, projectsPage.NewSessionView)
	sh.Add(shell.Main, route.File, filesPage.FileView)
	sh.Add(shell.Detail, "/tasks/{id}", tasksPage.View)
	sh.OnNewTab(func() { sh.Open(route.NewSessionIn("prj_1")) })

	tt := ui.NewTester(sh.View, 1360, 740)
	defer tt.Close()
	tt.SetDark(true)
	tt.Advance(220 * time.Millisecond)

	openSession("tsk_20")
	openSession("tsk_17")
	tt.Frame()

	for _, fp := range []string{
		"/Users/austie/codes/OnePromptChaos/solax/daemon.go",
		"/Users/austie/codes/OnePromptChaos/solax/pi.go",
		"/Users/austie/codes/OnePromptChaos/solax/README.md",
		"/Users/austie/codes/OnePromptChaos/solax/AGENTS.md",
		"/Users/austie/codes/OnePromptChaos/solax/apps/desktop/internal/feature/files/lsp.go",
		"/Users/austie/codes/OnePromptChaos/solax/server.go",
		"/Users/austie/codes/OnePromptChaos/solax/codex.go",
	} {
		sh.OpenInTab(route.FileTab("mch_1", fp))
	}
	sh.OpenInTab(route.FileTab("mch_1", "/Users/austie/codes/OnePromptChaos/solax/apps/desktop/internal/feature/files/lsp.go"))

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		drain()
		tt.Frame()
		if _, okErr := tt.Find(locales.FilesDiagErrors(1)); okErr && tt.HasText("lsp.go") && tt.HasText(locales.FilesQuoteAddToChat()) {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if _, okErr := tt.Find(locales.FilesDiagErrors(1)); !okErr || !tt.HasText(locales.FilesQuoteChooseChat()) {
		t.Fatalf("split workbench did not render expected right file header with diagnostics and active-chat chevron: %q", tt.Texts())
	}

	if sh.Location() != route.Task("tsk_17") {
		t.Fatalf("left chat location = %q, want %q", sh.Location(), route.Task("tsk_17"))
	}
	chatRect, okChat := tt.Find("T-17 · Phase 2 remote LSP")
	fileHeaderRect, okFile := tt.Find(locales.FilesQuoteAddToChat())
	if !okChat || !okFile || chatRect.X >= fileHeaderRect.X {
		t.Fatalf("expected left chat left of right file editor: chat=%+v file=%+v", chatRect, fileHeaderRect)
	}

	mustClick(t, tt, locales.FilesQuoteAddToChat())
	tt.Frame()
	if tt.HasText(locales.FilesQuoteFilterPlaceholder()) {
		t.Fatal("Add to chat unexpectedly opened modal when T-17 is open on the left")
	}
	if !tt.HasText("lsp.go:1") {
		t.Fatalf("expected attached quote chip lsp.go:1 inside left T-17 composer: %q", tt.Texts())
	}

	tt.MoveTo(ui.Point{X: 10, Y: 700})
	tt.Advance(220 * time.Millisecond)
	tt.Frame()
	if outPath := os.Getenv("SOLAX_SPLIT_WORKBENCH_SHOT"); outPath != "" {
		if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
			t.Fatal(err)
		}
		f, err := os.Create(outPath)
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, tt.Image()); err != nil {
			_ = f.Close()
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}

	mustClick(t, tt, locales.FilesQuoteChooseChat())
	tt.Frame()
	if !tt.HasText(locales.FilesQuoteFilterPlaceholder()) {
		t.Fatal("chevron button did not open Choose-another-chat picker")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	checkClean(t, tt)
}

func TestVSCodeTopChromeVisual(t *testing.T) {
	outPath := os.Getenv("SOLAX_VSCODE_CHROME_SHOT")
	if outPath == "" {
		t.Skip("set SOLAX_VSCODE_CHROME_SHOT to capture VS Code top chrome screenshot")
	}

	lspSrc := strings.Join([]string{
		"package files",
		"",
		"import (",
		"\t\"context\"",
		"\t\"unicode/utf16\"",
		")",
		"",
		"// requestDefinition resolves the symbol under the cursor via remote LSP.",
		"func (p *Page) requestDefinition(paneKey string, offset int) {",
		"\tdoc := p.activeDocument(paneKey)",
		"\tpos := byteOffsetToUTF16(doc.content, offset)",
		"\tp.rem.DoQuiet(context.Background(), pos)",
		"}",
		"",
		"func byteOffsetToUTF16(src string, offset int) int {",
		"\tvar col int",
		"\tfor _, r := range src[:offset] {",
		"\t\tcol += len(utf16.Encode([]rune{r}))",
		"\t}",
		"\treturn col",
		"}",
		"",
	}, "\n")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/file"):
			_ = json.NewEncoder(w).Encode(protocol.FileReadResult{
				AbsolutePath: "/Users/austie/codes/OnePromptChaos/solax/apps/desktop/internal/feature/files/lsp.go",
				Kind:         "text",
				MimeType:     "text/x-go",
				Size:         14540,
				Permissions:  "-rw-r--r--",
				Content:      lspSrc,
			})
		case strings.HasSuffix(r.URL.Path, "/git/status"):
			_ = json.NewEncoder(w).Encode(protocol.GitStatusResult{
				IsRepo: true,
				Root:   "/Users/austie/codes/OnePromptChaos/solax",
				Branch: "feat/bots-direct-sessions-workbench",
				Changes: []protocol.GitFileChange{
					{Path: "apps/desktop/internal/feature/files/lsp.go", Status: "M", Additions: 18, Deletions: 4},
				},
			})
		case strings.HasSuffix(r.URL.Path, "/lsp/diagnostics"):
			_ = json.NewEncoder(w).Encode(protocol.LSPDiagnosticsResult{
				Available: true,
				Language:  "go",
				Server:    "gopls",
				Diagnostics: []protocol.LSPDiagnostic{
					{
						Severity: 1,
						Message:  "undefined: p.activeDocument",
						Range:    protocol.LSPRange{Start: protocol.LSPPosition{Line: 9, Character: 8}, End: protocol.LSPPosition{Line: 9, Character: 24}},
					},
					{
						Severity: 2,
						Message:  "context.Background could be replaced by pane ctx",
						Range:    protocol.LSPRange{Start: protocol.LSPPosition{Line: 11, Character: 15}, End: protocol.LSPPosition{Line: 11, Character: 35}},
					},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	queue := make(chan func(), 64)
	rem := remote.New(func(fn func()) { queue <- fn })
	defer rem.Disconnect()
	rem.Seed(remote.Snapshot{
		Client:   client.New(srv.URL, "tok"),
		Machines: []protocol.Machine{{ID: "mch_1", Name: "AustiedeMacBook-Pro.local", State: protocol.MachineApproved, Online: true}},
		Projects: []protocol.Project{{ID: "prj_1", Name: "solax", MachineID: "mch_1", Path: "/Users/austie/codes/OnePromptChaos/solax", Online: true}},
	})
	drain := func() {
		for {
			select {
			case fn := <-queue:
				fn()
			default:
				return
			}
		}
	}

	store := local.New("", nil)
	store.SetProfile("local", srv.URL)
	sh := shell.New(rem, inbox.New(store), store)
	sh.AddSidebarView(shell.SidebarView{
		ID: "projects", Group: shell.RailWork, Action: "nav.projects", Icon: icon.Folder,
		View: func(func(string) bool) { ui.Text("solax") },
	})
	p := files.New(rem, sh.OpenPanel, sh.OpenInTab, func() (protocol.Project, bool) {
		return protocol.Project{ID: "prj_1", Name: "solax", MachineID: "mch_1", Path: "/Users/austie/codes/OnePromptChaos/solax", Online: true}, true
	})
	p.SetOpenPanel(sh.OpenPanel)
	p.SetCodeQuoteHost(files.CodeQuoteHost{
		AttachToTask: func(string, widget.CodeQuote, bool) {},
	})
	sh.Add(shell.Main, route.Home, func(r *ui.Route) { ui.Text("Home") })
	sh.Add(shell.Main, route.File, p.FileView)
	sh.OnNewTab(func() {})

	tt := ui.NewTester(sh.View, 1180, 660)
	defer tt.Close()
	theme.Set(theme.VSCode)
	tt.SetDark(true)
	tt.Advance(220 * time.Millisecond)

	for _, fp := range []string{
		"/Users/austie/codes/OnePromptChaos/solax/daemon.go",
		"/Users/austie/codes/OnePromptChaos/solax/pi.go",
		"/Users/austie/codes/OnePromptChaos/solax/README.md",
		"/Users/austie/codes/OnePromptChaos/solax/auth.go",
		"/Users/austie/codes/OnePromptChaos/solax/owner.sql.go",
		"/Users/austie/codes/OnePromptChaos/solax/conn.go",
		"/Users/austie/codes/OnePromptChaos/solax/setup.go",
		"/Users/austie/codes/OnePromptChaos/solax/config.json",
		"/Users/austie/codes/OnePromptChaos/solax/AGENTS.md",
		"/Users/austie/codes/OnePromptChaos/solax/apps/desktop/internal/feature/files/lsp.go",
		"/Users/austie/codes/OnePromptChaos/solax/server.go",
		"/Users/austie/codes/OnePromptChaos/solax/codex.go",
	} {
		sh.OpenInTab(route.FileTab("mch_1", fp))
	}
	sh.OpenInTab(route.FileTab("mch_1", "/Users/austie/codes/OnePromptChaos/solax/apps/desktop/internal/feature/files/lsp.go"))

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		drain()
		tt.Frame()
		if tt.HasText(locales.FilesDiagErrors(1)) && tt.HasText("14.2 KiB") {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	tt.MoveTo(ui.Point{X: 10, Y: 600})
	tt.Advance(220 * time.Millisecond)
	tt.Frame()

	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(outPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, tt.Image()); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestAddProjectFromSidebarAndSettingsNeverOpensTab(t *testing.T) {
	cn := sampleConnector(t)
	cn.sh.OpenSession("tsk_3")
	wantTabs := []string{route.Task("tsk_3")}

	tt := ui.NewTester(cn.sh.View, 1360, 860)
	defer tt.Close()
	tt.Frame()

	mustClick(t, tt, locales.ProjectAddOn("AustiedeMacBook-Pro.local"))
	if !tt.HasText(locales.ProjectBrowsePlaces()) || !tt.HasText(locales.ProjectAdd()) {
		t.Fatalf("sidebar machine add did not open Add Project dialog: %q", tt.Texts())
	}
	if cn.sh.Location() != route.Task("tsk_3") || !slices.Equal(cn.sh.Tabs(), wantTabs) {
		t.Fatalf("sidebar machine add changed route/tabs: loc=%q tabs=%q", cn.sh.Location(), cn.sh.Tabs())
	}
	mustClick(t, tt, locales.Cancel())
	if tt.HasText(locales.ProjectBrowsePlaces()) {
		t.Fatal("Cancel did not close Add Project dialog")
	}

	cn.sh.Open(route.SettingsSection(route.SettingsProjects))
	tt.Frame()
	if !cn.settings.PeekOpen() {
		t.Fatal("expected Settings modal to be open")
	}
	mustClick(t, tt, locales.NewProject())
	if !tt.HasText(locales.ProjectBrowsePlaces()) || !cn.settings.PeekOpen() {
		t.Fatalf("Settings -> Projects add: dialog=%v settingsOpen=%v", tt.HasText(locales.ProjectBrowsePlaces()), cn.settings.PeekOpen())
	}
	if cn.sh.Location() != route.Task("tsk_3") || !slices.Equal(cn.sh.Tabs(), wantTabs) {
		t.Fatalf("Settings -> Projects add opened a tab: loc=%q tabs=%q", cn.sh.Location(), cn.sh.Tabs())
	}
	mustClick(t, tt, locales.Cancel())
	if !cn.settings.PeekOpen() {
		t.Fatal("closing Add Project dialog should leave Settings modal open")
	}

	cn.sh.Open(route.SettingsSection(route.SettingsMachines))
	tt.Frame()
	mustClick(t, tt, "AustiedeMacBook-Pro.local")
	mustClick(t, tt, locales.NewProjectHere())
	if !tt.HasText(locales.ProjectBrowsePlaces()) || !cn.settings.PeekOpen() {
		t.Fatalf("Settings -> Machines add: dialog=%v settingsOpen=%v", tt.HasText(locales.ProjectBrowsePlaces()), cn.settings.PeekOpen())
	}
	if cn.sh.Location() != route.Task("tsk_3") || !slices.Equal(cn.sh.Tabs(), wantTabs) {
		t.Fatalf("Settings -> Machines add opened a tab: loc=%q tabs=%q", cn.sh.Location(), cn.sh.Tabs())
	}
	mustClick(t, tt, locales.Cancel())

	checkClean(t, tt)
}
