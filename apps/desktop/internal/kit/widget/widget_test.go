package widget

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/text"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/ir"
)

func TestComposer(t *testing.T) {
	var sent []string
	draft := ""
	view := func(c *ui.Context) {
		Composer{Key: "c", Placeholder: "Write", Draft: &draft, Focus: true, Send: func(s string) { sent = append(sent, s) }}.View(c)
	}
	tt := ui.NewTester(view, 800, 300)
	tt.Type("hello")
	tt.Key(ui.Shift, ui.KeyEnter)
	if len(sent) != 0 {
		t.Fatalf("Shift+Return sent %q", sent)
	}
	tt.Key(0, ui.KeyEnter)
	if len(sent) != 1 || sent[0] != "hello" {
		t.Fatalf("sent = %q, draft %q", sent, draft)
	}
}

func TestComposerEnterWhileBusy(t *testing.T) {
	for _, tc := range []struct {
		name           string
		busy, disabled bool
	}{{"busy", true, false}, {"disabled", false, true}} {
		t.Run(tc.name, func(t *testing.T) {
			var sent []string
			draft := ""
			view := func(c *ui.Context) {
				Composer{Key: "c", Placeholder: "Write", Draft: &draft, Focus: true, Busy: tc.busy, Disabled: tc.disabled,
					Send: func(s string) { sent = append(sent, s) }}.View(c)
			}
			tt := ui.NewTester(view, 800, 300)
			tt.Type("hello")
			tt.Key(0, ui.KeyEnter)
			tt.Frame()
			if len(sent) != 0 || draft != "hello" {
				t.Fatalf("Enter: sent = %q, draft = %q; want nothing sent and the draft unchanged", sent, draft)
			}
		})
	}
}

func TestComposerSendsTextThatOnlyMatchesUnsupportedCommands(t *testing.T) {
	var sent []string
	draft := ""
	cmds := []ir.Command{{Name: "login", Unsupported: ir.UnsupportedTerminal}}
	view := func(c *ui.Context) {
		Composer{Key: "c", Placeholder: "Write", Draft: &draft, Commands: cmds, Focus: true,
			Send: func(s string) { sent = append(sent, s); draft = "" }}.View(c)
	}
	tt := ui.NewTester(view, 800, 300)
	tt.Type("/log")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if len(sent) != 1 || sent[0] != "/log" {
		t.Fatalf("sent = %q, draft = %q; want /log sent as text", sent, draft)
	}
	tt.Type("/login")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if len(sent) != 1 || draft != "/login" {
		t.Fatalf("unsupported command: sent = %q, draft = %q; want it held", sent, draft)
	}
}

func TestComposerStop(t *testing.T) {
	var sent []string
	stops := 0
	draft := ""
	view := func(c *ui.Context) {
		Composer{Key: "c", Placeholder: "Write", Draft: &draft, Focus: true,
			Send: func(s string) { sent = append(sent, s); draft = "" }, Stop: func() { stops++ }}.View(c)
	}
	tt := ui.NewTester(view, 800, 300)
	if err := tt.Click("Stop"); err != nil || stops != 1 {
		t.Fatalf("click Stop: err %v, stops %d", err, stops)
	}
	draft = "also do this"
	tt.Frame()
	if err := tt.Click("Send"); err != nil || len(sent) != 1 || sent[0] != "also do this" || stops != 1 {
		t.Fatalf("click Send: err %v, sent %q, stops %d", err, sent, stops)
	}
	if err := tt.Click("Stop"); err != nil || stops != 2 {
		t.Fatalf("Stop after the steer: err %v, stops %d", err, stops)
	}
}

func TestComposerSlashMenuAndUnsupported(t *testing.T) {
	var sent []string
	draft := ""
	cmds := []ir.Command{
		{Name: "new", Description: "Start a new session", Aliases: []string{"clear", "reset"}, Scope: ir.CommandScopeSuper},
		{Name: "compact", Description: "Compact context", ArgsHint: "[instructions]"},
		{Name: "vim", Description: "Toggle Vim mode", Unsupported: ir.UnsupportedTerminal},
	}
	view := func(c *ui.Context) {
		Composer{
			Key: "c", Placeholder: "Write", Draft: &draft, Commands: cmds, Focus: true,
			Send: func(s string) { sent = append(sent, s); draft = "" },
		}.View(c)
	}
	tt := ui.NewTester(view, 800, 420)
	tt.Type("/")
	if !tt.HasText("/new") || !tt.HasText("/compact") || !tt.HasText("/vim") || !tt.HasText(locales.CommandTerminalOnly()) {
		t.Fatalf("slash menu missing items: %q", tt.Texts())
	}

	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	if draft != "/compact " {
		t.Fatalf("after Down+Tab: draft = %q, want '/compact '", draft)
	}
	tt.Type("keep tests")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if len(sent) != 1 || sent[0] != "/compact keep tests" || draft != "" {
		t.Fatalf("after compact send: sent = %q, draft = %q", sent, draft)
	}

	tt.Type("/new")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if len(sent) != 2 || sent[1] != "/new" {
		t.Fatalf("exact /new send: sent = %q, draft = %q", sent, draft)
	}

	tt.Type("/vim")
	tt.Frame()
	if !tt.HasText(locales.CommandUnsupportedHint("vim")) {
		t.Fatalf("missing unsupported hint: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if len(sent) != 2 || draft != "/vim" {
		t.Fatalf("unsupported command sent or cleared: sent = %q, draft = %q", sent, draft)
	}
}

func TestConfirm(t *testing.T) {
	var cf Confirm
	tt := ui.NewTester(cf.View, 800, 600)
	ran := 0
	cf.Ask(Question{Title: "Sure?", Detail: "It cannot be undone.", Action: "Do it", Destroy: true, Run: func() { ran++ }})
	tt.Frame()
	if !tt.HasText("Sure?") || !tt.HasText("Cancel") {
		t.Fatalf("no question: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if ran != 1 || tt.HasText("Sure?") {
		t.Fatalf("Return: ran %d, texts %q", ran, tt.Texts())
	}

	cf.Ask(Question{Title: "Stop it?", Action: "Stop", Keep: "Keep going", Run: func() { ran++ }})
	tt.Frame()
	if err := tt.Click("Keep going"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if ran != 1 || tt.HasText("Stop it?") {
		t.Fatalf("Keep: ran %d, texts %q", ran, tt.Texts())
	}

	cf.Ask(Question{Title: "Again?", Action: "Again", Run: func() {
		cf.Ask(Question{Title: "Really?", Action: "Yes", Run: func() { ran++ }})
	}})
	tt.Frame()
	if err := tt.Click("Again"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("Really?") {
		t.Fatalf("a question asked from Run did not open: %q", tt.Texts())
	}
}

func TestHeaderChrome(t *testing.T) {
	t.Cleanup(func() { SetChrome(Chrome{}) })
	toggles := 0
	shown := float32(1)
	view := func(c *ui.Context) {
		SetChrome(Chrome{SidebarShown: shown, ToggleSidebar: func() { toggles++ }})
		Header(c, PageSpec{Title: "Tasks", Sub: "3 tasks"})
	}
	tt := ui.NewTester(view, 800, 200)
	tt.SetTitleBar(ui.TitleBar{Height: 28, Left: 78})
	tt.Frame()
	show := text.Tip(locales.ShowSidebar(), "sidebar.toggle")
	open, _ := tt.Find("Tasks")
	if err := tt.Click(show); err == nil || toggles != 0 {
		t.Fatalf("an open sidebar shows %q: toggles %d", show, toggles)
	}

	shown = 0.2
	tt.Frame()
	closed, _ := tt.Find("Tasks")
	if closed.X <= open.X+78-Gutter {
		t.Fatalf("the title does not make room for the window buttons: %v, then %v", open, closed)
	}
	if err := tt.Click(show); err != nil || toggles != 1 {
		t.Fatalf("click %q: err %v, toggles %d", show, err, toggles)
	}
}

func TestMissing(t *testing.T) {
	var opened []string
	open := func(loc string) { opened = append(opened, loc) }
	spec := MissingSpec{Icon: icon.Tasks, ID: "tsk_9", Title: "Task not found", Open: open}
	rt := ui.NewRouter(route.Task("tsk_9"))
	rt.Transition = ui.TransitionNone
	tt := ui.NewTester(func(c *ui.Context) {
		rt.View(c, func(r *ui.Route) {
			if r.Path() == route.Task("tsk_9") {
				Missing(c, spec)
				return
			}
			ui.Text(c, "page "+r.Path())
		})
	}, 800, 600)
	if !tt.HasText(locales.Loading()) || tt.HasText(locales.OfflineTitle()) {
		t.Fatalf("not loading: %q", tt.Texts())
	}

	spec.Offline = true
	tt.Frame()
	if !tt.HasText(locales.OfflineTitle()) || !tt.HasText(locales.OfflineDetail()) {
		t.Fatalf("not offline: %q", tt.Texts())
	}
	spec.Error = "connection refused"
	tt.Frame()
	if !tt.HasText("connection refused") || tt.HasText(locales.OfflineDetail()) {
		t.Fatalf("no error detail: %q", tt.Texts())
	}
	if err := tt.Click(locales.OpenSettings()); err != nil || len(opened) != 1 || opened[0] != route.Settings() {
		t.Fatalf("Open Settings opened %q: %v", opened, err)
	}

	spec = MissingSpec{Icon: icon.Tasks, ID: "tsk_9", Loaded: true, Gone: true, Offline: true, Title: "Task not found", Open: open}
	tt.Frame()
	if !tt.HasText("Task not found") || !tt.HasText("tsk_9") || tt.HasText(locales.OfflineTitle()) || tt.HasText(locales.OpenSettings()) {
		t.Fatalf("not gone: %q", tt.Texts())
	}
}

func TestPanelChrome(t *testing.T) {
	t.Cleanup(func() { SetChrome(Chrome{}) })
	panel := ui.NewRouter(route.Workflow("wfl_1"))
	panel.Transition = ui.TransitionNone
	wide, closed, shown := 0, 0, 0
	view := func(c *ui.Context) {
		SetChrome(Chrome{SidebarShown: 1, Panel: panel, PanelShown: closed == 0,
			ShowPanel: func() { shown++ }, WidenPanel: func() { wide++ }, ClosePanel: func() { closed++ }})
		ui.Row(c).Fill().Children(func() {
			ui.Column(c).Grow(1).Children(func() { Header(c, PageSpec{Title: "Solax"}) })
			ui.Column(c).Width(400).Children(func() {
				panel.View(c, func(r *ui.Route) { Header(c, PageSpec{Title: "page " + r.Path()}) })
			})
		})
	}
	tt := ui.NewTester(view, 1000, 200)
	back := locales.ActionBack()
	closeTip := text.Tip(locales.ClosePanel(), "panel.toggle")
	if tt.HasText(back) || !tt.HasText("page "+route.Workflow("wfl_1")) {
		t.Fatalf("a new panel shows %q: %q", back, tt.Texts())
	}
	if _, ok := tt.Find(closeTip); !ok {
		t.Fatalf("no close button: %q", tt.Texts())
	}
	panel.Push(route.Task("tsk_1"))
	tt.Frame()
	if err := tt.Click(back); err != nil || panel.Location() != route.Workflow("wfl_1") {
		t.Fatalf("back in the panel opened %q: %v", panel.Location(), err)
	}
	if err := tt.Click(locales.WidenPanel()); err != nil || wide != 1 {
		t.Fatalf("widen: %v, %d", err, wide)
	}
	if err := tt.Click(closeTip); err != nil || closed != 1 {
		t.Fatalf("close: %v, %d", err, closed)
	}
	tt.Frame()
	if err := tt.Click(text.Tip(locales.ShowPanel(), "panel.toggle")); err != nil || shown != 1 {
		t.Fatalf("show: %v, %d", err, shown)
	}
}
