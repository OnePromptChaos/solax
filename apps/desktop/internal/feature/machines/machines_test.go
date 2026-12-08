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
	return remote.Snapshot{Machines: []protocol.Machine{
		{ID: "mac_1", Name: "mbp", State: protocol.MachineApproved, Online: true, LastSeen: time.Now(),
			Runtimes: []protocol.RuntimeProbe{{Kind: "claude", Version: "2.1.0", OK: true}, {Kind: "codex", Problem: "not found in PATH"}}},
		{ID: "mac_2", Name: "build-box", State: protocol.MachinePending, LastSeen: time.Now().Add(-3 * time.Hour)},
	}}
}

func open(t *testing.T, snap remote.Snapshot, loc string) (*Page, *ui.Router, *ui.Tester) {
	t.Helper()
	rem := remote.New(func(fn func()) { fn() })
	rem.Seed(snap)
	p := New(rem)
	rt := ui.NewRouter(loc)
	rt.Transition = ui.PageNone
	widget.SetChrome(widget.Chrome{Main: rt})
	t.Cleanup(func() { widget.SetChrome(widget.Chrome{}) })
	tt := ui.NewTester(func() {
		rt.View(func(r *ui.Route) {
			if r.Match(route.Machines()) {
				p.View(r)
				return
			}
			ui.Text("page " + r.Path())
		})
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
	_, rt, tt := open(t, sample(), route.Chat())
	rt.Push(route.Machines())
	tt.Frame()
	for _, want := range []string{"mac_1", "2.1.0", "not found in PATH", locales.RuntimeReady(), locales.RuntimeNotAvailable()} {
		if !tt.HasText(want) {
			t.Fatalf("the detail of mbp lacks %q: %q", want, tt.Texts())
		}
	}
	click(t, tt, "build-box")
	if rt.Location() != route.Machine("mac_2") || !tt.HasText("mac_2") || tt.HasText("2.1.0") {
		t.Fatalf("build-box not shown at %q: %q", rt.Location(), tt.Texts())
	}
	rt.Back()
	tt.Frame()
	if rt.Location() != route.Chat() {
		t.Fatalf("a row click pushed: back opened %q", rt.Location())
	}

	rt.Replace(route.Machine("mac_9"))
	tt.Frame()
	tt.Frame()
	if rt.Location() != route.Machines() || !tt.HasText("mac_1") {
		t.Fatalf("a stale query stays at %q: %q", rt.Location(), tt.Texts())
	}
}

func TestApprove(t *testing.T) {
	p, _, tt := open(t, sample(), route.Machines())
	if a, ok := tt.AccessNamed(locales.Approve()); !ok || !a.Disabled {
		t.Fatalf("Approve with no code: %+v", a)
	}
	click(t, tt, codeField)
	tt.Type(" ABCD-1234 ")
	tt.Frame()
	if a, _ := tt.AccessNamed(locales.Approve()); a.Disabled {
		t.Fatal("Approve stays off with a code")
	}
	var errs []error
	p.rem.OnError = func(err error) { errs = append(errs, err) }
	click(t, tt, locales.Approve())
	if len(errs) != 1 || !errors.Is(errs[0], remote.ErrNoClient) || p.code.Peek() != " ABCD-1234 " {
		t.Fatalf("offline approve: errors %v, code %q", errs, p.code.Peek())
	}

	p.Reset()
	tt.Frame()
	if a, _ := tt.AccessNamed(codeField); a.Value != "" {
		t.Fatalf("code after Reset = %q", a.Value)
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
