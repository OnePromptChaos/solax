package widget

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/text"
	"github.com/austiecodes/solax/apps/desktop/locales"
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
