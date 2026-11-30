package shell

import (
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"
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

type sample string

func (p sample) View(c *ui.Context, r *ui.Route) {
	r.Title(string(p))
	ui.Text(c, "page "+r.Path())
}

func newShell(store *local.Store) *Shell {
	rem := remote.New(func(fn func()) { fn() })
	s := New(rem, inbox.New(store), store)
	rem.OnTaskEnded, rem.OnSynced = s.TaskEnded, s.TasksSynced
	s.Add("/chat", sample("Chat"), &NavItem{Path: route.Chat(), Action: "nav.chat", Icon: icon.Sparkles})
	s.Add("/tasks/{id...}", sample("Tasks"), &NavItem{Path: route.Tasks(), Action: "nav.tasks", Icon: icon.Tasks})
	s.Add("/settings", sample("Settings"), nil)
	return s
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
	tt := ui.NewTester(s.View, 900, 600)
	tt.Frame()
	s.Push(route.Task("tsk_1"))
	tt.Frame()
	tt.Frame()
	if !tt.HasText("page /tasks/tsk_1") || s.SavedLocation() != route.Task("tsk_1") {
		t.Fatalf("saved %q: %q", s.SavedLocation(), tt.Texts())
	}
	if want := []string{route.Chat(), route.Task("tsk_1")}; !slices.Equal(edges, want) {
		t.Fatalf("edges = %q, want %q", edges, want)
	}
	if got := newShell(store).Location(); got != route.Task("tsk_1") {
		t.Fatalf("a new shell opens %q", got)
	}

	s.ReportError("boom")
	tt.Frame()
	tt.Frame()
	if !tt.HasText("boom") {
		t.Fatalf("no banner: %q", tt.Texts())
	}
	s.Push(route.Settings())
	tt.Frame()
	if tt.HasText("boom") {
		t.Fatal("the banner stays after the route moved")
	}

	s.Replace(route.Chat())
	s.ReportError("locked")
	tt.Frame()
	if !tt.HasText("locked") {
		t.Fatalf("the edge to the error location cleared the banner: %q", tt.Texts())
	}
	if err := tt.Click(locales.Dismiss()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.HasText("locked") {
		t.Fatal("Dismiss left the banner")
	}
}

func TestSwitchProfile(t *testing.T) {
	s := newShell(profileStore())
	var edges []string
	s.OnRoute(func(loc string) { edges = append(edges, loc) })
	tt := ui.NewTester(s.View, 900, 600)
	s.Push(route.Task("tsk_1"))
	tt.Frame()
	s.ReportError("boom")
	tt.Frame()

	s.SwitchProfile(route.Task("tsk_1"))
	tt.Frame()
	if tt.HasText("boom") || len(edges) != 3 || edges[2] != route.Task("tsk_1") {
		t.Fatalf("after the switch: edges %q: %q", edges, tt.Texts())
	}
	s.Run("nav.back")
	tt.Key(0, ui.KeyBack)
	tt.Frame()
	if s.Location() != route.Task("tsk_1") {
		t.Fatalf("the switch kept the history: back opened %q", s.Location())
	}
}

func TestUnmatchedPath(t *testing.T) {
	s := newShell(profileStore())
	s.Replace("/nowhere")
	tt := ui.NewTester(s.View, 900, 600)
	tt.Frame()
	if s.Location() != route.Chat() || !tt.HasText("page /chat") {
		t.Fatalf("an unknown path opened %q: %q", s.Location(), tt.Texts())
	}
}

func TestSections(t *testing.T) {
	s := newShell(profileStore())
	s.AddSection(Section{
		Sidebar: func(c *ui.Context, r *ui.Router) { ui.Text(c, "one at "+r.Location()) },
		Footer:  func(c *ui.Context, r *ui.Router) { ui.Text(c, "footer at "+r.Location()) },
	})
	s.AddSection(Section{Sidebar: func(c *ui.Context, _ *ui.Router) { ui.Text(c, "two") }})
	tt := ui.NewTester(s.View, 900, 600)
	if !tt.HasText("one at "+route.Chat()) || !tt.HasText("two") || tt.HasText("footer at "+route.Chat()) {
		t.Fatalf("offline sections: %q", tt.Texts())
	}
	s.rem.Seed(remote.Snapshot{})
	s.Push(route.Task("tsk_1"))
	tt.Frame()
	if !tt.HasText("one at "+route.Task("tsk_1")) || !tt.HasText("footer at "+route.Task("tsk_1")) {
		t.Fatalf("connected sections: %q", tt.Texts())
	}
}

func TestMenuGroups(t *testing.T) {
	s := newShell(profileStore())
	for menu, ids := range map[string][]string{
		actions.MenuApp:  {"settings.open"},
		actions.MenuGo:   {"palette.open", "nav.chat", "nav.tasks", "nav.workflows", "nav.agents", "nav.projects", "nav.machines", "", "nav.back", "nav.forward"},
		actions.MenuView: {"sidebar.toggle", "theme.toggle", "data.reload"},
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
	tt := ui.NewTester(s.View, 900, 600)
	if !s.Run("nav.tasks") || s.Run("no.such") {
		t.Fatal("Run reports the wrong handlers")
	}
	tt.Frame()
	if err := tt.Click(locales.NavChat()); err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		do   func()
		want string
	}{
		{func() { s.Run("nav.back") }, route.Tasks()},
		{func() { s.Run("nav.back") }, route.Chat()},
		{func() { s.Run("nav.forward") }, route.Tasks()},
		{func() { tt.Key(0, ui.KeyForward) }, route.Chat()},
		{func() { tt.Key(0, ui.KeyBack) }, route.Tasks()},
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
	s.sendNote = func(_, title, _ string) { shown = append(shown, title) }
	s.setBadge = func(n int) { badge = n }
	now := time.Now()
	tasks := []protocol.Task{
		{ID: "j1", Agent: "coder", State: "running", Title: "One", CreatedAt: now},
		{ID: "j2", Agent: "tester", State: "running", Title: "Two", CreatedAt: now},
		{ID: "j3", Agent: "coder", State: "running", Title: "Three", CreatedAt: now},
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

	tt := ui.NewTester(s.View, 900, 600)
	s.Push(route.Task("j2"))
	tt.Frame()
	if !s.inb.Unread("j2") || badge != 1 {
		t.Fatalf("a blurred window read j2: unread %v badge %d", s.inb.IDs(), badge)
	}
	s.setFocused(true)
	if s.inb.Unread("j2") || badge != 0 {
		t.Fatalf("focus did not read j2: unread %v badge %d", s.inb.IDs(), badge)
	}
	s.Push(route.Task("j1"))
	tt.Frame()
	if s.inb.Unread("j1") {
		t.Fatalf("the route edge did not read j1: unread %v", s.inb.IDs())
	}

	tasks[2].State = "failed"
	s.rem.UpsertTask(tasks[2])
	if len(shown) != 1 {
		t.Fatalf("a focused window notified: %q", shown)
	}
}

func TestLookRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.json")
	noPost := func(func()) {}
	store := local.New(path, noPost)
	store.SetProfile("home", "http://home")
	s := newShell(store)
	if s.look.SidebarWidth != defaultSidebar || s.look.SidebarHidden || s.look.Theme != theme.Default {
		t.Fatalf("defaults = %+v", s.look)
	}
	s.Run("sidebar.toggle")
	s.look.SidebarWidth = 300
	s.saveLook()
	tt := ui.NewTester(s.View, 900, 600)
	tt.Advance(time.Second)
	if tt.HasText(locales.NavTasks()) {
		t.Fatalf("the sidebar shows after it hid: %q", tt.Texts())
	}
	if err := store.Flush(); err != nil {
		t.Fatal(err)
	}

	again := local.New(path, noPost)
	again.SetProfile("work", "http://work")
	if l := newShell(again).look; l.SidebarWidth != 300 || !l.SidebarHidden {
		t.Fatalf("restored look = %+v", l)
	}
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

	value := langSystem
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Row(c).Width(180).Children(func() {
			if next, changed := widget.Choose(c, "language", value, languages(), languageLabel); changed {
				value = next
			}
		})
	}, 500, 400)
	if err := tt.Click("跟随系统"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("简体中文"); err != nil {
		t.Fatal(err)
	}
	s := newShell(profileStore())
	s.setLanguage(value)
	if s.lang != "zh-Hans" {
		t.Fatalf("lang = %q", s.lang)
	}
}
