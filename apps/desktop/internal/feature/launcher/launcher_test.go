package launcher

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/inbox"
	"github.com/austiecodes/solax/apps/desktop/internal/data/local"
	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/protocol"
)

func sample() remote.Snapshot {
	now := time.Now()
	return remote.Snapshot{
		Tasks: []protocol.Task{
			{ID: "tsk_2", Agent: "tester", State: "done", Title: "Run tests", CreatedAt: now},
			{ID: "tsk_1", Agent: "coder", State: "running", Title: "Add a README", CreatedAt: now},
		},
		Agents: []protocol.Agent{{ID: "a1", Name: "coder", Runtime: "pi", Machine: "mbp"}},
	}
}

type fixture struct {
	o    *Overlay
	rt   *ui.Router
	tt   *ui.Tester
	runs []string
}

func open(t *testing.T, snap remote.Snapshot) *fixture {
	t.Helper()
	rem := remote.New(func(fn func()) { fn() })
	rem.Seed(snap)
	f := &fixture{rt: ui.NewRouter(route.Chat())}
	f.rt.Transition = ui.PageNone
	f.o = New(rem, inbox.New(local.New("", nil)), Actions{
		Run: func(id string) bool {
			f.runs = append(f.runs, id)
			if id == "nav.agents" {
				f.rt.Push(route.Agents())
			}
			return true
		},
		Handles: func(id string) bool { return strings.HasPrefix(id, "nav.") || id == "palette.open" },
		Open:    func(loc string) { f.rt.Push(loc) },
	})
	f.tt = ui.NewTester(func() {
		f.rt.View(func(r *ui.Route) { ui.Text("page " + r.Path()) })
		f.o.View()
	}, 1240, 820)
	return f
}

func titles(items []item) []string {
	var out []string
	for _, it := range items {
		out = append(out, it.title)
	}
	return out
}

func TestMatches(t *testing.T) {
	f := open(t, sample())
	if got := matches(f.o.items(), "rdme"); len(got) == 0 || got[0].title != "Add a README" {
		t.Fatalf("rdme matched %q", titles(got))
	}
	if got := matches(f.o.items(), "machines"); len(got) == 0 || got[0].title != locales.NavMachines() {
		t.Fatalf("machines matched %q", titles(got))
	}
	if got := matches(f.o.items(), "zzzq"); len(got) != 0 {
		t.Fatalf("zzzq matched %q", titles(got))
	}
	all := titles(f.o.items())
	if slices.Contains(all, locales.ActionReload()) || slices.Contains(all, strings.TrimSuffix(locales.ActionGoTo(), "…")) {
		t.Fatalf("items with no handler or the launcher itself: %q", all)
	}

	snap := sample()
	for i := range 8 {
		snap.Tasks = append(snap.Tasks, protocol.Task{ID: fmt.Sprintf("tsk_x%d", i), Title: fmt.Sprintf("Old %d", i)})
	}
	f = open(t, snap)
	n := 0
	for _, it := range matches(f.o.items(), "") {
		if it.task != nil {
			n++
		}
	}
	if n != recentTasks {
		t.Fatalf("an empty query lists %d tasks, want %d", n, recentTasks)
	}
}

func TestOverlay(t *testing.T) {
	f := open(t, sample())
	f.o.Open()
	f.tt.Frame()
	if !f.tt.HasText(locales.NavTasks()) || !f.tt.HasText(locales.PaletteActions()) || !f.tt.HasText(locales.NavAgents()) {
		t.Fatalf("launcher groups missing: %q", f.tt.Texts())
	}
	f.tt.Type("run tests")
	f.tt.Key(0, ui.KeyEnter)
	f.tt.Frame()
	if f.o.open.Peek() || f.rt.Location() != route.Task("tsk_2") {
		t.Fatalf("launcher: open %v location %q", f.o.open.Peek(), f.rt.Location())
	}
	f.rt.Back()
	f.tt.Frame()
	if f.rt.Location() != route.Chat() {
		t.Fatalf("the launcher replaced the page: back opened %q", f.rt.Location())
	}

	f.o.Open()
	f.tt.Frame()
	f.tt.Type("agents")
	f.tt.Key(0, ui.KeyEnter)
	f.tt.Frame()
	if !slices.Equal(f.runs, []string{"nav.agents"}) || f.rt.Location() != route.Agents() {
		t.Fatalf("the action ran %q and opened %q", f.runs, f.rt.Location())
	}

	f.o.Open()
	f.tt.Frame()
	if f.o.query.Peek() != "" {
		t.Fatalf("Open kept the query %q", f.o.query.Peek())
	}
	f.tt.Key(0, ui.KeyDown)
	f.tt.Key(0, ui.KeyEnter)
	f.tt.Frame()
	if f.rt.Location() != route.Task("tsk_1") {
		t.Fatalf("Down and Return opened %q", f.rt.Location())
	}

	f.o.Open()
	f.tt.Frame()
	f.o.Reset()
	f.tt.Frame()
	if f.tt.HasText(locales.PaletteActions()) {
		t.Fatalf("Reset did not close the launcher: %q", f.tt.Texts())
	}
}
