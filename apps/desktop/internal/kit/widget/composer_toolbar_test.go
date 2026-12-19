package widget

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/locales"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestComposerContextResize(t *testing.T) {
	t.Cleanup(func() { theme.SetFontSize(theme.DefaultFontSize) })
	const initial = "Check the draft"
	draft := ui.NewSignal(initial)
	info := ComposerContext{AgentIcon: icon.Agent, Agent: "coder", Project: "codes", Machine: "build-machine-01.example.org"}
	model := ui.NewSignal(RuntimeModel{Runtime: protocol.KindPi, Model: "zai/glm-5.4"})
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Justify(s.End)).Children(func() {
			Composer{
				Key: "follow-up", Placeholder: "Write", Draft: draft,
				Context: func() ComposerContext { return info },
				Config: SessionConfigSpec{
					Model:    model.Get,
					Editable: func() bool { return true },
					Apply:    func(acp.SessionConfigID, string, func(error)) { t.Fatal("unexpected model change") },
				},
			}.View()
		})
	}, 300, 520)
	settle := func() {
		tt.Frame()
		tt.Frame()
	}
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		settle()
	}
	check := func(project, machine, more bool) {
		t.Helper()
		settle()
		_, toggle := tt.AccessNamed(locales.TaskDetailsSection())
		if !tt.HasText(info.Agent) || tt.HasText(info.Project) != project || tt.HasText(info.Machine) != machine || toggle != more {
			t.Fatalf("incorrect context: %q", tt.Texts())
		}
		if got, ok := tt.AccessNamed("Write"); !ok || got.Value != initial || draft.Peek() != initial {
			t.Fatalf("lost draft: %+v", got)
		}
		if _, ok := tt.AccessNamed(model.Peek().Model); !ok {
			t.Fatal("model picker unavailable")
		}
		if _, ok := tt.AccessNamed(locales.Send()); !ok {
			t.Fatal("send button unavailable")
		}
	}
	check(false, false, true)
	send, _ := tt.Find(locales.Send())
	click(locales.TaskDetailsSection())
	check(true, true, true)
	if !tt.Focused("Write") {
		t.Fatal("the drawer did not focus its composer")
	}
	if got, _ := tt.Find(locales.Send()); got != send {
		t.Fatalf("send button moved from %+v to %+v", send, got)
	}
	tt.Key(0, ui.KeyEscape)
	check(false, false, true)
	tt.Resize(460, 520)
	check(true, false, true)
	click(locales.TaskDetailsSection())
	check(true, true, true)
	tt.Resize(760, 520)
	check(true, true, false)
	tt.Resize(300, 520)
	check(false, false, true)
	model.Set(RuntimeModel{Runtime: protocol.KindPi, Model: "anthropic/claude-sonnet-4-5", Effort: "high", ModelOverride: true})
	theme.SetFontSize(theme.MaxFontSize)
	check(false, false, true)
	click(model.Peek().Model)
	if !tt.HasText(locales.SessionConfigTitle()) {
		t.Fatal("compact trigger did not open the picker")
	}
	checkClean(t, tt)
}
