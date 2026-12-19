package agents

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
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
		Agents: []protocol.Agent{
			{ID: "a1", Name: "coder", Runtime: "pi", Online: true, Machine: "mbp", MachineID: "mac_1", Description: "Writes code", MaxConcurrent: 4},
			{ID: "a2", Name: "solax", Role: "super", Runtime: "pi", Online: true, Machine: "mbp", MachineID: "mac_1"},
			{ID: "a3", Name: "reviewer", Runtime: "claude", Machine: "build-box", MachineID: "mac_2", Model: "claude-sonnet-4-6", Effort: "high", Description: "Reviews Go", Instructions: reviewerText, MaxConcurrent: 4},
		},
		Tasks: []protocol.Task{
			{ID: "tsk_1", Number: 1, Agent: "coder", Project: "solax", State: protocol.TaskRunning, Title: "Add a README", CreatedAt: now.Add(-2 * time.Minute)},
			{ID: "tsk_2", Number: 2, Agent: "coder", Project: "solax", State: protocol.TaskQueued, Title: "Update the CLI help", CreatedAt: now.Add(-time.Minute)},
			{ID: "tsk_3", Number: 3, Agent: "coder", Project: "app", State: protocol.TaskDone, Title: "Fix the flaky test", CreatedAt: now.Add(-time.Hour), UpdatedAt: now.Add(-50 * time.Minute)},
			{ID: "tsk_4", Number: 4, Agent: "reviewer", Project: "app", State: protocol.TaskFailed, Title: "Review the auth change", CreatedAt: now.Add(-time.Hour)},
		},
	}
}

type harness struct {
	p      *Page
	rt     *ui.Router
	tt     *ui.Tester
	opened []string
}

// open shows the page at loc. A task opens in the panel, which the harness
// records; other locations open in the main router.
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
			if r.Match(route.Agents) {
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
	h := open(t, sample(), route.Agents)
	for _, want := range []string{"coder", "Writes code", "reviewer", locales.AgentsWorkers(), locales.ColRunning(), "1/4"} {
		if !h.tt.HasText(want) {
			t.Errorf("the list has no %q: %q", want, h.tt.Texts())
		}
	}
	if h.tt.HasText(locales.AgentMakeSolax()) || h.tt.HasText(locales.FieldInstructions()) {
		t.Fatalf("the list shows the page of an agent: %q", h.tt.Texts())
	}

	h.click(t, "coder")
	if h.rt.Location() != route.Agent("a1") || !h.tt.HasText(locales.AgentMakeSolax()) || !h.tt.HasText(locales.FieldInstructions()) {
		t.Fatalf("coder did not open at %q: %q", h.rt.Location(), h.tt.Texts())
	}
	h.rt.Back()
	h.tt.Frame()
	if h.rt.Location() != route.Agents {
		t.Fatalf("a row click did not push: back opened %q", h.rt.Location())
	}

	h.click(t, "solax")
	if h.tt.HasText(locales.AgentMakeSolax()) || h.tt.HasText(locales.FieldMaxConcurrent()) {
		t.Fatalf("the page of Solax offers Make it Solax or a limit: %q", h.tt.Texts())
	}
	h.click(t, locales.BackTo(locales.NavAgents()))
	if h.rt.Location() != route.Agents {
		t.Fatalf("the back link opened %q", h.rt.Location())
	}
}

func TestEmpty(t *testing.T) {
	h := open(t, remote.Snapshot{}, route.Agents)
	if !h.tt.HasText(locales.AgentsEmpty()) {
		t.Fatalf("no empty note: %q", h.tt.Texts())
	}
	h.click(t, locales.NewAgent())
	if h.rt.Location() != route.NewAgent || !h.tt.HasText(locales.AgentAdd()) {
		t.Fatalf("New agent opened %q: %q", h.rt.Location(), h.tt.Texts())
	}
}

func TestStaleName(t *testing.T) {
	h := open(t, sample(), route.Agent("a1"))
	h.rt.Replace(route.Agent("ghost"))
	h.tt.Frame()
	h.tt.Frame()
	if h.rt.Location() != route.Agents || !h.tt.HasText("Writes code") {
		t.Fatalf("a stale name stays at %q: %q", h.rt.Location(), h.tt.Texts())
	}
}

func TestNow(t *testing.T) {
	h := open(t, sample(), route.Agent("a1"))
	for _, want := range []string{locales.RunningOf(1, 4), locales.QueuedTasks(1), "Add a README", "Update the CLI help", locales.SectionRecent(), "Fix the flaky test"} {
		if !h.tt.HasText(want) {
			t.Errorf("the page of coder has no %q: %q", want, h.tt.Texts())
		}
	}
	if h.tt.HasText("Review the auth change") {
		t.Errorf("the page of coder shows a task of reviewer: %q", h.tt.Texts())
	}
	h.click(t, "Add a README")
	if !slices.Equal(h.opened, []string{route.Task("tsk_1")}) || h.rt.Location() != route.Agent("a1") {
		t.Fatalf("a task row opened %q, main at %q", h.opened, h.rt.Location())
	}
}

func TestDetailEdits(t *testing.T) {
	h := open(t, sample(), route.Agent("a3"))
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

	h.rt.Replace(route.Agent("a1"))
	tt.Frame()
	if p.draft.agent != "a1" || p.draft.instr.Peek() != "" || p.draft.desc.Peek() != "Writes code" || p.effort.value.Peek() != "" {
		t.Fatalf("draft of coder = %q/%q/%q effort = %q", p.draft.agent, p.draft.desc.Peek(), p.draft.instr.Peek(), p.effort.value.Peek())
	}
}

func TestMaxConcurrent(t *testing.T) {
	h := open(t, sample(), route.Agent("a1"))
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
	h := open(t, sample(), route.Agent("a1"))
	h.click(t, locales.AgentRemove())
	if !h.tt.HasText(locales.AgentRemoveQuestion("coder")) {
		t.Fatalf("no question: %q", h.tt.Texts())
	}
	h.click(t, locales.Cancel())
	if h.tt.HasText(locales.AgentRemoveQuestion("coder")) {
		t.Fatal("Cancel left the question open")
	}
}

func TestNewForm(t *testing.T) {
	h := open(t, sample(), route.Agents)
	p := h.p
	h.click(t, locales.NewAgent())
	if h.rt.Location() != route.NewAgent {
		t.Fatalf("New agent opened %q", h.rt.Location())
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
	h.click(t, locales.AgentAdd())
	if len(errs) != 1 || p.form.busy.Peek() || h.rt.Location() != route.NewAgent || p.form.name.Peek() != "writer" {
		t.Fatalf("offline add: errors %v, at %q, busy %v, name %q", errs, h.rt.Location(), p.form.busy.Peek(), p.form.name.Peek())
	}

	h.click(t, locales.Cancel())
	if h.rt.Location() != route.Agents || p.form.name.Peek() != "" {
		t.Fatalf("Cancel went to %q and kept name %q", h.rt.Location(), p.form.name.Peek())
	}

	p.form.name.Set("writer")
	p.Reset()
	if p.form.name.Peek() != "" || p.draft.agent != "" {
		t.Fatalf("after Reset: name %q, draft agent %q", p.form.name.Peek(), p.draft.agent)
	}
}

func TestSameNameOnTwoMachines(t *testing.T) {
	s := sample()
	s.Agents = append(s.Agents, protocol.Agent{ID: "a4", Name: "coder", Machine: "dgx0", MachineID: "mac_3", Runtime: "codex"})
	s.Tasks[0].AgentID = "a1"
	s.Tasks[1].AgentID = "a4"
	h := open(t, s, route.Agent("a4"))
	if h.p.draft.agent != "a4" || !h.tt.HasText("coder · dgx0") {
		t.Fatalf("wrong agent page: %q", h.tt.Texts())
	}
	if tasks := h.p.tasksOf("a4"); len(tasks) != 1 || tasks[0].ID != "tsk_2" {
		t.Fatalf("tasks = %+v", tasks)
	}
	if load := h.p.load(); load["a4"] != (work{queued: 1}) || load["a1"] != (work{running: 1}) {
		t.Fatalf("load = %+v", load)
	}
	if a, ok := h.p.rem.TaskAgent(s.Tasks[1]); !ok || a.ID != "a4" {
		t.Fatalf("task agent = %+v", a)
	}
	if _, ok := h.p.rem.TaskAgent(s.Tasks[2]); ok {
		t.Fatal("matched a task with an ambiguous name")
	}
	h.click(t, locales.AgentRemove())
	if !h.tt.HasText(locales.AgentRemoveQuestion("coder · dgx0")) {
		t.Fatalf("missing machine in confirmation: %q", h.tt.Texts())
	}
}

func TestNewAgentOn(t *testing.T) {
	s := sample()
	s.Machines[0].Name = "dgx0"
	h := open(t, s, route.NewAgentOn("mac_3"))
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
