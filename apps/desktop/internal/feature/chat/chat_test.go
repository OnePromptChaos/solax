package chat

import (
	"os"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/data/remote/remotetest"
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

func sample() remote.Snapshot {
	now := time.Now()
	ses := remote.Session{Events: []protocol.Event{remotetest.Event(1, now, protocol.UserMessage("m1", "hello"))}}
	remotetest.AddReport(&ses, "task", "tsk_3", "coder", "done", "")
	remotetest.AddReport(&ses, "workflow", "wfl_1", "fix-until-pass", "waiting", "Ship it?")
	return remote.Snapshot{
		Tasks: []protocol.Task{{ID: "tsk_3", TargetKind: protocol.TargetBot, Bot: "coder", State: "done", Title: "You are doing a README pass", CreatedAt: now}},
		Workflows: protocol.WorkflowList{Runs: []protocol.Workflow{
			{ID: "wfl_1", Name: "fix-until-pass", Title: "fix-until-pass", State: "waiting", CreatedAt: now},
		}},
		Chats:    []protocol.Chat{{ID: "cht_main", SessionID: "ses_sup"}},
		Sessions: map[string]remote.Session{"ses_sup": ses},
	}
}

func open(t *testing.T, snap remote.Snapshot) (*Page, *remote.State, *[]string, *ui.Tester) {
	t.Helper()
	rem := remote.New(func(fn func()) { fn() })
	rem.Seed(snap)
	opened := &[]string{}
	p := New(rem, func(loc string) { *opened = append(*opened, loc) })
	rt := ui.NewRouter(route.ChatPath("cht_main"))
	rt.Transition = ui.PageNone
	tt := ui.NewTester(func() {
		rt.View(func(r *ui.Route) {
			if r.Match("/chat/{id}") {
				p.View(r)
				return
			}
			ui.Text("page " + r.Path())
		})
	}, 1000, 900)
	tt.Advance(time.Second)
	return p, rem, opened, tt
}

func TestEventCardsOpen(t *testing.T) {
	_, _, opened, tt := open(t, sample())
	if !tt.HasText(locales.OpenWorkflow()) || !tt.HasText("You are doing a README pass") || !tt.HasText("Ship it?") {
		t.Fatalf("the cards lack their lines: %q", tt.Texts())
	}
	if err := tt.Click(locales.OpenWorkflow()); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("You are doing a README pass"); err != nil {
		t.Fatal(err)
	}
	if want := []string{route.Workflow("wfl_1"), route.Task("tsk_3")}; !slices.Equal(*opened, want) {
		t.Fatalf("the cards opened %q, want %q", *opened, want)
	}
	if !tt.HasText("hello") {
		t.Fatalf("a card click left the chat: %q", tt.Texts())
	}
}

func TestSidebar(t *testing.T) {
	now := time.Now()
	rem := remote.New(func(fn func()) { fn() })
	snap := sample()
	snap.Chats = []protocol.Chat{
		{ID: "cht_1", Title: "Desktop layout", Busy: true, UpdatedAt: now},
		{ID: "cht_2", Title: "Auth review", UpdatedAt: now.Add(-time.Hour)},
	}
	rem.Seed(snap)
	var opened []string
	p := New(rem, func(loc string) { opened = append(opened, loc) })
	tt := ui.NewTester(func() {
		ui.ScrollView().Style(s.Width(280), s.Height(600)).Children(func() {
			p.SidebarSection(func(loc string) bool { return loc == route.ChatPath("cht_1") })
		})
	}, 280, 600)
	if !tt.HasText(locales.ArchivedChats()) || !tt.HasText("Desktop layout") || !tt.HasText("Auth review") || tt.HasText("solax · mbp") {
		t.Fatalf("sidebar missing chats: %q", tt.Texts())
	}
	if err := tt.Click(locales.ArchivedChats()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.HasText("Desktop layout") {
		t.Fatalf("collapsing the archive did not hide rows: %q", tt.Texts())
	}
	if err := tt.Click(locales.ArchivedChats()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("Auth review"); err != nil {
		t.Fatal(err)
	}
	if len(opened) != 1 || opened[0] != route.ChatPath("cht_2") {
		t.Fatalf("opened = %q", opened)
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked: %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("static effects: %v", se)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("owned writes: %v", ow)
	}
}

func TestReadOnlyArchive(t *testing.T) {
	for _, lang := range []string{"en", "zh-Hans"} {
		t.Run(lang, func(t *testing.T) {
			setTestLocale(lang)
			t.Cleanup(func() { setTestLocale("en") })
			snap := sample()
			snap.Chats[0].Busy = true
			snap.Chats[0].Title = "An archived conversation"
			_, _, opened, tt := open(t, snap)
			for _, label := range []string{locales.ArchiveReadOnly(), "An archived conversation", "hello"} {
				if !tt.HasText(label) {
					t.Fatalf("missing %q, got %q", label, tt.Texts())
				}
			}
			for _, label := range []string{locales.Send(), locales.Stop(), locales.WorkflowAnswer(), "Rename chat", "New chat"} {
				if _, found := tt.AccessNamed(label); found {
					t.Fatalf("archive has control %q", label)
				}
			}
			if err := tt.Click(locales.ProjectNewSession()); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(*opened, []string{route.Projects}) {
				t.Fatalf("new session opened %v", *opened)
			}
		})
	}
}

func TestArchiveRoutes(t *testing.T) {
	rem := remote.New(func(fn func()) { fn() })
	snap := sample()
	snap.Chats = append(snap.Chats, protocol.Chat{ID: "other", Title: "Other", SessionID: "other-session"})
	snap.Sessions["other-session"] = remote.Session{Events: []protocol.Event{remotetest.Event(1, time.Now(), protocol.UserMessage("m1", "world"))}}
	rem.Seed(snap)
	p := New(rem, nil)
	rt := ui.NewRouter(route.Chat)
	rt.Transition = ui.PageNone
	widget.SetChrome(widget.Chrome{Main: rt})
	t.Cleanup(func() { widget.SetChrome(widget.Chrome{}) })
	tt := ui.NewTester(func() {
		rt.View(func(r *ui.Route) {
			if r.Match(route.Chat) || r.Match("/chat/{id}") {
				p.View(r)
				return
			}
			ui.Text("page " + r.Path())
		})
	}, 1000, 900)
	tt.Frame()
	if rt.Location() != route.Home {
		t.Fatalf("legacy chat home opened %q", rt.Location())
	}
	for _, tc := range []struct{ id, want string }{{"other", "world"}, {"cht_main", "hello"}, {"missing", locales.ChatNotFound()}} {
		rt.Push(route.ChatPath(tc.id))
		tt.Advance(time.Second)
		if !tt.HasText(tc.want) {
			t.Fatalf("archive %s missing %q: %q", tc.id, tc.want, tt.Texts())
		}
	}
}

func TestEmptyArchiveHasNoSidebarSection(t *testing.T) {
	rem := remote.New(func(fn func()) { fn() })
	rem.Seed(remote.Snapshot{})
	p := New(rem, nil)
	tt := ui.NewTester(func() { p.SidebarSection(func(string) bool { return false }) }, 280, 500)
	if tt.HasText(locales.ArchivedChats()) {
		t.Fatalf("empty archive heading: %q", tt.Texts())
	}
}
