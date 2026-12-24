package widget

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/text"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/command"
	"github.com/austiecodes/solax/pkg/protocol"
)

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

func TestComposer(t *testing.T) {
	var sent []string
	draft := ui.NewSignal("")
	view := func() {
		Composer{Key: "c", Placeholder: "Write", Draft: draft, Focus: true, Send: func(s string) { sent = append(sent, s) }}.View()
	}
	tt := ui.NewTester(view, 800, 300)
	tt.Type("hello")
	tt.Key(ui.Shift, ui.KeyEnter)
	if len(sent) != 0 {
		t.Fatalf("Shift+Return sent %q", sent)
	}
	tt.Key(0, ui.KeyEnter)
	if len(sent) != 1 || sent[0] != "hello" {
		t.Fatalf("sent = %q, draft %q", sent, draft.Peek())
	}
	checkClean(t, tt)
}

func TestComposerEnterWhileBusy(t *testing.T) {
	for _, tc := range []struct {
		name           string
		busy, disabled bool
	}{{"busy", true, false}, {"disabled", false, true}} {
		t.Run(tc.name, func(t *testing.T) {
			var sent []string
			draft := ui.NewSignal("")
			view := func() {
				Composer{
					Key: "c", Placeholder: "Write", Draft: draft, Focus: true,
					Busy:     func() bool { return tc.busy },
					Disabled: func() bool { return tc.disabled },
					Send:     func(s string) { sent = append(sent, s) },
				}.View()
			}
			tt := ui.NewTester(view, 800, 300)
			tt.Type("hello")
			tt.Key(0, ui.KeyEnter)
			tt.Frame()
			if len(sent) != 0 || draft.Peek() != "hello" {
				t.Fatalf("Enter: sent = %q, draft = %q; want nothing sent and the draft unchanged", sent, draft.Peek())
			}
			checkClean(t, tt)
		})
	}
}

func TestComposerSendsTextThatOnlyMatchesUnsupportedCommands(t *testing.T) {
	var sent []string
	draft := ui.NewSignal("")
	cmds := []command.Command{{Name: "login", Unsupported: command.UnsupportedTerminal}}
	view := func() {
		Composer{
			Key: "c", Placeholder: "Write", Draft: draft,
			Commands: func() []command.Command { return cmds }, Focus: true,
			Send: func(s string) { sent = append(sent, s); draft.Set("") },
		}.View()
	}
	tt := ui.NewTester(view, 800, 300)
	tt.Type("/log")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if len(sent) != 1 || sent[0] != "/log" {
		t.Fatalf("sent = %q, draft = %q; want /log sent as text", sent, draft.Peek())
	}
	tt.Type("/login")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if len(sent) != 1 || draft.Peek() != "/login" {
		t.Fatalf("unsupported command: sent = %q, draft = %q; want it held", sent, draft.Peek())
	}
	checkClean(t, tt)
}

func TestComposerStop(t *testing.T) {
	var sent []string
	stops := 0
	draft := ui.NewSignal("")
	stopping := ui.NewSignal(false)
	view := func() {
		Composer{
			Key: "c", Placeholder: "Write", Draft: draft, Focus: true,
			Stopping: stopping.Get,
			Send:     func(s string) { sent = append(sent, s); draft.Set("") },
			Stop:     func() { stops++ },
		}.View()
	}
	tt := ui.NewTester(view, 800, 300)
	if err := tt.Click("Stop"); err != nil || stops != 1 {
		t.Fatalf("click Stop: err %v, stops %d", err, stops)
	}
	draft.Set("also do this")
	tt.Frame()
	// Stop stays reachable alongside Send even when a draft is present.
	if err := tt.Click("Stop"); err != nil || stops != 2 {
		t.Fatalf("click Stop with non-empty draft: err %v, stops %d", err, stops)
	}
	if err := tt.Click("Send"); err != nil || len(sent) != 1 || sent[0] != "also do this" || stops != 2 {
		t.Fatalf("click Send: err %v, sent %q, stops %d", err, sent, stops)
	}
	stopping.Set(true)
	tt.Frame()
	if err := tt.Click("Stop"); err != nil || stops != 2 {
		t.Fatalf("disabled Stop fired while stopping: err %v, stops %d", err, stops)
	}
	stopping.Set(false)
	tt.Frame()
	if err := tt.Click("Stop"); err != nil || stops != 3 {
		t.Fatalf("Stop after clearing stopping: err %v, stops %d", err, stops)
	}
	checkClean(t, tt)
}

func TestComposerSlashMenuAndUnsupported(t *testing.T) {
	var sent []string
	draft := ui.NewSignal("")
	cmds := []command.Command{
		{Name: "new", Description: "Start a new session", Aliases: []string{"clear", "reset"}, Scope: command.ScopeSuper},
		{Name: "compact", Description: "Compact context", ArgsHint: "[instructions]"},
		{Name: "vim", Description: "Toggle Vim mode", Unsupported: command.UnsupportedTerminal},
	}
	view := func() {
		Composer{
			Key: "c", Placeholder: "Write", Draft: draft,
			Commands: func() []command.Command { return cmds }, Focus: true,
			Send: func(s string) { sent = append(sent, s); draft.Set("") },
		}.View()
	}
	tt := ui.NewTester(view, 800, 420)
	tt.Type("/")
	if !tt.HasText("/new") || !tt.HasText("/compact") || !tt.HasText("/vim") || !tt.HasText(locales.CommandTerminalOnly()) {
		t.Fatalf("slash menu missing items: %q", tt.Texts())
	}

	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	if draft.Peek() != "/compact " {
		t.Fatalf("after Down+Tab: draft = %q, want '/compact '", draft.Peek())
	}
	tt.Type("keep tests")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if len(sent) != 1 || sent[0] != "/compact keep tests" || draft.Peek() != "" {
		t.Fatalf("after compact send: sent = %q, draft = %q", sent, draft.Peek())
	}

	tt.Type("/new")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if len(sent) != 2 || sent[1] != "/new" {
		t.Fatalf("exact /new send: sent = %q, draft = %q", sent, draft.Peek())
	}

	tt.Type("/vim")
	tt.Frame()
	if !tt.HasText(locales.CommandUnsupportedHint("vim")) {
		t.Fatalf("missing unsupported hint: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if len(sent) != 2 || draft.Peek() != "/vim" {
		t.Fatalf("unsupported command sent or cleared: sent = %q, draft = %q", sent, draft.Peek())
	}
	checkClean(t, tt)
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
	checkClean(t, tt)
}

func TestHeaderChrome(t *testing.T) {
	t.Cleanup(func() { SetChrome(Chrome{}) })
	toggles := 0
	shown := ui.NewSignal(float32(1))
	SetChrome(Chrome{SidebarShown: shown.Get, ToggleSidebar: func() { toggles++ }})
	view := func() {
		Header(PageSpec{Title: "Tasks", Sub: "3 tasks"})
	}
	tt := ui.NewTester(view, 800, 200)
	tt.SetTitleBar(ui.TitleBar{Height: 28, Left: 78})
	tt.Frame()
	show := text.Tip(locales.ShowSidebar(), "sidebar.toggle")
	open, _ := tt.Find("Tasks")
	if err := tt.Click(show); err == nil || toggles != 0 {
		t.Fatalf("an open sidebar shows %q: toggles %d", show, toggles)
	}

	shown.Set(0.2)
	tt.Frame()
	closed, _ := tt.Find("Tasks")
	if closed.X <= open.X+78-Gutter {
		t.Fatalf("the title does not make room for the window buttons: %v, then %v", open, closed)
	}
	if err := tt.Click(show); err != nil || toggles != 1 {
		t.Fatalf("click %q: err %v, toggles %d", show, err, toggles)
	}
	checkClean(t, tt)
}

func TestMissing(t *testing.T) {
	var opened []string
	open := func(loc string) { opened = append(opened, loc) }
	spec := ui.NewSignalFunc(MissingSpec{Icon: icon.Tasks, ID: "tsk_9", Title: "Task not found", Open: open}, nil)
	rt := ui.NewRouter(route.Task("tsk_9"))
	rt.Transition = ui.PageNone
	tt := ui.NewTester(func() {
		rt.View(func(r *ui.Route) {
			if r.Path() == route.Task("tsk_9") {
				Missing(spec.Get)
				return
			}
			ui.Text("page " + r.Path())
		})
	}, 800, 600)
	if !tt.HasText(locales.Loading()) || tt.HasText(locales.OfflineTitle()) {
		t.Fatalf("not loading: %q", tt.Texts())
	}

	cur := spec.Peek()
	cur.Offline = true
	spec.Set(cur)
	tt.Frame()
	if !tt.HasText(locales.OfflineTitle()) || !tt.HasText(locales.OfflineDetail()) {
		t.Fatalf("not offline: %q", tt.Texts())
	}
	cur.Error = "connection refused"
	spec.Set(cur)
	tt.Frame()
	if !tt.HasText("connection refused") || tt.HasText(locales.OfflineDetail()) {
		t.Fatalf("no error detail: %q", tt.Texts())
	}
	if err := tt.Click(locales.OpenSettings()); err != nil || len(opened) != 1 || opened[0] != route.Settings {
		t.Fatalf("Open Settings opened %q: %v", opened, err)
	}

	spec.Set(MissingSpec{Icon: icon.Tasks, ID: "tsk_9", Loaded: true, Gone: true, Offline: true, Title: "Task not found", Open: open})
	tt.Frame()
	if !tt.HasText("Task not found") || !tt.HasText("tsk_9") || tt.HasText(locales.OfflineTitle()) || tt.HasText(locales.OpenSettings()) {
		t.Fatalf("not gone: %q", tt.Texts())
	}
	checkClean(t, tt)
}

func TestPanelChrome(t *testing.T) {
	t.Cleanup(func() { SetChrome(Chrome{}) })
	panel := ui.NewRouter(route.Workflow("wfl_1"))
	panel.Transition = ui.PageNone
	wide, closed, shown := 0, 0, 0
	panelOpen := ui.NewSignal(true)
	SetChrome(Chrome{
		SidebarShown: func() float32 { return 1 },
		Panel:        panel,
		PanelShown:   panelOpen.Get,
		ShowPanel:    func() { shown++ },
		WidenPanel:   func() { wide++ },
		ClosePanel:   func() { closed++; panelOpen.Set(false) },
	})
	view := func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Column().Style(s.Grow(1)).Children(func() { Header(PageSpec{Title: "Solax"}) })
			ui.Column().Style(s.Width(400)).Children(func() {
				panel.View(func(r *ui.Route) {
					WithPanel(func() {
						Header(PageSpec{Title: "page " + r.Path()})
					})
				})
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
	checkClean(t, tt)
}

func TestPendingTray(t *testing.T) {
	var steered, cancelled []string
	inputs := []protocol.PendingInput{
		{ID: "in_1", Mode: protocol.ModeFollowUp, State: protocol.InputQueued, Author: "super", Text: "focus BiuBot"},
		{ID: "in_2", Mode: protocol.ModeSteer, State: protocol.InputSteering, Author: "human", Text: "check callback"},
	}
	spec := PendingSpec{
		CanSteer: func() bool { return true },
		ShowFrom: true,
		Inputs:   func() []protocol.PendingInput { return inputs },
		Steer:    func(id string) { steered = append(steered, id) },
		Cancel:   func(id string) { cancelled = append(cancelled, id) },
	}
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() { PendingTray(spec) })
	}, 800, 300)
	for _, want := range []string{"focus BiuBot", "check callback", locales.StagedQueued(), locales.StagedSteering(), locales.ParentSession(), locales.StagedSteerNow()} {
		if !tt.HasText(want) {
			t.Fatalf("staging tray missing %q: %q", want, tt.Texts())
		}
	}
	if err := tt.Click(locales.StagedSteerNow()); err != nil || len(steered) != 1 || steered[0] != "in_1" {
		t.Fatalf("click Steer now: err %v, steered %q", err, steered)
	}
	if err := tt.Click(locales.StagedCancel()); err != nil || len(cancelled) != 1 || cancelled[0] != "in_1" {
		t.Fatalf("click Cancel: err %v, cancelled %q", err, cancelled)
	}
	checkClean(t, tt)
}

func TestRuntimeModelTip(t *testing.T) {
	if tip := (RuntimeModel{Model: "claude-opus-5-5", Effort: "high"}).Tip(); tip != "" {
		t.Fatalf("tip with no runtime = %q, want none", tip)
	}
	m := RuntimeModel{Runtime: protocol.KindCodex}
	if got, want := m.Tip(), locales.RuntimeModelTip("codex", locales.ModelDefault(), locales.EffortDefault()); got != want {
		t.Fatalf("tip = %q, want %q", got, want)
	}
	if m.name() != "codex" {
		t.Fatalf("name with no model = %q, want the runtime", m.name())
	}
}

func TestSessionConfigChipAndModelField(t *testing.T) {
	models := []protocol.ModelInfo{
		{ID: "gpt-6.3-astra", Name: "GPT-6.3 Astra", Efforts: []string{"low", "high", "ultra"}},
		{ID: "gpt-6-sol", Name: "GPT-6 Sol", Efforts: []string{"low", "high"}},
	}
	cur := ui.NewSignal(RuntimeModel{
		Runtime: protocol.KindCodex, Model: "gpt-6.3-astra", Effort: "low",
		DefaultModel: "gpt-6.3-astra", DefaultEffort: "low",
	})
	var applied [][2]string
	tt := ui.NewTester(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.End), s.Justify(s.End), s.Padding(20)).Children(func() {
			SessionConfigChip(SessionConfigSpec{
				Model:    cur.Get,
				Models:   func() []protocol.ModelInfo { return models },
				Editable: func() bool { return true },
				Apply: func(id acp.SessionConfigID, val string, done func(error)) {
					applied = append(applied, [2]string{string(id), val})
					m := cur.Peek()
					if id == protocol.ConfigModel {
						m.Model, m.ModelOverride = val, val != ""
					} else {
						m.Effort, m.EffortOverride = val, val != ""
					}
					cur.Set(m)
					done(nil)
				},
			})
		})
	}, 600, 500)
	if err := tt.Click("GPT-6.3 Astra"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("GPT-6 Sol") || tt.HasText("ultra") {
		t.Fatalf("model popover should list probed models without inline effort pills: %q", tt.Texts())
	}
	if err := tt.Click("GPT-6 Sol"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	// Model popover closes after picking a model; open the separate Effort picker.
	if err := tt.Click("low"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText(locales.FieldEffort()) || !tt.HasText("high") {
		t.Fatalf("effort popover missing options: %q", tt.Texts())
	}
	if err := tt.Click("high"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(applied) != 2 || applied[0] != [2]string{"model", "gpt-6-sol"} || applied[1] != [2]string{"effort", "high"} {
		t.Fatalf("applied = %+v", applied)
	}
	// Reset model and effort independently from their respective popovers.
	if err := tt.Click("GPT-6 Sol"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click(locales.SessionConfigReset()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if cur.Peek().ModelOverride || !cur.Peek().EffortOverride {
		t.Fatalf("resetting model should preserve effort override: %+v", cur.Peek())
	}
	if err := tt.Click("high"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click(locales.SessionConfigReset()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if cur.Peek().ModelOverride || cur.Peek().EffortOverride {
		t.Fatalf("reset did not clear overrides: %+v", cur.Peek())
	}

	picked := ui.NewSignal("")
	mt := ui.NewTester(func() {
		ui.Column().Style(s.Width(400), s.Height(400), s.Padding(12)).Children(func() {
			ui.Row().Style(s.Width(280)).Children(func() {
				ModelField(picked, models, locales.ModelDefault())
			})
		})
	}, 400, 400)
	if err := mt.Click(locales.ModelDefault()); err != nil {
		t.Fatal(err)
	}
	mt.Frame()
	if err := mt.Click("GPT-6 Sol"); err != nil {
		t.Fatal(err)
	}
	mt.Frame()
	if picked.Peek() != "gpt-6-sol" {
		t.Fatalf("ModelField picked = %q, want gpt-6-sol", picked.Peek())
	}
}
