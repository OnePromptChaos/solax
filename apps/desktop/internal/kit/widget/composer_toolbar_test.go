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
	info := ComposerContext{AgentIcon: icon.Bot, Agent: "coder", Project: "codes", Machine: "build-machine-01.example.org"}
	model := ui.NewSignal(protocol.RuntimeModel{Runtime: protocol.KindPi, Model: "zai/glm-5.4"})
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
	model.Set(protocol.RuntimeModel{Runtime: protocol.KindPi, Model: "anthropic/claude-sonnet-4-5", Effort: "high", ModelOverride: true})
	theme.SetFontSize(theme.MaxFontSize)
	check(false, false, true)
	click(model.Peek().Model)
	if !tt.HasText(locales.FieldModel()) {
		t.Fatal("compact model trigger did not open the model picker")
	}
	click(model.Peek().Effort)
	if !tt.HasText(locales.FieldEffort()) || !tt.HasText("medium") {
		t.Fatal("compact effort trigger did not open the effort picker")
	}
	checkClean(t, tt)
}

func TestMetaFooterNarrowLongModelNoOverlap(t *testing.T) {
	info := ComposerContext{
		AgentIcon: icon.Claude,
		Agent:     "linus",
		Project:   "solax",
		Machine:   "AustiedeMacBook-Pro.local",
	}
	model := protocol.RuntimeModel{
		Runtime: protocol.KindClaude,
		Model:   "remote-magpie/baidu-qianfan/glm-5.4",
		Effort:  "high",
	}
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Justify(s.End)).Children(func() {
			MetaFooter(func() ComposerContext { return info }, func() protocol.RuntimeModel { return model }, nil)
		})
	}, 320, 400)
	settle := func() {
		tt.Frame()
		tt.Frame()
	}
	settle()

	if !tt.HasText("linus") || tt.HasText("solax") || tt.HasText("AustiedeMacBook-Pro.local") {
		t.Fatalf("narrow footer leaked project/machine: %q", tt.Texts())
	}
	if _, ok := tt.AccessNamed(locales.TaskDetailsSection()); !ok {
		t.Fatalf("narrow footer missing details toggle: %q", tt.Texts())
	}
	agentR, ok1 := tt.Find("linus")
	modelR, ok2 := tt.Find("glm-5.4")
	if !ok1 || !ok2 {
		t.Fatalf("missing agent or shortened model: %q", tt.Texts())
	}
	if agentR.X+agentR.W >= modelR.X {
		t.Fatalf("overlap in narrow footer: agent=%+v model=%+v", agentR, modelR)
	}

	if err := tt.Click(locales.TaskDetailsSection()); err != nil {
		t.Fatal(err)
	}
	settle()
	if !tt.HasText("solax") || !tt.HasText("AustiedeMacBook-Pro.local") {
		t.Fatalf("drawer missing hidden metadata: %q", tt.Texts())
	}

	tt.Resize(760, 400)
	settle()
	if !tt.HasText("linus") || !tt.HasText("solax") || !tt.HasText("AustiedeMacBook-Pro.local") || !tt.HasText("remote-magpie/baidu-qianfan/glm-5.4") {
		t.Fatalf("wide footer missing items: %q", tt.Texts())
	}
	if _, ok := tt.AccessNamed(locales.TaskDetailsSection()); ok {
		t.Fatalf("wide footer unexpectedly showed details toggle: %q", tt.Texts())
	}
	checkClean(t, tt)
}

func TestComposerToolbarHidesEffortForNoEffortModel(t *testing.T) {
	draft := ui.NewSignal("")
	models := []protocol.ModelInfo{
		{ID: "gemini-4-neon", Name: "Gemini Neon", Efforts: []string{"low", "high"}},
		{ID: "gemini-pro-orchestrator-neon", Name: "Orchestrator (Neon)", NoEffort: true},
	}
	model := ui.NewSignal(protocol.RuntimeModel{Runtime: protocol.KindAgy, Model: "gemini-pro-orchestrator-neon", Effort: "high"})
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Justify(s.End)).Children(func() {
			Composer{
				Key: "c", Placeholder: "Write", Draft: draft,
				Config: SessionConfigSpec{
					Model:    model.Get,
					Models:   func() []protocol.ModelInfo { return models },
					Editable: func() bool { return true },
					Apply:    func(acp.SessionConfigID, string, func(error)) {},
				},
			}.View()
		})
	}, 420, 260)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("Orchestrator (Neon)") || tt.HasText("high") || tt.HasText(locales.FieldEffort()) {
		t.Fatalf("NoEffort model showed effort in composer toolbar: %q", tt.Texts())
	}
	model.Set(protocol.RuntimeModel{Runtime: protocol.KindAgy, Model: "gemini-4-neon", Effort: "high"})
	tt.Frame()
	tt.Frame()
	if !tt.HasText("Gemini Neon") || !tt.HasText("high") {
		t.Fatalf("thinking model missing effort in composer toolbar: %q", tt.Texts())
	}
	checkClean(t, tt)
}

func TestMetaFooterUsesModelDisplayNameAndOmitsNoEffort(t *testing.T) {
	info := ComposerContext{AgentIcon: icon.Agy, Agent: "agy", Project: "solax", Machine: "mbp"}
	models := []protocol.ModelInfo{
		{ID: "gemini-pro-orchestrator-neon", Name: "Orchestrator (Neon)", NoEffort: true},
	}
	model := protocol.RuntimeModel{Runtime: protocol.KindAgy, Model: "gemini-pro-orchestrator-neon", Effort: "high"}
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Justify(s.End)).Children(func() {
			MetaFooter(
				func() ComposerContext { return info },
				func() protocol.RuntimeModel { return model },
				func() []protocol.ModelInfo { return models },
			)
		})
	}, 760, 260)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("Orchestrator (Neon)") || tt.HasText("gemini-pro-orchestrator-neon") || tt.HasText("high") {
		t.Fatalf("MetaFooter did not display model name or omit NoEffort: %q", tt.Texts())
	}
	checkClean(t, tt)
}

func TestComposerToolbarWithAttachImage(t *testing.T) {
	draft := ui.NewSignal("")
	store := NewImageStore()
	info := ComposerContext{AgentIcon: icon.Claude, Agent: "coder", Project: "solax", Machine: "mbp.local"}
	model := protocol.RuntimeModel{Runtime: protocol.KindClaude, Model: "claude-sonnet-4-5", Effort: "high"}
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Justify(s.End)).Children(func() {
			Composer{
				Key:         "follow-up",
				Placeholder: "Write",
				Draft:       draft,
				Images:      store,
				Context:     func() ComposerContext { return info },
				Config: SessionConfigSpec{
					Model:    func() protocol.RuntimeModel { return model },
					Editable: func() bool { return true },
					Apply:    func(acp.SessionConfigID, string, func(error)) {},
				},
			}.View()
		})
	}, 300, 320)
	tt.Frame()
	tt.Frame()

	attachR, ok1 := tt.Find(locales.AttachImage())
	sendR, ok2 := tt.Find(locales.Send())
	agentR, ok3 := tt.Find("coder")
	if !ok1 || !ok2 || !ok3 {
		t.Fatalf("missing toolbar items: attach=%v send=%v agent=%v texts=%q", ok1, ok2, ok3, tt.Texts())
	}
	if attachR.X+attachR.W > sendR.X {
		t.Fatalf("attach button overlaps send button: attach=%+v send=%+v", attachR, sendR)
	}
	if agentR.X+agentR.W > attachR.X {
		t.Fatalf("agent overlaps attach button: agent=%+v attach=%+v", agentR, attachR)
	}
	tt.Resize(760, 320)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("solax") || !tt.HasText("mbp.local") {
		t.Fatalf("wide toolbar with attach button missing metadata: %q", tt.Texts())
	}
	checkClean(t, tt)
}
