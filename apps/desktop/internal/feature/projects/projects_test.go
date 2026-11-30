package projects

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/protocol"
)

func sample() remote.Snapshot {
	return remote.Snapshot{
		Machines: []protocol.Machine{{ID: "mac_1", Name: "mbp", State: protocol.MachineApproved}},
		Projects: []protocol.Project{
			{ID: "prj_1", Name: "solax", Machine: "mbp", Path: "~/codes/solax", Description: "The server"},
			{ID: "prj_2", Name: "app", Machine: "mbp", Path: "~/src/app"},
			{ID: "prj_3", Name: "notes", Kind: "managed", Machine: "mbp", Path: "~/.solax/projects/notes"},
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
	rt.Transition = ui.TransitionNone
	tt := ui.NewTester(func(c *ui.Context) {
		rt.View(c, func(r *ui.Route) {
			if r.Match(route.Projects()) {
				p.View(c, r)
				return
			}
			ui.Text(c, "page "+r.Path())
		})
		confirm.View(c)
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
	p, rt, tt := open(t, sample(), route.Projects())
	if !tt.HasText("~/codes/solax") || tt.HasText(locales.ProjectAdd()) {
		t.Fatalf("want the detail of solax, got %q", tt.Texts())
	}
	click(t, tt, locales.ProjectEdit())
	f := p.form
	if !f.open || f.editing != "prj_1" || f.name != "solax" || f.path != "~/codes/solax" || !tt.HasText(locales.EditProject()) {
		t.Fatalf("edit form = %+v: %q", f, tt.Texts())
	}
	click(t, tt, locales.Cancel())
	click(t, tt, locales.NewProject())
	if !p.form.open || p.form.editing != "" || p.form.machine != "mbp" || !tt.HasText(locales.ProjectAdd()) {
		t.Fatalf("new form = %+v: %q", p.form, tt.Texts())
	}
	click(t, tt, locales.Close())
	click(t, tt, "app")
	if rt.Location() != route.Project("prj_2") || p.form.open || !tt.HasText("~/src/app") {
		t.Fatalf("app not shown at %q: %q", rt.Location(), tt.Texts())
	}

	rt.Replace(route.Project("prj_3"))
	tt.Frame()
	click(t, tt, locales.ProjectEdit())
	if !p.form.managed || !tt.HasText("~/.solax/projects/notes") || tt.HasText("~/src/my-app") {
		t.Fatalf("managed edit form = %+v: %q", p.form, tt.Texts())
	}

	p.Reset()
	tt.Frame()
	if p.form.open || tt.HasText(locales.EditProject()) {
		t.Fatalf("after Reset: form %+v", p.form)
	}
}

func TestStaleQuery(t *testing.T) {
	_, rt, tt := open(t, sample(), route.Project("prj_9"))
	tt.Frame()
	if rt.Location() != route.Projects() || !tt.HasText("~/codes/solax") {
		t.Fatalf("a stale query stays at %q: %q", rt.Location(), tt.Texts())
	}
}

func TestOfflineSave(t *testing.T) {
	p, _, tt := open(t, sample(), route.Projects())
	var errs []error
	p.rem.OnError = func(err error) { errs = append(errs, err) }
	click(t, tt, locales.ProjectEdit())
	p.form.path = "~/src/solax"
	tt.Frame()
	click(t, tt, locales.Save())
	if len(errs) != 1 || p.form.busy || !p.form.open || p.form.path != "~/src/solax" {
		t.Fatalf("offline save: errors %v, form %+v", errs, p.form)
	}
}

func TestPatch(t *testing.T) {
	old := protocol.Project{Name: "solax", Path: "~/codes/solax", Description: "The server"}
	r := patch(old, "solax", "~/src/solax", "The server")
	if r.Name != nil || r.Description != nil || r.Path == nil || *r.Path != "~/src/solax" {
		t.Fatalf("patch = %+v", r)
	}
	if r := patch(old, old.Name, old.Path, old.Description); r != (protocol.UpdateProjectRequest{}) {
		t.Fatalf("no change gave %+v", r)
	}
}
