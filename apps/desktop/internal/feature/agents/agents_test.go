package agents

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

const reviewerText = "Review only the diff. Report each bug with a failing test; do not change the style."

func sample() remote.Snapshot {
	return remote.Snapshot{
		Machines: []protocol.Machine{
			{ID: "mac_1", Name: "mbp", State: protocol.MachineApproved, Online: true,
				Runtimes: []protocol.RuntimeProbe{{Kind: "claude", OK: true}, {Kind: "codex", Problem: "not found"}}},
			{ID: "mac_2", Name: "build-box", State: protocol.MachinePending},
		},
		Agents: []protocol.Agent{
			{ID: "a1", Name: "coder", Runtime: "pi", Online: true, Machine: "mbp", Description: "Writes code", MaxConcurrent: 4},
			{ID: "a2", Name: "solax", Role: "super", Runtime: "pi", Online: true, Machine: "mbp"},
			{ID: "a3", Name: "reviewer", Runtime: "claude", Machine: "build-box", Model: "claude-sonnet-4-6", Effort: "high", Description: "Reviews Go", Instructions: reviewerText, MaxConcurrent: 4},
		},
	}
}

func open(t *testing.T, snap remote.Snapshot, loc string) (*Page, *ui.Router, *ui.Tester) {
	t.Helper()
	rem := remote.New(func(fn func()) { fn() })
	rem.Seed(snap)
	confirm := &widget.Confirm{}
	p := New(rem, confirm)
	rt := ui.NewRouter(loc)
	rt.Transition = ui.PageNone
	widget.SetChrome(widget.Chrome{Main: rt})
	t.Cleanup(func() { widget.SetChrome(widget.Chrome{}) })
	tt := ui.NewTester(func() {
		rt.View(func(r *ui.Route) {
			if r.Match(route.Agents()) {
				p.View(r)
				return
			}
			ui.Text("page " + r.Path())
		})
		confirm.View()
	}, 1240, 1400)
	return p, rt, tt
}

func click(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	if err := tt.Click(label); err != nil {
		t.Fatal(err)
	}
}

func TestPage(t *testing.T) {
	p, rt, tt := open(t, sample(), route.Agents())
	if !tt.HasText(locales.AgentMakeSolax()) || !tt.HasText("Writes code") || tt.HasText(locales.AgentAdd()) {
		t.Fatalf("want the detail of coder: %q", tt.Texts())
	}
	click(t, tt, locales.NewAgent())
	if !p.form.open.Peek() || !tt.HasText(locales.AgentAdd()) {
		t.Fatalf("the form did not open: %q", tt.Texts())
	}
	click(t, tt, locales.Close())
	if p.form.open.Peek() {
		t.Fatal("the form did not close")
	}
	click(t, tt, "solax")
	if rt.Location() != route.Agent("solax") || tt.HasText(locales.AgentMakeSolax()) {
		t.Fatalf("solax not shown at %q: %q", rt.Location(), tt.Texts())
	}
}

func TestQuery(t *testing.T) {
	_, rt, tt := open(t, sample(), route.Chat())
	rt.Push(route.Agents())
	tt.Frame()
	for _, name := range []string{"reviewer", "coder"} {
		click(t, tt, name)
		if rt.Location() != route.Agent(name) {
			t.Fatalf("a click on %s opened %q", name, rt.Location())
		}
	}
	rt.Back()
	tt.Frame()
	if rt.Location() != route.Chat() {
		t.Fatalf("a row click pushed: back opened %q", rt.Location())
	}
	rt.Forward()
	tt.Frame()
	if rt.Location() != route.Agent("coder") {
		t.Fatalf("forward opened %q", rt.Location())
	}

	rt.Replace(route.Agent("ghost"))
	tt.Frame()
	tt.Frame()
	if rt.Location() != route.Agents() || !tt.HasText("Writes code") {
		t.Fatalf("a stale query stays at %q: %q", rt.Location(), tt.Texts())
	}
}

func TestDetailEdits(t *testing.T) {
	p, rt, tt := open(t, sample(), route.Agent("reviewer"))
	if p.draft.instr.Peek() != reviewerText || p.draft.model.Peek() != "claude-sonnet-4-6" || p.draft.desc.Peek() != "Reviews Go" || p.effort.value.Peek() != "high" || tt.HasText(locales.Save()) {
		t.Fatalf("draft = %q/%q/%q effort = %q Save shown = %v", p.draft.model.Peek(), p.draft.desc.Peek(), p.draft.instr.Peek(), p.effort.value.Peek(), tt.HasText(locales.Save()))
	}
	p.draft.model.Set("claude-opus-4-6")
	p.draft.desc.Set("Reviews Go and Rust")
	p.draft.instr.Set("Be brief.")
	tt.Frame()
	if !tt.HasText(locales.Save()) || !tt.HasText(locales.Cancel()) {
		t.Fatalf("changed draft: no Save and Cancel in %q", tt.Texts())
	}
	click(t, tt, locales.Cancel())
	tt.Frame()
	if p.draft.model.Peek() != "claude-sonnet-4-6" || p.draft.desc.Peek() != "Reviews Go" || p.draft.instr.Peek() != reviewerText || tt.HasText(locales.Save()) {
		t.Fatalf("after Cancel: draft = %q/%q/%q, Save shown = %v", p.draft.model.Peek(), p.draft.desc.Peek(), p.draft.instr.Peek(), tt.HasText(locales.Save()))
	}

	var errs []error
	p.rem.OnError = func(err error) { errs = append(errs, err) }
	p.draft.desc.Set("Reviews Go and Rust")
	tt.Frame()
	click(t, tt, locales.Save())
	if len(errs) != 1 || !errors.Is(errs[0], remote.ErrNoClient) || p.draft.busy.Peek() || p.draft.desc.Peek() != "Reviews Go and Rust" {
		t.Fatalf("offline save: errors %v, busy %v, desc %q", errs, p.draft.busy.Peek(), p.draft.desc.Peek())
	}

	click(t, tt, "high")
	click(t, tt, "max")
	tt.Frame()
	if len(errs) != 2 || !errors.Is(errs[1], remote.ErrNoClient) || p.effort.busy.Peek() || p.effort.value.Peek() != "high" {
		t.Fatalf("offline effort save: errors %v, busy %v, effort %q", errs, p.effort.busy.Peek(), p.effort.value.Peek())
	}

	rt.Replace(route.Agent("coder"))
	tt.Frame()
	if p.draft.agent != "a1" || p.draft.instr.Peek() != "" || p.draft.desc.Peek() != "Writes code" || p.effort.value.Peek() != "" {
		t.Fatalf("draft of coder = %q/%q/%q effort = %q", p.draft.agent, p.draft.desc.Peek(), p.draft.instr.Peek(), p.effort.value.Peek())
	}
}

func TestRemoveAsks(t *testing.T) {
	_, _, tt := open(t, sample(), route.Agents())
	click(t, tt, locales.AgentRemove())
	if !tt.HasText(locales.AgentRemoveQuestion("coder")) {
		t.Fatalf("no question: %q", tt.Texts())
	}
	click(t, tt, locales.Cancel())
	tt.Frame()
	if tt.HasText(locales.AgentRemoveQuestion("coder")) {
		t.Fatal("Cancel left the question open")
	}
}

func TestNewForm(t *testing.T) {
	p, _, tt := open(t, sample(), route.Agents())
	click(t, tt, locales.NewAgent())
	if p.form.machine.Peek() != "mbp" || p.form.runtime.Peek() != "claude" || p.form.limit.Peek() != "4" {
		t.Fatalf("form = %q/%q/%q, want the approved machine, ready runtime and default limit 4", p.form.machine.Peek(), p.form.runtime.Peek(), p.form.limit.Peek())
	}
	var errs []error
	p.rem.OnError = func(err error) { errs = append(errs, err) }
	p.form.name.Set("writer")
	tt.Frame()
	click(t, tt, locales.AgentAdd())
	if len(errs) != 1 || p.form.busy.Peek() || !p.form.open.Peek() || p.form.name.Peek() != "writer" {
		t.Fatalf("offline add: errors %v, open %v, busy %v, name %q", errs, p.form.open.Peek(), p.form.busy.Peek(), p.form.name.Peek())
	}

	p.Reset()
	tt.Frame()
	if p.form.open.Peek() || p.form.name.Peek() != "" || p.draft.agent != "a1" || tt.HasText(locales.AgentAdd()) {
		t.Fatalf("after Reset: open %v, name %q, draft agent %q", p.form.open.Peek(), p.form.name.Peek(), p.draft.agent)
	}
}

func TestRuntimes(t *testing.T) {
	machines := sample().Machines
	if got := runtimesOf(machines, "mbp"); !slices.Equal(got, []string{"claude"}) {
		t.Fatalf("runtimes of mbp = %q", got)
	}
	if got := runtimesOf(machines, "build-box"); len(got) < 2 || !slices.Contains(got, "claude") {
		t.Fatalf("a machine with no report gives %q, want the builtin kinds", got)
	}
	if got := approved(machines); !slices.Equal(got, []string{"mbp"}) {
		t.Fatalf("approved = %q", got)
	}
}
