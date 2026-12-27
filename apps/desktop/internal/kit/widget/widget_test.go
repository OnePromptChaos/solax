package widget

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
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

func TestPendingTray(t *testing.T) {
	var steered, cancelled []string
	inputs := []protocol.PendingInput{
		{ID: "in_1", Mode: protocol.ModeFollowUp, State: protocol.InputQueued, Author: "delegate", Text: "focus BiuBot"},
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
	if tip := RuntimeModelTip(protocol.RuntimeModel{Model: "claude-opus-5-5", Effort: "high"}); tip != "" {
		t.Fatalf("tip with no runtime = %q, want none", tip)
	}
	m := protocol.RuntimeModel{Runtime: protocol.KindCodex}
	if got, want := RuntimeModelTip(m), locales.RuntimeModelTip("codex", locales.ModelDefault(), locales.EffortDefault()); got != want {
		t.Fatalf("tip = %q, want %q", got, want)
	}
	if modelName(m) != "codex" {
		t.Fatalf("name with no model = %q, want the runtime", modelName(m))
	}
}

func TestSessionConfigChipAndModelField(t *testing.T) {
	models := []protocol.ModelInfo{
		{ID: "gpt-6.3-astra", Name: "GPT-6.3 Astra", Efforts: []string{"low", "high", "ultra"}},
		{ID: "gpt-6-sol", Name: "GPT-6 Sol", Efforts: []string{"low", "high"}},
	}
	cur := ui.NewSignal(protocol.RuntimeModel{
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

func TestSessionConfigChipNoEffortAndDefaults(t *testing.T) {
	models := []protocol.ModelInfo{
		{
			ID:            "gemini-4-neon",
			Name:          "Gemini Neon",
			Description:   "Fast reasoning flagship",
			Efforts:       []string{"low", "medium", "high", "xhigh"},
			DefaultEffort: "high",
			Default:       true,
		},
		{
			ID:          "gemini-pro-orchestrator-neon",
			Name:        "Orchestrator (Neon)",
			Description: "Routes multi-step plans",
			NoEffort:    true,
		},
	}

	if got, want := modelPlaceholder(protocol.RuntimeModel{Runtime: protocol.KindAgy}, models), locales.SessionConfigDefaultOf("Gemini Neon"); got != want {
		t.Fatalf("modelPlaceholder = %q, want %q", got, want)
	}
	if got, want := defaultEffortLabel(protocol.RuntimeModel{Runtime: protocol.KindAgy}, models), locales.SessionConfigDefaultOf("high"); got != want {
		t.Fatalf("defaultEffortLabel = %q, want %q", got, want)
	}
	if got, want := RuntimeModelTipFor(protocol.RuntimeModel{Runtime: protocol.KindAgy, Model: "gemini-pro-orchestrator-neon"}, models), locales.RuntimeModelOnlyTip("agy", "Orchestrator (Neon)"); got != want {
		t.Fatalf("RuntimeModelTipFor(NoEffort) = %q, want %q", got, want)
	}
	if got, want := RuntimeModelTipFor(protocol.RuntimeModel{Runtime: protocol.KindAgy}, models), locales.RuntimeModelTip("agy", locales.SessionConfigDefaultOf("Gemini Neon"), locales.SessionConfigDefaultOf("high")); got != want {
		t.Fatalf("RuntimeModelTipFor(default) = %q, want %q", got, want)
	}

	cur := ui.NewSignal(protocol.RuntimeModel{Runtime: protocol.KindAgy})
	editable := ui.NewSignal(true)
	tt := ui.NewTester(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.End), s.Justify(s.End), s.Padding(20)).Children(func() {
			SessionConfigChip(SessionConfigSpec{
				Model:    cur.Get,
				Models:   func() []protocol.ModelInfo { return models },
				Editable: editable.Get,
				Apply: func(id acp.SessionConfigID, val string, done func(error)) {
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
	}, 640, 500)

	if err := tt.Click(locales.FieldModel()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText(locales.SessionConfigDefaultOf("Gemini Neon")) || !tt.HasText("Fast reasoning flagship") || !tt.HasText("Routes multi-step plans") {
		t.Fatalf("model popover missing runtime default or descriptions: %q", tt.Texts())
	}
	if err := tt.Click(locales.FieldEffort()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText(locales.SessionConfigDefaultOf("high")) || !tt.HasText("xhigh") {
		t.Fatalf("effort popover missing runtime default effort: %q", tt.Texts())
	}

	cur.Set(protocol.RuntimeModel{
		Runtime:       protocol.KindAgy,
		Model:         "gemini-pro-orchestrator-neon",
		Effort:        "high",
		ModelOverride: true,
	})
	tt.Frame()
	if tt.HasText(locales.FieldEffort()) || tt.HasText("xhigh") || tt.HasText("high") {
		t.Fatalf("effort trigger or popover stayed visible for NoEffort model: %q", tt.Texts())
	}
	if _, ok := tt.AccessNamed("high"); ok {
		t.Fatalf("effort button stayed accessible for NoEffort model")
	}

	editable.Set(false)
	tt.Frame()
	if !tt.HasText("Orchestrator (Neon)") || tt.HasText("high") {
		t.Fatalf("read-only chip for NoEffort model = %q, want name without effort", tt.Texts())
	}

	editable.Set(true)
	cur.Set(protocol.RuntimeModel{
		Runtime:       protocol.KindAgy,
		Model:         "gemini-4-neon",
		ModelOverride: true,
	})
	tt.Frame()
	if !tt.HasText("Gemini Neon") || !tt.HasText(locales.FieldEffort()) || tt.HasText("xhigh") {
		t.Fatalf("switching back to thinking model should show effort trigger with closed popover: %q", tt.Texts())
	}
	checkClean(t, tt)
}

func TestFilterModelsAndRowText(t *testing.T) {
	models := []protocol.ModelInfo{
		{ID: "gemini-4-neon", Name: "Gemini Neon", Description: "Best for deep reasoning"},
		{ID: "gemini-pro-orchestrator-neon", Name: "Orchestrator (Neon)", Description: "Orchestrator (Neon)", NoEffort: true},
		{ID: "glm-5.4", Provider: "magpie", Description: "Fast coding model"},
	}

	got := filterModels(models, "deep reasoning")
	if len(got) != 1 || got[0].ID != "gemini-4-neon" {
		t.Fatalf("filterModels(description) = %+v", got)
	}
	got = filterModels(models, "magpie fast")
	if len(got) != 1 || got[0].ID != "glm-5.4" {
		t.Fatalf("filterModels(provider + description) = %+v", got)
	}

	title, sub := modelRowText(models[0])
	if title != "Gemini Neon" || sub != "gemini-4-neon · Best for deep reasoning" {
		t.Fatalf("modelRowText(0) = (%q, %q)", title, sub)
	}
	title, sub = modelRowText(models[1])
	if title != "Orchestrator (Neon)" || sub != "gemini-pro-orchestrator-neon" || strings.Contains(sub, "Orchestrator") {
		t.Fatalf("modelRowText(duplicate desc) = (%q, %q)", title, sub)
	}
	title, sub = modelRowText(models[2])
	if title != "glm-5.4" || sub != "magpie · Fast coding model" {
		t.Fatalf("modelRowText(2) = (%q, %q)", title, sub)
	}

	rtModels := []protocol.ModelInfo{
		{ID: "gemini-4-neon", Name: "Gemini Neon", Efforts: []string{"low", "high"}},
		{ID: "gemini-pro-orchestrator-neon", Name: "Orchestrator (Neon)", NoEffort: true},
	}
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(300), s.Padding(8)).Children(func() {
			ModelTextFor(protocol.RuntimeModel{Runtime: protocol.KindAgy, Model: "gemini-4-neon", Effort: "high"}, rtModels)
			ModelTextFor(protocol.RuntimeModel{Runtime: protocol.KindAgy, Model: "gemini-pro-orchestrator-neon", Effort: "high"}, rtModels)
		})
	}, 320, 120)
	texts := tt.Texts()
	if !slices.Contains(texts, "Gemini Neon") || !slices.Contains(texts, "Orchestrator (Neon)") {
		t.Fatalf("ModelTextFor missing display names: %q", texts)
	}
	effortCount := 0
	for _, txt := range texts {
		if txt == "· high" {
			effortCount++
		}
	}
	if effortCount != 1 {
		t.Fatalf("ModelTextFor effort count = %d, want 1 (omitted for NoEffort): %q", effortCount, texts)
	}
	checkClean(t, tt)
}

func TestComposerMentions(t *testing.T) {
	items := []MentionItem{
		{Path: "README.md"},
		{Path: "apps", IsDirectory: true},
		{Path: "apps/desktop", IsDirectory: true},
		{Path: "apps/desktop/main.go"},
		{Path: "apps/desktop/composer.go"},
		{Path: "my dir", IsDirectory: true},
		{Path: "my dir/spec file.md"},
	}
	cmds := []command.Command{
		{Name: "compact", Description: "Compact context"},
	}
	var fetchCalls int
	var sent []string
	draft := ui.NewSignal("")

	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Justify(s.End)).Children(func() {
			Composer{
				Key:         "c",
				Placeholder: "Write",
				Draft:       draft,
				Focus:       true,
				Commands:    func() []command.Command { return cmds },
				Mentions: &MentionSource{
					Items: func(query string) ([]MentionItem, bool, string) {
						fetchCalls++
						return items, false, ""
					},
				},
				Send: func(text string) {
					sent = append(sent, text)
					draft.Set("")
				},
			}.View()
		})
	}, 800, 460)

	if fetchCalls != 0 {
		t.Fatalf("mention source fetched before @ was typed: %d", fetchCalls)
	}

	tt.Type("/comp")
	if !tt.HasText("/compact") || tt.HasText("README.md") {
		t.Fatalf("slash menu did not take priority over mentions: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	if draft.Peek() != "/compact " {
		t.Fatalf("draft after slash Tab = %q", draft.Peek())
	}

	tt.Type("@app")
	if !tt.HasText("apps/") || !tt.HasText("desktop/") {
		t.Fatalf("mention menu did not open inside slash args: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	if draft.Peek() != "/compact @apps/desktop/" {
		t.Fatalf("directory drill-down draft = %q, want '/compact @apps/desktop/'", draft.Peek())
	}
	if !tt.HasText("composer.go") || !tt.HasText("main.go") {
		t.Fatalf("mention menu did not stay open with directory children: %q", tt.Texts())
	}
	tt.Key(ui.Ctrl, ui.KeyN)
	tt.Key(ui.Ctrl, ui.KeyP)
	tt.Key(ui.Ctrl, ui.KeyN)
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if draft.Peek() != "/compact @apps/desktop/composer.go " {
		t.Fatalf("after committing child file: draft = %q", draft.Peek())
	}
	if len(sent) != 0 {
		t.Fatalf("Enter while mention menu open submitted draft: %q", sent)
	}
	if tt.HasText("main.go") {
		t.Fatalf("mention menu did not close after committing file: %q", tt.Texts())
	}

	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if len(sent) != 1 || sent[0] != "/compact @apps/desktop/composer.go" {
		t.Fatalf("sent = %q", sent)
	}

	tt.Type("@my")
	if !tt.HasText("my dir/") {
		t.Fatalf("quoted directory missing: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	if draft.Peek() != `@"my dir/"` {
		t.Fatalf("quoted dir drill-down = %q", draft.Peek())
	}
	if !tt.HasText("spec file.md") {
		t.Fatalf("quoted dir children missing: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if draft.Peek() != `@"my dir/spec file.md" ` {
		t.Fatalf("quoted file commit = %q", draft.Peek())
	}

	draft.Set("")
	tt.Frame()
	tt.Type("check @main")
	if !tt.HasText("main.go") {
		t.Fatalf("mention popup missing main.go: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if tt.HasText("main.go") {
		t.Fatalf("Escape did not dismiss mention menu: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if len(sent) != 2 || sent[1] != "check @main" {
		t.Fatalf("Enter after Esc dismiss sent = %q", sent)
	}

	tt.Type("@")
	if !tt.HasText("README.md") {
		t.Fatalf("bare @ did not open menu: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyLeft)
	tt.Frame()
	if tt.HasText("README.md") {
		t.Fatalf("moving caret before @ did not close menu: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	if !tt.HasText("README.md") {
		t.Fatalf("moving caret back after @ did not reopen menu: %q", tt.Texts())
	}
	if err := tt.Click("README.md"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if draft.Peek() != "@README.md " {
		t.Fatalf("click mention row draft = %q", draft.Peek())
	}
	checkClean(t, tt)
}

func TestComposerMentionEscapeStaysDismissedWithinToken(t *testing.T) {
	items := []MentionItem{
		{Path: "apps", IsDirectory: true},
		{Path: "apps/alice.go"},
		{Path: "README.md"},
	}
	var sent []string
	draft := ui.NewSignal("")

	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Justify(s.End)).Children(func() {
			Composer{
				Key:         "c",
				Placeholder: "Write",
				Draft:       draft,
				Focus:       true,
				Mentions: &MentionSource{
					Items: func(string) ([]MentionItem, bool, string) {
						return items, false, ""
					},
				},
				Send: func(text string) {
					sent = append(sent, text)
					draft.Set("")
				},
			}.View()
		})
	}, 800, 420)

	tt.Type("hi @a")
	if !tt.HasText("alice.go") {
		t.Fatalf("popup did not open for 'hi @a': %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if tt.HasText("alice.go") {
		t.Fatalf("Esc did not dismiss popup: %q", tt.Texts())
	}
	tt.Type("lice")
	if tt.HasText("alice.go") {
		t.Fatalf("typing inside dismissed @ token reopened popup: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if len(sent) != 1 || sent[0] != "hi @alice" {
		t.Fatalf("Enter on dismissed @ token sent = %q, want ['hi @alice']", sent)
	}

	tt.Type("hi @a")
	if !tt.HasText("alice.go") {
		t.Fatalf("popup did not open for second token: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Type(" @read")
	if !tt.HasText("README.md") {
		t.Fatalf("new @ token after space did not open popup: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	draft.Set("")
	tt.Frame()
	tt.Type("hi @a")
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Key(0, ui.KeyBackspace)
	tt.Key(0, ui.KeyBackspace)
	tt.Type("@")
	if !tt.HasText("README.md") {
		t.Fatalf("deleting @ and retyping @ did not reopen popup: %q", tt.Texts())
	}

	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Key(0, ui.KeyLeft)
	tt.Frame()
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	if !tt.HasText("README.md") {
		t.Fatalf("leaving @ token and returning did not reopen popup: %q", tt.Texts())
	}
	checkClean(t, tt)
}

func TestComposerImagesPasteDropAttachAndSend(t *testing.T) {
	dir := t.TempDir()
	finderImg := filepath.Join(dir, "finder.png")
	dropImg := filepath.Join(dir, "dropped.png")
	pngA := makeTestPNG(t, 32, 24, true, false)
	pngB := makeTestPNG(t, 48, 36, true, false)
	if err := os.WriteFile(finderImg, pngA, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dropImg, pngB, 0o600); err != nil {
		t.Fatal(err)
	}

	store := NewImageStore()
	draft := ui.NewSignal("")
	disabled := ui.NewSignal(false)
	var pickCalls int
	var failNext bool
	type sentMsg struct {
		text   string
		images int
	}
	var sent []sentMsg

	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Justify(s.End)).Children(func() {
			Composer{
				Key:         "c",
				Placeholder: "Write",
				Draft:       draft,
				Focus:       true,
				Disabled:    disabled.Get,
				Images:      store,
				ImageKey:    func() string { return "k" },
				OnPickImages: func() {
					pickCalls++
				},
				Send: func(text string) {
					pending := store.List("k")
					sent = append(sent, sentMsg{text: text, images: len(pending)})
					if !failNext {
						draft.Set("")
						store.RemoveSent("k", pending)
					}
				},
			}.View()
		})
	}, 800, 420)

	if err := tt.Click(locales.AttachImage()); err != nil || pickCalls != 1 {
		t.Fatalf("attach button click: err=%v calls=%d", err, pickCalls)
	}

	shot := transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, pngA)))
	tt.SetClipboardData(shot)
	tt.Key(ui.Cmd, ui.KeyV)
	tt.Frame()
	if store.Count("k") != 1 {
		t.Fatalf("screenshot paste count = %d, want 1", store.Count("k"))
	}
	if a, ok := tt.AccessNamed(locales.Send()); !ok || a.Disabled {
		t.Fatalf("Send button should be enabled for image-only draft: %+v", a)
	}

	failNext = true
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if len(sent) != 1 || sent[0].text != "" || sent[0].images != 1 || store.Count("k") != 1 {
		t.Fatalf("failed image-only send should retain images: sent=%+v count=%d", sent, store.Count("k"))
	}

	failNext = false
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if len(sent) != 2 || sent[1].text != "" || sent[1].images != 1 || store.Count("k") != 0 {
		t.Fatalf("successful image-only send should clear images: sent=%+v count=%d", sent, store.Count("k"))
	}

	fd, err := transfer.FileData(finderImg)
	if err != nil {
		t.Fatal(err)
	}
	fileURL, _ := fd.Items()[0].Read(transfer.FileList)
	finderClip := transfer.New(transfer.NewItem(
		transfer.Bytes(transfer.FileList, fileURL),
		transfer.Bytes(transfer.Text, []byte("finder.png")),
		transfer.Bytes(transfer.PNG, pngB),
	))
	tt.SetClipboardData(finderClip)
	tt.Key(ui.Cmd, ui.KeyV)
	tt.Frame()
	if draft.Peek() != "" || store.Count("k") != 1 || store.List("k")[0].Name != "finder.png" {
		t.Fatalf("Finder paste failed: draft=%q list=%+v", draft.Peek(), store.List("k"))
	}

	richClip := transfer.New(transfer.NewItem(
		transfer.Bytes(transfer.Text, []byte("rich text wins")),
		transfer.Bytes(transfer.PNG, pngB),
	))
	tt.SetClipboardData(richClip)
	tt.Key(ui.Cmd, ui.KeyV)
	tt.Frame()
	if draft.Peek() != "rich text wins" || store.Count("k") != 1 {
		t.Fatalf("rich text paste failed: draft=%q count=%d", draft.Peek(), store.Count("k"))
	}

	inputRect, ok := tt.Find("Write")
	if !ok {
		t.Fatal("composer input not found")
	}
	if !tt.DropFiles(inputRect.Center(), dropImg) {
		t.Fatal("DropFiles not accepted by composer")
	}
	tt.Frame()
	if store.Count("k") != 2 || store.List("k")[1].Name != "dropped.png" {
		t.Fatalf("DropFiles list = %+v", store.List("k"))
	}

	if op := tt.DropData(inputRect.Center(), transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, pngA))), transfer.Copy); op != transfer.Copy {
		t.Fatalf("DropData op = %v, want Copy", op)
	}
	tt.Frame()
	if store.Count("k") != 3 {
		t.Fatalf("DropData count = %d, want 3", store.Count("k"))
	}

	for store.Count("k") < protocol.MaxPromptImages {
		if err := store.AddBytes("k", "", "image/png", pngA); err != nil {
			t.Fatal(err)
		}
	}
	tt.SetClipboardData(shot)
	tt.Key(ui.Cmd, ui.KeyV)
	tt.Frame()
	if !tt.HasText("at most 8 images can be attached") {
		t.Fatalf("expected inline image error banner: %q", tt.Texts())
	}
	tt.Type("!")
	tt.Frame()
	if tt.HasText("at most 8 images can be attached") {
		t.Fatalf("inline image error did not clear on edit: %q", tt.Texts())
	}

	disabled.Set(true)
	tt.Frame()
	if a, ok := tt.AccessNamed(locales.AttachImage()); !ok || !a.Disabled {
		t.Fatalf("attach button not disabled when composer disabled: %+v", a)
	}
	checkClean(t, tt)
}
