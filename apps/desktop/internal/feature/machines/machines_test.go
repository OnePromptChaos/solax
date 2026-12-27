package machines

import (
	"errors"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/protocol"
)

const codeField = "K7QM-2XRP"

func sample() remote.Snapshot {
	return remote.Snapshot{
		Machines: []protocol.Machine{
			{ID: "mac_1", Name: "mbp", State: protocol.MachineApproved, Online: true, LastSeen: time.Now(),
				Runtimes: []protocol.RuntimeProbe{{Kind: "claude", Version: "2.1.0", OK: true}, {Kind: "codex", Problem: "not found in PATH"}}},
			{ID: "mac_2", Name: "build-box", State: protocol.MachinePending, LastSeen: time.Now().Add(-3 * time.Hour)},
			{ID: "mac_3", Name: "old-box", State: protocol.MachineRevoked, LastSeen: time.Now().Add(-48 * time.Hour)},
		},
		Bots: []protocol.Bot{
			{ID: "b1", Name: "coder", Runtime: "claude", Online: true, Machine: "mbp", MachineID: "mac_1", Description: "Writes code", MaxConcurrent: 4},
		},
		Projects: []protocol.Project{
			{ID: "prj_1", Name: "solax", Machine: "mbp", MachineID: "mac_1", Path: "~/codes/solax", Online: true},
		},
	}
}

type harness struct {
	p  *Page
	rt *ui.Router
	tt *ui.Tester
}

func open(t *testing.T, snap remote.Snapshot, loc string) *harness {
	t.Helper()
	h := &harness{}
	rem := remote.New(func(fn func()) { fn() })
	rem.Seed(snap)
	confirm := &widget.Confirm{}
	h.rt = ui.NewRouter(loc)
	h.rt.Transition = ui.PageNone
	h.p = New(rem, confirm, func(loc string) { h.rt.Push(loc) })
	widget.SetChrome(widget.Chrome{Main: h.rt})
	t.Cleanup(func() { widget.SetChrome(widget.Chrome{}) })
	h.tt = ui.NewTester(func() {
		h.rt.View(func(r *ui.Route) {
			if r.Match(route.Machines) {
				h.p.View(r)
				return
			}
			ui.Text("page " + r.Path())
		})
		confirm.View()
	}, 1240, 1400)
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
	h := open(t, sample(), route.Machines)
	for _, want := range []string{"mbp", locales.BotsAndProjects(1, 1), locales.MachineAsksToJoin("build-box"), locales.MachinesRevoked(), "old-box", "solax setup local", "solax daemon start"} {
		if !h.tt.HasText(want) {
			t.Errorf("the list has no %q: %q", want, h.tt.Texts())
		}
	}
	if h.tt.HasText("2.1.0") || h.tt.HasText("mac_1") {
		t.Fatalf("the list shows the page of a machine: %q", h.tt.Texts())
	}

	h.click(t, "mbp")
	if h.rt.Location() != route.Machine("mac_1") {
		t.Fatalf("mbp opened %q", h.rt.Location())
	}
	for _, want := range []string{"mac_1", "2.1.0", "not found in PATH", locales.RuntimeReady(), locales.RuntimeNotAvailable(), "coder", "~/codes/solax", locales.RevokeMachineTitle()} {
		if !h.tt.HasText(want) {
			t.Errorf("the page of mbp has no %q: %q", want, h.tt.Texts())
		}
	}
	h.rt.Back()
	h.tt.Frame()
	if h.rt.Location() != route.Machines {
		t.Fatalf("a row click did not push: back opened %q", h.rt.Location())
	}
}

func TestLinks(t *testing.T) {
	h := open(t, sample(), route.Machine("mac_1"))
	h.click(t, locales.NewBotHere())
	if h.rt.Location() != route.NewBotOn("mac_1") {
		t.Fatalf("New bot here opened %q", h.rt.Location())
	}
	h.rt.Back()
	h.tt.Frame()
	var addedOn string
	h.p.SetAddProject(func(machineID string) { addedOn = machineID })
	h.click(t, locales.NewProjectHere())
	if addedOn != "mac_1" || h.rt.Location() != route.Machine("mac_1") {
		t.Fatalf("New project here called %q and moved to %q", addedOn, h.rt.Location())
	}
	h.click(t, "coder")
	if h.rt.Location() != route.Bot("b1") {
		t.Fatalf("the bot row opened %q", h.rt.Location())
	}
	h.rt.Back()
	h.tt.Frame()
	h.click(t, "solax")
	if h.rt.Location() != route.Project("prj_1") {
		t.Fatalf("the project row opened %q", h.rt.Location())
	}
	h.rt.Back()
	h.tt.Frame()
	h.click(t, locales.BackTo(locales.NavMachines()))
	if h.rt.Location() != route.Machines {
		t.Fatalf("the back link opened %q", h.rt.Location())
	}
}

func TestRevoked(t *testing.T) {
	h := open(t, sample(), route.Machine("mac_3"))
	if !h.tt.HasText(locales.RuntimesNotReported()) || !h.tt.HasText(locales.MachineNoBots()) || h.tt.HasText(locales.RevokeMachineTitle()) || h.tt.HasText(locales.NewBotHere()) || h.tt.HasText(locales.NewProjectHere()) {
		t.Fatalf("the page of a revoked machine: %q", h.tt.Texts())
	}
}

func TestStaleID(t *testing.T) {
	h := open(t, sample(), route.Machine("mac_1"))
	h.rt.Replace(route.Machine("mac_9"))
	h.tt.Frame()
	h.tt.Frame()
	if h.rt.Location() != route.Machines || !h.tt.HasText("mbp") {
		t.Fatalf("a stale id stays at %q: %q", h.rt.Location(), h.tt.Texts())
	}
}

func TestApprove(t *testing.T) {
	h := open(t, sample(), route.Machines)
	p, tt := h.p, h.tt
	if a, ok := tt.AccessNamed(locales.Approve()); !ok || !a.Disabled {
		t.Fatalf("Approve with no code: %+v", a)
	}
	h.click(t, codeField)
	tt.Type(" ABCD-1234 ")
	tt.Frame()
	if a, _ := tt.AccessNamed(locales.Approve()); a.Disabled {
		t.Fatal("Approve stays off with a code")
	}
	var errs []error
	p.rem.OnError = func(err error) { errs = append(errs, err) }
	h.click(t, locales.Approve())
	if len(errs) != 1 || !errors.Is(errs[0], remote.ErrNoClient) || p.code.Peek() != " ABCD-1234 " {
		t.Fatalf("offline approve: errors %v, code %q", errs, p.code.Peek())
	}

	p.Reset()
	tt.Frame()
	if a, _ := tt.AccessNamed(codeField); a.Value != "" {
		t.Fatalf("code after Reset = %q", a.Value)
	}
}

func TestNoPending(t *testing.T) {
	snap := sample()
	snap.Machines = snap.Machines[:1]
	h := open(t, snap, route.Machines)
	if _, ok := h.tt.AccessNamed(codeField); ok || h.tt.HasText(locales.MachinesRevoked()) {
		t.Fatalf("a pairing field or an empty group with no machine that waits: %q", h.tt.Texts())
	}
}

func TestRevokeAsks(t *testing.T) {
	h := open(t, sample(), route.Machine("mac_1"))
	h.click(t, locales.Revoke())
	if !h.tt.HasText(locales.RevokeMachineQuestion("mbp")) {
		t.Fatalf("no question: %q", h.tt.Texts())
	}
	h.click(t, locales.Cancel())
	if h.tt.HasText(locales.RevokeMachineQuestion("mbp")) {
		t.Fatal("Cancel left the question open")
	}
}

func TestStateMark(t *testing.T) {
	for s, want := range map[protocol.MachineState]widget.Mark{
		protocol.MachinePending:  widget.MarkWarn,
		protocol.MachineRevoked:  widget.MarkBad,
		protocol.MachineApproved: widget.MarkQuiet,
	} {
		if got := stateMark(s); got != want {
			t.Errorf("stateMark(%q) = %v, want %v", s, got, want)
		}
	}
}

func TestMachineDisplaysDiscoveredModelCountAndBotModelName(t *testing.T) {
	snap := sample()
	snap.Machines[0].Runtimes = []protocol.RuntimeProbe{
		{
			Kind: protocol.KindAgy, Version: "1.6.4", OK: true,
			Models: []protocol.ModelInfo{
				{ID: "gemini-4-neon", Name: "Gemini Neon", Default: true},
				{ID: "gemini-pro-orchestrator-neon", Name: "Orchestrator (Neon)", NoEffort: true},
			},
		},
	}
	snap.Bots[0].Runtime = protocol.KindAgy
	snap.Bots[0].Model = "gemini-4-neon"
	snap.Bots[0].Effort = "high"

	h := open(t, snap, route.Machine("mac_1"))
	if !h.tt.HasText(locales.RuntimeModelCount(2)) || !h.tt.HasText("Gemini Neon") {
		t.Fatalf("machine page missing model count or bot display name: %q", h.tt.Texts())
	}
	wantTip := "Gemini Neon (" + locales.SessionConfigDefault() + ")\nOrchestrator (Neon)"
	if got := runtimeModelsTip(snap.Machines[0].Runtimes[0].Models); got != wantTip {
		t.Fatalf("runtimeModelsTip = %q, want %q", got, wantTip)
	}
}
