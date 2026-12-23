package projects

import (
	"errors"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/protocol"
)

func sessionSample() remote.Snapshot {
	snap := sample()
	snap.Machines[0].Runtimes = []protocol.RuntimeProbe{
		{Kind: protocol.KindClaude, Version: "2.1.0", OK: true},
		{Kind: protocol.KindCodex, Version: "0.48.0", OK: true},
		{Kind: protocol.KindPi, Problem: "not found"},
	}
	snap.Bots = []protocol.Bot{
		{ID: "bot_1", Name: "Coder", MachineID: "mac_1", Runtime: protocol.KindCodex, Online: true},
		{ID: "bot_2", Name: "Coder", MachineID: "mac_2", Runtime: protocol.KindClaude, Online: true},
		{ID: "bot_3", Name: "Planner", MachineID: "mac_1", Runtime: protocol.KindPi, Online: true, Model: "planner-model", Effort: "high"},
		{ID: "bot_4", Name: "Reviewer", MachineID: "mac_1", Runtime: protocol.KindClaude},
	}
	return snap
}

func (h *harness) checkStart(t *testing.T, enabled bool) {
	t.Helper()
	if a, ok := h.tt.AccessNamed(locales.ProjectSessionStart()); !ok || a.Disabled == enabled {
		t.Fatalf("want start enabled %v, got %+v, screen %q", enabled, a, h.tt.Texts())
	}
}

func TestProjectSessionPicker(t *testing.T) {
	snap := sessionSample()
	h := open(t, snap, route.NewSessionIn("prj_1"))
	// Direct runtime claude is selected automatically; send stays disabled until text is entered.
	if !h.tt.HasText("claude") || !h.tt.HasText("solax") {
		t.Fatalf("direct new-session view missing runtime or project: %q", h.tt.Texts())
	}
	h.checkStart(t, false)
	h.click(t, locales.ProjectSessionPrompt())
	h.tt.Type("Review the patch")
	h.checkStart(t, true)

	// Open the inline target popover and inspect ready runtimes + machine bots.
	h.click(t, "claude · 2.1.0")
	botCoder := locales.SessionBotTag() + " · Coder (codex)"
	botPlanner := locales.SessionBotTag() + " · Planner (pi)"
	botOther := locales.SessionBotTag() + " · Coder (claude)"
	if !h.tt.HasText("codex") || !h.tt.HasText("Coder") || !h.tt.HasText("Planner") || h.tt.HasText(botOther) {
		t.Fatalf("wrong options for mac_1: %q", h.tt.Texts())
	}
	offline := locales.SessionBotTag() + " · Reviewer (claude) · " + locales.Offline()
	h.click(t, offline)
	h.checkStart(t, false)
	h.click(t, offline)
	h.click(t, botPlanner)
	h.checkStart(t, true)
	if !h.tt.HasText("planner-model") || !h.tt.HasText("· high") {
		t.Fatalf("missing bot defaults: %q", h.tt.Texts())
	}

	other := snap.Bots[2]
	other.Online = false
	h.p.rem.UpsertBot(other)
	h.tt.Frame()
	h.checkStart(t, false)
	other.Online = true
	other.MachineID = "mac_2"
	h.p.rem.UpsertBot(other)
	h.tt.Frame()
	// Moving the selected bot off mac_1 falls back to the first ready direct runtime.
	h.checkStart(t, true)
	h.click(t, "claude · 2.1.0")
	h.click(t, botCoder)
	h.checkStart(t, true)

	var got error
	h.p.rem.OnError = func(err error) { got = err }
	h.click(t, locales.ProjectSessionStart())
	if !errors.Is(got, remote.ErrNoClient) || !h.tt.HasText(locales.ProjectSessionFailed()) || len(h.opened) != 0 {
		t.Fatalf("failed submission: %v, opened %v, screen %q", got, h.opened, h.tt.Texts())
	}
	if a, _ := h.tt.AccessNamed(locales.ProjectSessionPrompt()); a.Value != "Review the patch" {
		t.Fatalf("lost prompt after failed submission: %+v", a)
	}
	h.checkStart(t, true)
	h.p.rem.Disconnect()
	h.tt.Frame()
	h.checkStart(t, false)
	if !h.tt.HasText(locales.OfflineTitle()) {
		t.Fatalf("missing disconnected hint: %q", h.tt.Texts())
	}
	h.p.rem.Seed(snap)
	h.tt.Frame()
	h.checkStart(t, true)
}

func TestProjectSessionAvailability(t *testing.T) {
	noRuntimes := sample()
	noRuntimes.Machines[0].Runtimes = nil
	h := open(t, noRuntimes, route.NewSessionIn("prj_1"))
	if !h.tt.HasText(locales.SessionNoRuntimes()) {
		t.Fatalf("missing no-runtimes hint: %q", h.tt.Texts())
	}
	h.checkStart(t, false)
	h.click(t, locales.OpenMachinesInSettings())
	if h.rt.Location() != route.SettingsSection(route.SettingsMachines) {
		t.Fatalf("open machines route: %q", h.rt.Location())
	}

	h = open(t, sessionSample(), route.NewSessionIn("prj_2"))
	if !h.tt.HasText(locales.ProjectFilesOfflineTitle()) {
		t.Fatalf("missing offline hint: %q", h.tt.Texts())
	}
	h.checkStart(t, false)
}

func TestProjectSessionSubmitDirectRuntime(t *testing.T) {
	snap := sessionSample()
	rem := remote.New(func(fn func()) { fn() })
	rem.Seed(snap)
	h := &harness{}
	h.p = New(rem, &widget.Confirm{}, func(loc string) { h.opened = append(h.opened, loc) })
	var finish func(protocol.Task, error)
	h.tt = ui.NewTester(func() {
		h.p.renderNewSession(func() string { return "prj_1" }, nil, func(pr string, target remote.SessionTarget, body string, done func(protocol.Task, error)) {
			if finish != nil || pr != "prj_1" || target != (remote.SessionTarget{Runtime: protocol.KindClaude}) || body != "Review" {
				t.Fatalf("duplicate or wrong submission: %q %+v %q", pr, target, body)
			}
			finish = done
		})
	}, 900, 640)
	h.click(t, locales.ProjectSessionPrompt())
	h.tt.Type("   ")
	h.checkStart(t, false)
	h.tt.Type("Review")
	h.checkStart(t, true)
	h.click(t, locales.ProjectSessionStart())
	if finish == nil {
		t.Fatal("no submission")
	}
	h.checkStart(t, false)
	h.tt.Key(0, ui.KeyEnter)
	h.tt.Frame()
	h.checkStart(t, false)
	finish(protocol.Task{ID: "tsk_new"}, nil)
	h.tt.Frame()
	if !slices.Equal(h.opened, []string{route.Task("tsk_new")}) {
		t.Fatalf("completion opened %v", h.opened)
	}

	// Plain Enter submits immediately just like an active conversation composer.
	finish = nil
	h.click(t, locales.ProjectSessionPrompt())
	h.tt.Type("Review")
	h.tt.Key(0, ui.KeyEnter)
	h.tt.Frame()
	if finish == nil {
		t.Fatal("Enter key did not submit")
	}
	h.p.Reset()
	h.tt.Frame()
	finish(protocol.Task{ID: "tsk_stale"}, nil)
	h.tt.Frame()
	if len(h.opened) != 2 {
		t.Fatalf("completion after draft reset: %v", h.opened)
	}
}

func TestProjectSessionCodeQuotes(t *testing.T) {
	snap := sessionSample()
	rem := remote.New(func(fn func()) { fn() })
	rem.Seed(snap)
	h := &harness{}
	h.p = New(rem, &widget.Confirm{}, func(loc string) { h.opened = append(h.opened, loc) })
	var openedTabs []string
	h.p.SetOpenTab(func(loc string) { openedTabs = append(openedTabs, loc) })

	q1 := widget.CodeQuote{
		MachineID: "mac_1",
		FilePath:  "/repo/main.go",
		RelPath:   "main.go",
		Language:  "go",
		StartLine: 5,
		EndLine:   9,
		Text:      "func run() {}",
	}
	q2 := widget.CodeQuote{
		MachineID: "mac_1",
		FilePath:  "/tmp/notes.md",
		RelPath:   "/tmp/notes.md",
		Language:  "md",
		StartLine: 2,
		EndLine:   2,
		Text:      "- item",
	}
	// Attach to prj_1 (with duplicate ignored) and to "" (outside-project fallback).
	h.p.AttachQuote("prj_1", q1)
	h.p.AttachQuote("prj_1", q1)
	h.p.AttachQuote("", q2)

	var payloads []string
	var finish func(protocol.Task, error)
	queryProj := ui.NewSignal("prj_1")
	h.tt = ui.NewTester(func() {
		h.p.renderNewSession(queryProj.Get, nil, func(pr string, _ remote.SessionTarget, body string, done func(protocol.Task, error)) {
			if pr != "prj_1" {
				t.Fatalf("project = %q, want prj_1", pr)
			}
			payloads = append(payloads, body)
			finish = done
		})
	}, 900, 640)

	if !h.tt.HasText("main.go:5-9") || !h.tt.HasText("notes.md:2") {
		t.Fatalf("missing quote chips in new session composer: %q", h.tt.Texts())
	}
	// Send is enabled even with empty draft when quotes are attached.
	h.checkStart(t, true)

	// Clicking chip opens file tab at start line.
	h.click(t, "main.go:5-9")
	wantLoc := route.FileTabAt("mac_1", "/repo/main.go", 5, 1)
	if !slices.Equal(openedTabs, []string{wantLoc}) {
		t.Fatalf("openedTabs = %v, want [%q]", openedTabs, wantLoc)
	}

	// Remove second chip and submit with only q1 attached.
	h.click(t, locales.Close()+" notes.md:2")
	if h.tt.HasText("notes.md:2") || !h.tt.HasText("main.go:5-9") {
		t.Fatalf("unexpected chips after remove: %q", h.tt.Texts())
	}

	h.click(t, locales.ProjectSessionStart())
	if finish == nil || len(payloads) != 1 {
		t.Fatalf("expected submission, payloads=%v", payloads)
	}
	wantPayload := widget.FormatCodeQuotes([]widget.CodeQuote{q1}, "")
	if payloads[0] != wantPayload {
		t.Fatalf("payload =\n%s\nwant:\n%s", payloads[0], wantPayload)
	}
	finish(protocol.Task{ID: "tsk_quoted"}, nil)
	h.tt.Frame()
	if h.tt.HasText("main.go:5-9") {
		t.Fatalf("quote chip not cleared after submit: %q", h.tt.Texts())
	}
	h.checkStart(t, false)

	// Live attach while mounted updates chips and Reset() clears them.
	h.p.AttachQuote("prj_1", q1)
	h.tt.Frame()
	if !h.tt.HasText("main.go:5-9") {
		t.Fatal("live-attached quote chip did not appear")
	}
	h.p.Reset()
	h.tt.Frame()
	if h.tt.HasText("main.go:5-9") {
		t.Fatal("quote chip survived Reset")
	}
	if u := h.tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
	if se := h.tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("static effects: %v", se)
	}
	if ow := h.tt.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("owned writes: %v", ow)
	}
}
