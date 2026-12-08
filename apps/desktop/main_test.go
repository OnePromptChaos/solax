package main

import (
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
		{"nav.workflows", route.Workflows()},
		{"nav.agents", route.Agents()},
		{"nav.projects", route.Projects()},
		{"nav.machines", route.Machines()},
		{"nav.chat", route.Chat()},
		{"settings.open", route.Settings()},
	} {
		if !cn.sh.Run(tc.id) || cn.sh.Location() != tc.loc {
			t.Fatalf("%s opened %q", tc.id, cn.sh.Location())
		}
	}
	cn.sh.Run("sidebar.toggle")
	tt := ui.NewTester(cn.sh.View, 1240, 820)
	tt.Advance(time.Second)
	if !tt.HasText(locales.FieldServerURL()) {
		t.Fatalf("settings page not shown: %q", tt.Texts())
	}
	if tt.HasText(locales.NavMachines()) {
		t.Fatal("sidebar still shows after it hid")
	}
	cn.sh.Run("nav.back")
	tt.Frame()
	if cn.sh.Location() != route.Chat() || !tt.HasText(locales.ChatNoSolaxTitle()) {
		t.Fatalf("nav.back opened %q: %q", cn.sh.Location(), tt.Texts())
	}
	checkClean(t, tt)
}

func TestUnreadTasks(t *testing.T) {
	cn := testConnector(t)
	now := time.Now()
	a := protocol.Task{ID: "tsk_a", Agent: "coder", State: "running", Title: "Task A", CreatedAt: now}
	b := protocol.Task{ID: "tsk_b", Agent: "coder", State: "running", Title: "Task B", CreatedAt: now}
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
	if loc, _ := cn.sh.Panel(); loc != route.Task("tsk_b") || cn.inb.Unread("tsk_b") || cn.sh.Location() != route.Chat() {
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
	if cn.sh.Location() != route.Machines() || tt.HasText(locales.PaletteActions()) {
		t.Fatalf("the launcher opened %q: %q", cn.sh.Location(), tt.Texts())
	}
	cn.sh.Run("palette.open")
	tt.Frame()
	tt.Type("review auth")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if loc, shown := cn.sh.Panel(); loc != route.Task("tsk_2") || !shown || cn.inb.Unread("tsk_2") || cn.sh.Location() != route.Machines() {
		t.Fatalf("the launcher opened %q beside %q, unread %v", loc, cn.sh.Location(), cn.inb.IDs())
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
