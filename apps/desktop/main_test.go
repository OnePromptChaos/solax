package main

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/actions"
	"github.com/austiecodes/solax/apps/desktop/internal/data/local"
	"github.com/austiecodes/solax/apps/desktop/internal/data/profile"
	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/data/remote/remotetest"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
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
		{"settings.open", route.Settings},
	} {
		if !cn.sh.Run(tc.id) || cn.sh.Location() != tc.loc {
			t.Fatalf("%s opened %q", tc.id, cn.sh.Location())
		}
	}
	cn.sh.Run("sidebar.toggle")
	tt := ui.NewTester(cn.sh.View, 1240, 820)
	tt.Advance(time.Second)
	if !tt.HasText(locales.SettingsSearchPlaceholder()) || !tt.HasText(locales.Look()) {
		t.Fatalf("settings editor tab not shown: %q", tt.Texts())
	}
	cn.sh.Run("nav.back")
	tt.Frame()
	settle(tt)
	if cn.sh.Location() != route.Home || !tt.HasText(locales.HomeOfflineTitle()) {
		t.Fatalf("nav.back opened %q: %q", cn.sh.Location(), tt.Texts())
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
	if cn.sh.Location() != route.SettingsSection(route.SettingsMachines) || tt.HasText(locales.PaletteActions()) {
		t.Fatalf("the launcher opened %q: %q", cn.sh.Location(), tt.Texts())
	}
	cn.sh.Run("palette.open")
	tt.Frame()
	tt.Type("review auth")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if loc, shown := cn.sh.Panel(); loc != route.Task("tsk_2") || !shown || cn.inb.Unread("tsk_2") || cn.sh.Location() != route.SettingsSection(route.SettingsMachines) {
		t.Fatalf("the launcher opened %q beside %q, unread %v", loc, cn.sh.Location(), cn.inb.IDs())
	}
	checkClean(t, tt)
}

func TestSettingsEditorTabSections(t *testing.T) {
	cn := sampleConnector(t)
	tt := ui.NewTester(cn.sh.View, 1360, 860)
	cn.sh.Open(route.Settings)
	settle(tt)

	// Left Explorer sidebar remains visible alongside Settings editor tab.
	if !tt.HasText("solax") || !tt.HasText("app") {
		t.Fatalf("left explorer sidebar missing beside settings: %q", tt.Texts())
	}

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
