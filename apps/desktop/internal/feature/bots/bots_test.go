package bots

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/protocol"
)

const reviewerText = "Review only the diff. Report each bug with a failing test; do not change the style."

func sample() remote.Snapshot {
	now := time.Now()
	return remote.Snapshot{
		Machines: []protocol.Machine{
			{ID: "mac_1", Name: "mbp", State: protocol.MachineApproved, Online: true,
				Runtimes: []protocol.RuntimeProbe{{Kind: "claude", OK: true, Version: "2.1.0"}, {Kind: "codex", Problem: "not found"}}},
			{ID: "mac_2", Name: "build-box", State: protocol.MachinePending},
			{ID: "mac_3", Name: "dgx0", State: protocol.MachineApproved, Online: true,
				Runtimes: []protocol.RuntimeProbe{{Kind: "codex", OK: true, Version: "0.48.0"}}},
		},
		Bots: []protocol.Bot{
			{ID: "b1", Name: "coder", Runtime: "pi", Online: true, Machine: "mbp", MachineID: "mac_1", Description: "Writes code", MaxConcurrent: 4},
			{ID: "b2", Name: "planner", Runtime: "pi", Online: true, Machine: "mbp", MachineID: "mac_1"},
			{ID: "b3", Name: "reviewer", Runtime: "claude", Machine: "build-box", MachineID: "mac_2", Model: "claude-sonnet-4-6", Effort: "high", Description: "Reviews Go", Instructions: reviewerText, MaxConcurrent: 4},
		},
		Tasks: []protocol.Task{
			{ID: "tsk_1", Number: 1, TargetKind: protocol.TargetBot, BotID: "b1", Bot: "coder", Project: "solax", State: protocol.TaskRunning, Title: "Add a README", CreatedAt: now.Add(-2 * time.Minute)},
			{ID: "tsk_2", Number: 2, TargetKind: protocol.TargetBot, BotID: "b1", Bot: "coder", Project: "solax", State: protocol.TaskQueued, Title: "Update the CLI help", CreatedAt: now.Add(-time.Minute)},
			{ID: "tsk_3", Number: 3, TargetKind: protocol.TargetBot, BotID: "b1", Bot: "coder", Project: "app", State: protocol.TaskDone, Title: "Fix the flaky test", CreatedAt: now.Add(-time.Hour), UpdatedAt: now.Add(-50 * time.Minute)},
			{ID: "tsk_4", Number: 4, TargetKind: protocol.TargetBot, BotID: "b3", Bot: "reviewer", Project: "app", State: protocol.TaskFailed, Title: "Review the auth change", CreatedAt: now.Add(-time.Hour)},
		},
	}
}

type harness struct {
	p      *Page
	rt     *ui.Router
	tt     *ui.Tester
	opened []string
}

func open(t *testing.T, snap remote.Snapshot, loc string) *harness {
	t.Helper()
	h := &harness{}
	rem := remote.New(func(fn func()) { fn() })
	rem.Seed(snap)
	confirm := &widget.Confirm{}
	h.rt = ui.NewRouter(loc)
	h.rt.Transition = ui.PageNone
	h.p = New(rem, confirm, func(loc string) {
		if _, ok := route.TaskID(loc); ok {
			h.opened = append(h.opened, loc)
			return
		}
		h.rt.Push(loc)
	})
	widget.SetChrome(widget.Chrome{Main: h.rt})
	t.Cleanup(func() { widget.SetChrome(widget.Chrome{}) })
	h.tt = ui.NewTester(func() {
		h.rt.View(func(r *ui.Route) {
			if r.Match(route.Bots) {
				h.p.View(r)
				return
			}
			ui.Text("page " + r.Path())
		})
		confirm.View()
	}, 1240, 1600)
	return h
}

func (h *harness) click(t *testing.T, label string) {
	t.Helper()
	if err := h.tt.Click(label); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
}

func TestList(t *testing.T) {
	h := open(t, sample(), route.Bots)
	for _, want := range []string{"coder", "Writes code", "reviewer", "planner", locales.ColRunning(), "1/4"} {
		if !h.tt.HasText(want) {
			t.Errorf("the list has no %q: %q", want, h.tt.Texts())
		}
	}
	if h.tt.HasText(locales.FieldInstructions()) {
		t.Fatalf("the list shows the page of a bot: %q", h.tt.Texts())
	}

	h.click(t, "coder")
	if h.rt.Location() != route.Bot("b1") || !h.tt.HasText(locales.FieldInstructions()) {
		t.Fatalf("coder did not open at %q: %q", h.rt.Location(), h.tt.Texts())
	}
	h.rt.Back()
	h.tt.Frame()
	if h.rt.Location() != route.Bots {
		t.Fatalf("a row click did not push: back opened %q", h.rt.Location())
	}

	h.click(t, "planner")
	if !h.tt.HasText(locales.FieldMaxConcurrent()) || !h.tt.HasText(locales.FieldDescHelp()) {
		t.Fatalf("planner page missing settings: %q", h.tt.Texts())
	}
	h.click(t, locales.BackTo(locales.NavBots()))
	if h.rt.Location() != route.Bots {
		t.Fatalf("the back link opened %q", h.rt.Location())
	}
}

func TestEmbeddedView(t *testing.T) {
	rem := remote.New(func(fn func()) { fn() })
	rem.Seed(sample())
	confirm := &widget.Confirm{}
	p := New(rem, confirm, func(string) {})
	tt := ui.NewTester(func() {
		p.EmbeddedView()
		confirm.View()
	}, 960, 1400)
	if !tt.HasText("coder") || !tt.HasText("reviewer") {
		t.Fatalf("embedded list missing bots: %q", tt.Texts())
	}
	if err := tt.Click("coder"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText(locales.FieldInstructions()) {
		t.Fatalf("embedded detail did not open: %q", tt.Texts())
	}
	if err := tt.Click(locales.BackTo(locales.NavBots())); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("Writes code") {
		t.Fatalf("embedded back did not return to list: %q", tt.Texts())
	}
	if err := tt.Click(locales.NewBot()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText(locales.BotAdd()) {
		t.Fatalf("embedded new form did not open: %q", tt.Texts())
	}
}

func TestEmpty(t *testing.T) {
	h := open(t, remote.Snapshot{}, route.Bots)
	if !h.tt.HasText(locales.BotsEmpty()) {
		t.Fatalf("no empty note: %q", h.tt.Texts())
	}
	h.click(t, locales.NewBot())
	if h.rt.Location() != route.NewBot || !h.tt.HasText(locales.BotAdd()) {
		t.Fatalf("New bot opened %q: %q", h.rt.Location(), h.tt.Texts())
	}
}

func TestStaleName(t *testing.T) {
	h := open(t, sample(), route.Bot("b1"))
	h.rt.Replace(route.Bot("ghost"))
	h.tt.Frame()
	h.tt.Frame()
	if h.rt.Location() != route.Bots || !h.tt.HasText("Writes code") {
		t.Fatalf("a stale id stays at %q: %q", h.rt.Location(), h.tt.Texts())
	}
}

func TestNow(t *testing.T) {
	h := open(t, sample(), route.Bot("b1"))
	for _, want := range []string{locales.RunningOf(1, 4), locales.QueuedTasks(1), "Add a README", "Update the CLI help", locales.SectionRecent(), "Fix the flaky test"} {
		if !h.tt.HasText(want) {
			t.Errorf("the page of coder has no %q: %q", want, h.tt.Texts())
		}
	}
	if h.tt.HasText("Review the auth change") {
		t.Errorf("the page of coder shows a task of reviewer: %q", h.tt.Texts())
	}
	h.click(t, "Add a README")
	if !slices.Equal(h.opened, []string{route.Task("tsk_1")}) || h.rt.Location() != route.Bot("b1") {
		t.Fatalf("a task row opened %q, main at %q", h.opened, h.rt.Location())
	}
}

func TestDetailEdits(t *testing.T) {
	h := open(t, sample(), route.Bot("b3"))
	p, tt := h.p, h.tt
	if p.draft.instr.Peek() != reviewerText || p.draft.model.Peek() != "claude-sonnet-4-6" || p.draft.desc.Peek() != "Reviews Go" || p.effort.value.Peek() != "high" || tt.HasText(locales.UnsavedChanges()) {
		t.Fatalf("draft = %q/%q/%q effort = %q save bar shown = %v", p.draft.model.Peek(), p.draft.desc.Peek(), p.draft.instr.Peek(), p.effort.value.Peek(), tt.HasText(locales.UnsavedChanges()))
	}
	p.draft.model.Set("claude-opus-4-6")
	p.draft.desc.Set("Reviews Go and Rust")
	p.draft.instr.Set("Be brief.")
	tt.Frame()
	if !tt.HasText(locales.UnsavedChanges()) || !tt.HasText(locales.Save()) {
		t.Fatalf("changed draft: no save bar in %q", tt.Texts())
	}
	h.click(t, locales.Cancel())
	if p.draft.model.Peek() != "claude-sonnet-4-6" || p.draft.desc.Peek() != "Reviews Go" || p.draft.instr.Peek() != reviewerText || tt.HasText(locales.UnsavedChanges()) {
		t.Fatalf("after Cancel: draft = %q/%q/%q, save bar shown = %v", p.draft.model.Peek(), p.draft.desc.Peek(), p.draft.instr.Peek(), tt.HasText(locales.UnsavedChanges()))
	}

	var errs []error
	p.rem.OnError = func(err error) { errs = append(errs, err) }
	p.draft.desc.Set("Reviews Go and Rust")
	tt.Frame()
	h.click(t, locales.Save())
	if len(errs) != 1 || !errors.Is(errs[0], remote.ErrNoClient) || p.draft.busy.Peek() || p.draft.desc.Peek() != "Reviews Go and Rust" {
		t.Fatalf("offline save: errors %v, busy %v, desc %q", errs, p.draft.busy.Peek(), p.draft.desc.Peek())
	}

	h.click(t, "high")
	h.click(t, "max")
	if len(errs) != 2 || !errors.Is(errs[1], remote.ErrNoClient) || p.effort.busy.Peek() || p.effort.value.Peek() != "high" {
		t.Fatalf("offline effort save: errors %v, busy %v, effort %q", errs, p.effort.busy.Peek(), p.effort.value.Peek())
	}

	h.rt.Replace(route.Bot("b1"))
	tt.Frame()
	if p.draft.bot != "b1" || p.draft.instr.Peek() != "" || p.draft.desc.Peek() != "Writes code" || p.effort.value.Peek() != "" {
		t.Fatalf("draft of coder = %q/%q/%q effort = %q", p.draft.bot, p.draft.desc.Peek(), p.draft.instr.Peek(), p.effort.value.Peek())
	}
}

func TestMaxConcurrent(t *testing.T) {
	h := open(t, sample(), route.Bot("b1"))
	p := h.p
	if p.limit.value.Peek() != 4 {
		t.Fatalf("limit = %d, want 4", p.limit.value.Peek())
	}
	var errs []error
	p.rem.OnError = func(err error) { errs = append(errs, err) }
	h.click(t, locales.StepMore())
	if len(errs) != 1 || !errors.Is(errs[0], remote.ErrNoClient) || p.limit.busy.Peek() || p.limit.value.Peek() != 4 {
		t.Fatalf("offline limit save: errors %v, busy %v, limit %d", errs, p.limit.busy.Peek(), p.limit.value.Peek())
	}
}

func TestRemoveAsks(t *testing.T) {
	h := open(t, sample(), route.Bot("b1"))
	h.click(t, locales.BotRemove())
	if !h.tt.HasText(locales.BotRemoveQuestion("coder")) {
		t.Fatalf("no question: %q", h.tt.Texts())
	}
	h.click(t, locales.Cancel())
	if h.tt.HasText(locales.BotRemoveQuestion("coder")) {
		t.Fatal("Cancel left the question open")
	}
}

func TestNewForm(t *testing.T) {
	h := open(t, sample(), route.Bots)
	p := h.p
	h.click(t, locales.NewBot())
	if h.rt.Location() != route.NewBot {
		t.Fatalf("New bot opened %q", h.rt.Location())
	}
	if p.form.machine.Peek() != "mac_1" || p.form.runtime.Peek() != "claude" || p.form.limit.Peek() != 4 {
		t.Fatalf("form = %q/%q/%d, want the approved machine, ready runtime and default limit 4", p.form.machine.Peek(), p.form.runtime.Peek(), p.form.limit.Peek())
	}
	h.click(t, "codex")
	if p.form.runtime.Peek() != "claude" || !h.tt.HasText("not found") {
		t.Fatalf("a runtime that is not ready was picked: %q", p.form.runtime.Peek())
	}

	var errs []error
	p.rem.OnError = func(err error) { errs = append(errs, err) }
	p.form.name.Set("writer")
	h.tt.Frame()
	h.click(t, locales.BotAdd())
	if len(errs) != 1 || p.form.busy.Peek() || h.rt.Location() != route.NewBot || p.form.name.Peek() != "writer" {
		t.Fatalf("offline add: errors %v, at %q, busy %v, name %q", errs, h.rt.Location(), p.form.busy.Peek(), p.form.name.Peek())
	}

	h.click(t, locales.Cancel())
	if h.rt.Location() != route.Bots || p.form.name.Peek() != "" {
		t.Fatalf("Cancel went to %q and kept name %q", h.rt.Location(), p.form.name.Peek())
	}

	p.form.name.Set("writer")
	p.Reset()
	if p.form.name.Peek() != "" || p.draft.bot != "" {
		t.Fatalf("after Reset: name %q, draft bot %q", p.form.name.Peek(), p.draft.bot)
	}
}

func TestSameNameOnTwoMachines(t *testing.T) {
	s := sample()
	s.Bots = append(s.Bots, protocol.Bot{ID: "b4", Name: "coder", Machine: "dgx0", MachineID: "mac_3", Runtime: "codex"})
	s.Tasks[0].BotID = "b1"
	s.Tasks[1].BotID = "b4"
	s.Tasks[2].BotID = ""
	h := open(t, s, route.Bot("b4"))
	if h.p.draft.bot != "b4" || !h.tt.HasText("coder · dgx0") {
		t.Fatalf("wrong bot page: %q", h.tt.Texts())
	}
	if tasks := h.p.tasksOf("b4"); len(tasks) != 1 || tasks[0].ID != "tsk_2" {
		t.Fatalf("tasks = %+v", tasks)
	}
	if load := h.p.load(); load["b4"] != (work{queued: 1}) || load["b1"] != (work{running: 1}) {
		t.Fatalf("load = %+v", load)
	}
	if b, ok := h.p.rem.TaskBot(s.Tasks[1]); !ok || b.ID != "b4" {
		t.Fatalf("task bot = %+v", b)
	}
	if _, ok := h.p.rem.TaskBot(s.Tasks[2]); ok {
		t.Fatal("matched a task with an ambiguous name")
	}
	h.click(t, locales.BotRemove())
	if !h.tt.HasText(locales.BotRemoveQuestion("coder · dgx0")) {
		t.Fatalf("missing machine in confirmation: %q", h.tt.Texts())
	}
}

func TestNewBotOn(t *testing.T) {
	s := sample()
	s.Machines[0].Name = "dgx0"
	h := open(t, s, route.NewBotOn("mac_3"))
	if label := machineLabel(s.Machines, "mac_3"); label != "dgx0 · mac_3" {
		t.Fatalf("machine label = %q", label)
	}
	if f := h.p.form; f.machine.Peek() != "mac_3" || f.runtime.Peek() != "codex" {
		t.Fatalf("form = %q/%q, want dgx0 and its ready runtime", f.machine.Peek(), f.runtime.Peek())
	}
}

func TestRuntimes(t *testing.T) {
	machines := sample().Machines
	if got := readyRuntimes(probesOf(machines, "mac_1")); !slices.Equal(got, []protocol.Kind{"claude"}) {
		t.Fatalf("ready runtimes of mbp = %q", got)
	}
	if got := readyRuntimes(probesOf(machines, "mac_2")); len(got) < 2 || !slices.Contains(got, "claude") {
		t.Fatalf("a machine with no report gives %q, want the builtin kinds", got)
	}
	if got := approved(machines); !slices.Equal(got, []string{"mac_1", "mac_3"}) {
		t.Fatalf("approved = %q", got)
	}
}

func agyModelsSample() remote.Snapshot {
	return remote.Snapshot{
		Machines: []protocol.Machine{
			{
				ID: "mac_1", Name: "mbp", State: protocol.MachineApproved, Online: true,
				Runtimes: []protocol.RuntimeProbe{
					{
						Kind: protocol.KindAgy, OK: true, Version: "1.6.4",
						Models: []protocol.ModelInfo{
							{ID: "gemini-4-neon", Name: "Gemini Neon", Efforts: []string{"low", "medium", "high", "xhigh"}, DefaultEffort: "high", Default: true},
							{ID: "claude-opus-5-5", Name: "Claude Opus 5.5", Efforts: []string{"low", "medium", "high"}},
							{ID: "gemini-pro-orchestrator-neon", Name: "Orchestrator (Neon)", NoEffort: true},
						},
					},
				},
			},
		},
		Bots: []protocol.Bot{
			{ID: "b1", Name: "architect", Runtime: protocol.KindAgy, Online: true, Machine: "mbp", MachineID: "mac_1", Model: "gemini-4-neon", Effort: "xhigh", MaxConcurrent: 4},
			{ID: "b2", Name: "router", Runtime: protocol.KindAgy, Online: true, Machine: "mbp", MachineID: "mac_1", Model: "gemini-pro-orchestrator-neon", Effort: "high", MaxConcurrent: 4},
		},
	}
}

func TestListShowsModelDisplayNameAndHidesNoEffort(t *testing.T) {
	h := open(t, agyModelsSample(), route.Bots)
	if !h.tt.HasText("Gemini Neon") || !h.tt.HasText("Orchestrator (Neon)") || !h.tt.HasText("· xhigh") {
		t.Fatalf("bot list missing display names: %q", h.tt.Texts())
	}
	if h.tt.HasText("· high") {
		t.Fatalf("bot list showed stale effort for NoEffort model: %q", h.tt.Texts())
	}
}

func TestNewFormReconcilesEffortOnModelSwitch(t *testing.T) {
	h := open(t, agyModelsSample(), route.NewBot)
	p, tt := h.p, h.tt
	if !tt.HasText(locales.SessionConfigDefaultOf("Gemini Neon")) || !tt.HasText(locales.SessionConfigDefaultOf("high")) {
		t.Fatalf("new bot form missing runtime default model/effort labels: %q", tt.Texts())
	}

	p.form.effort.Set("xhigh")
	tt.Frame()
	p.form.model.Set("claude-opus-5-5")
	tt.Frame()
	tt.Frame()
	if p.form.effort.Peek() != "high" {
		t.Fatalf("effort after narrower model = %q, want high", p.form.effort.Peek())
	}
	if !tt.HasText(locales.FieldEffort()) || !tt.HasText("high") {
		t.Fatalf("effort row missing after narrower model: %q", tt.Texts())
	}

	p.form.model.Set("gemini-pro-orchestrator-neon")
	tt.Frame()
	tt.Frame()
	if p.form.effort.Peek() != "" {
		t.Fatalf("effort after NoEffort model = %q, want empty", p.form.effort.Peek())
	}
	if tt.HasText(locales.FieldEffort()) {
		t.Fatalf("effort row stayed visible for NoEffort model: %q", tt.Texts())
	}

	p.form.model.Set("gemini-4-neon")
	tt.Frame()
	tt.Frame()
	if !tt.HasText(locales.FieldEffort()) {
		t.Fatalf("effort row did not reappear for thinking model: %q", tt.Texts())
	}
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

func TestBotDetailReconcilesAndSavesEffortWithModelChange(t *testing.T) {
	var (
		mu       sync.Mutex
		requests []protocol.UpdateBotRequest
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPatch && r.URL.Path == "/v1/bots/b1":
			var req protocol.UpdateBotRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			mu.Lock()
			requests = append(requests, req)
			mu.Unlock()
			out := protocol.Bot{ID: "b1", Name: "architect", Runtime: protocol.KindAgy, Online: true, Machine: "mbp", MachineID: "mac_1", MaxConcurrent: 4}
			if req.Model != nil {
				out.Model = *req.Model
			}
			if req.Effort != nil {
				out.Effort = *req.Effort
			}
			_ = json.NewEncoder(w).Encode(out)
		case r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode([]any{})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	var (
		muPost sync.Mutex
		pend   []func()
	)
	post := func(fn func()) {
		muPost.Lock()
		pend = append(pend, fn)
		muPost.Unlock()
	}
	snap := agyModelsSample()
	snap.Client = client.New(srv.URL, "sxc_test")
	rem := remote.New(post)
	rem.Seed(snap)
	t.Cleanup(rem.Disconnect)

	confirm := &widget.Confirm{}
	rt := ui.NewRouter(route.Bot("b1"))
	rt.Transition = ui.PageNone
	p := New(rem, confirm, func(loc string) { rt.Push(loc) })
	widget.SetChrome(widget.Chrome{Main: rt})
	t.Cleanup(func() { widget.SetChrome(widget.Chrome{}) })
	tt := ui.NewTester(func() {
		rt.View(func(r *ui.Route) {
			if r.Match(route.Bots) {
				p.View(r)
				return
			}
			ui.Text("page " + r.Path())
		})
		confirm.View()
	}, 1240, 1600)
	drain := func() {
		for range 30 {
			time.Sleep(10 * time.Millisecond)
			muPost.Lock()
			fns := pend
			pend = nil
			muPost.Unlock()
			for _, fn := range fns {
				fn()
			}
			tt.Frame()
			tt.Frame()
		}
	}

	p.draft.model.Set("claude-opus-5-5")
	tt.Frame()
	tt.Frame()
	if p.effort.value.Peek() != "high" {
		t.Fatalf("draft model switch effort = %q, want high", p.effort.value.Peek())
	}

	if err := tt.Click(locales.Cancel()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if p.draft.model.Peek() != "gemini-4-neon" || p.effort.value.Peek() != "xhigh" {
		t.Fatalf("Cancel did not restore model/effort: model=%q effort=%q", p.draft.model.Peek(), p.effort.value.Peek())
	}

	p.draft.model.Set("gemini-pro-orchestrator-neon")
	tt.Frame()
	tt.Frame()
	if p.effort.value.Peek() != "" || tt.HasText(locales.FieldEffort()) {
		t.Fatalf("NoEffort model did not hide/clear effort: value=%q texts=%q", p.effort.value.Peek(), tt.Texts())
	}

	if err := tt.Click(locales.Save()); err != nil {
		t.Fatal(err)
	}
	drain()

	mu.Lock()
	gotReqs := slices.Clone(requests)
	mu.Unlock()
	if len(gotReqs) != 1 || gotReqs[0].Model == nil || *gotReqs[0].Model != "gemini-pro-orchestrator-neon" || gotReqs[0].Effort == nil || *gotReqs[0].Effort != "" {
		t.Fatalf("UpdateBot request = %+v, want model=gemini-pro-orchestrator-neon effort=\"\"", gotReqs)
	}
	if p.effort.base.Peek() != "" || p.effort.value.Peek() != "" {
		t.Fatalf("saved effort not cleared: base=%q value=%q", p.effort.base.Peek(), p.effort.value.Peek())
	}
}

func TestBotDetailShowsAndFixesStalePersistedEffort(t *testing.T) {
	var (
		mu       sync.Mutex
		requests []protocol.UpdateBotRequest
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPatch && r.URL.Path == "/v1/bots/b_stale":
			var req protocol.UpdateBotRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			mu.Lock()
			requests = append(requests, req)
			mu.Unlock()
			out := protocol.Bot{ID: "b_stale", Name: "legacy", Runtime: protocol.KindAgy, Online: true, Machine: "mbp", MachineID: "mac_1", Model: "claude-opus-5-5", MaxConcurrent: 4}
			if req.Effort != nil {
				out.Effort = *req.Effort
			}
			_ = json.NewEncoder(w).Encode(out)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	var (
		muPost sync.Mutex
		pend   []func()
	)
	post := func(fn func()) {
		muPost.Lock()
		pend = append(pend, fn)
		muPost.Unlock()
	}
	snap := agyModelsSample()
	snap.Bots = append(snap.Bots, protocol.Bot{
		ID: "b_stale", Name: "legacy", Runtime: protocol.KindAgy, Online: true,
		Machine: "mbp", MachineID: "mac_1", Model: "claude-opus-5-5", Effort: "xhigh", MaxConcurrent: 4,
	})
	snap.Client = client.New(srv.URL, "sxc_test")
	rem := remote.New(post)
	rem.Seed(snap)
	t.Cleanup(rem.Disconnect)

	confirm := &widget.Confirm{}
	rt := ui.NewRouter(route.Bot("b_stale"))
	rt.Transition = ui.PageNone
	p := New(rem, confirm, func(loc string) { rt.Push(loc) })
	widget.SetChrome(widget.Chrome{Main: rt})
	t.Cleanup(func() { widget.SetChrome(widget.Chrome{}) })
	tt := ui.NewTester(func() {
		rt.View(func(r *ui.Route) {
			if r.Match(route.Bots) {
				p.View(r)
				return
			}
			ui.Text("page " + r.Path())
		})
		confirm.View()
	}, 1240, 1600)
	drain := func() {
		for range 30 {
			time.Sleep(10 * time.Millisecond)
			muPost.Lock()
			fns := pend
			pend = nil
			muPost.Unlock()
			for _, fn := range fns {
				fn()
			}
			tt.Frame()
			tt.Frame()
		}
	}

	if p.effort.value.Peek() != "xhigh" || !tt.HasText("xhigh") {
		t.Fatalf("stale persisted effort was masked: value=%q texts=%q", p.effort.value.Peek(), tt.Texts())
	}
	if err := tt.Click("xhigh"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("high"); err != nil {
		t.Fatal(err)
	}
	drain()

	mu.Lock()
	gotReqs := slices.Clone(requests)
	mu.Unlock()
	if len(gotReqs) != 1 || gotReqs[0].Effort == nil || *gotReqs[0].Effort != "high" {
		t.Fatalf("fixing stale effort sent = %+v, want effort=high", gotReqs)
	}
	if p.effort.base.Peek() != "high" || p.effort.value.Peek() != "high" {
		t.Fatalf("effort after fix: base=%q value=%q", p.effort.base.Peek(), p.effort.value.Peek())
	}
}
