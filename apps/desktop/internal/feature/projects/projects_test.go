package projects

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

func sample() remote.Snapshot {
	now := time.Now()
	return remote.Snapshot{
		Machines: []protocol.Machine{
			{ID: "mac_1", Name: "mbp", State: protocol.MachineApproved, Online: true,
				Runtimes: []protocol.RuntimeProbe{{Kind: protocol.KindClaude, Version: "2.1.0", OK: true}}},
			{ID: "mac_2", Name: "dgx0", State: protocol.MachineApproved},
		},
		Projects: []protocol.Project{
			{ID: "prj_1", Name: "solax", Machine: "mbp", MachineID: "mac_1", Path: "~/codes/solax", Description: "The server", Online: true},
			{ID: "prj_2", Name: "app", Machine: "dgx0", MachineID: "mac_2", Path: "~/src/app"},
			{ID: "prj_3", Name: "notes", Kind: "managed", Machine: "mbp", MachineID: "mac_1", Path: "~/.solax/projects/notes"},
		},
		Tasks: []protocol.Task{
			{ID: "tsk_1", TargetKind: protocol.TargetBot, Bot: "coder", Project: "solax", ProjectID: "prj_1", State: protocol.TaskRunning, Title: "Add a README", CreatedAt: now.Add(-time.Minute)},
			{ID: "tsk_2", TargetKind: protocol.TargetBot, Bot: "reviewer", Project: "solax", ProjectID: "prj_1", State: protocol.TaskDone, Title: "Review the README", CreatedAt: now.Add(-time.Hour)},
			{ID: "tsk_3", TargetKind: protocol.TargetDirect, Runtime: protocol.KindClaude, Project: "app", ProjectID: "prj_2", State: protocol.TaskDone, Title: "Fix the app", CreatedAt: now.Add(-time.Hour)},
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
			switch {
			case r.Match(route.Projects):
				h.p.View(r)
				return
			case r.Match(route.NewSession):
				h.p.NewSessionView(r)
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
	h := open(t, sample(), route.Projects)
	for _, want := range []string{"mbp", "dgx0", "solax", "The server", "~/codes/solax", locales.MadeBySolax(), locales.RunningCount(1), locales.SessionCount(1), locales.NoDescription()} {
		if !h.tt.HasText(want) {
			t.Errorf("the list has no %q: %q", want, h.tt.Texts())
		}
	}
	if h.tt.HasText(locales.FieldProjectDescHelp()) {
		t.Fatalf("the list shows the page of a project: %q", h.tt.Texts())
	}
	h.click(t, "app")
	if h.rt.Location() != route.Project("prj_2") || !h.tt.HasText("Fix the app") {
		t.Fatalf("app did not open at %q: %q", h.rt.Location(), h.tt.Texts())
	}
	h.rt.Back()
	h.tt.Frame()
	if h.rt.Location() != route.Projects {
		t.Fatalf("a row click did not push: back opened %q", h.rt.Location())
	}
}

func TestPage(t *testing.T) {
	h := open(t, sample(), route.Project("prj_1"))
	for _, want := range []string{locales.NavChats(), "Add a README", "Review the README", locales.SessionCount(2), "mbp"} {
		if !h.tt.HasText(want) {
			t.Errorf("the page of solax has no %q: %q", want, h.tt.Texts())
		}
	}
	if h.tt.HasText("Fix the app") {
		t.Errorf("the page of solax shows a task of app: %q", h.tt.Texts())
	}
	h.click(t, "Add a README")
	if !slices.Equal(h.opened, []string{route.Task("tsk_1")}) {
		t.Fatalf("a task row opened %q", h.opened)
	}
	h.click(t, "mbp")
	if h.rt.Location() != route.Machine("mac_1") {
		t.Fatalf("the machine link opened %q", h.rt.Location())
	}
	h.rt.Back()
	h.tt.Frame()
	h.click(t, locales.BackTo(locales.NavProjects()))
	if h.rt.Location() != route.Projects {
		t.Fatalf("the back link opened %q", h.rt.Location())
	}
}

func TestFilesSection(t *testing.T) {
	h := open(t, sample(), route.Project("prj_1"))
	if h.tt.HasText("Choose a file") {
		t.Fatal("file preview is visible before selecting Files")
	}
	h.click(t, "Files")
	if !h.tt.HasText("Read-only files in the saved project folder.") || !h.tt.HasText("Choose a file") {
		t.Fatalf("files section is not shown: %q", h.tt.Texts())
	}
	h.click(t, "Overview")
	if h.tt.HasText("Choose a file") {
		t.Fatal("overview left the file preview visible")
	}
}

func TestBrowseDialog(t *testing.T) {
	h := open(t, sample(), route.NewProject)
	h.click(t, "Browse…")
	if !h.tt.HasText("Choose project folder") || !h.tt.HasText("Places") || !h.tt.HasText("Home") {
		t.Fatalf("browse dialog is not shown: %q", h.tt.Texts())
	}
	h.click(t, locales.Cancel())
	if h.tt.HasText("Choose project folder") {
		t.Fatal("cancel left the browse dialog open")
	}
}

func TestManaged(t *testing.T) {
	h := open(t, sample(), route.Project("prj_3"))
	if !h.tt.HasText("~/.solax/projects/notes") || !h.tt.HasText(locales.ProjectManagedHelp()) {
		t.Fatalf("the folder of a managed project: %q", h.tt.Texts())
	}
	if _, ok := h.tt.AccessByRole(ui.RoleTextField, "~/src/my-app"); ok {
		t.Fatal("the folder of a managed project can change")
	}
}

func TestStaleID(t *testing.T) {
	h := open(t, sample(), route.Project("prj_9"))
	h.tt.Frame()
	if h.rt.Location() != route.Projects || !h.tt.HasText("~/codes/solax") {
		t.Fatalf("a stale id stays at %q: %q", h.rt.Location(), h.tt.Texts())
	}
}

func TestEdits(t *testing.T) {
	h := open(t, sample(), route.Project("prj_1"))
	d := &h.p.draft
	if d.name.value.Peek() != "solax" || d.path.value.Peek() != "~/codes/solax" || h.tt.HasText(locales.UnsavedChanges()) {
		t.Fatalf("draft = %q/%q, save bar shown = %v", d.name.value.Peek(), d.path.value.Peek(), h.tt.HasText(locales.UnsavedChanges()))
	}
	d.path.value.Set("~/src/solax")
	h.tt.Frame()
	if !h.tt.HasText(locales.UnsavedChanges()) {
		t.Fatalf("changed draft: no save bar in %q", h.tt.Texts())
	}
	h.click(t, locales.Cancel())
	if d.path.value.Peek() != "~/codes/solax" || h.tt.HasText(locales.UnsavedChanges()) {
		t.Fatalf("after Cancel: path %q", d.path.value.Peek())
	}

	var errs []error
	h.p.rem.OnError = func(err error) { errs = append(errs, err) }
	d.path.value.Set("~/src/solax")
	h.tt.Frame()
	h.click(t, locales.Save())
	if len(errs) != 1 || !errors.Is(errs[0], remote.ErrNoClient) || d.busy.Peek() || d.path.value.Peek() != "~/src/solax" {
		t.Fatalf("offline save: errors %v, busy %v, path %q", errs, d.busy.Peek(), d.path.value.Peek())
	}

	h.p.Reset()
	h.tt.Frame()
	if d.path.value.Peek() != "~/codes/solax" || h.tt.HasText(locales.UnsavedChanges()) {
		t.Fatalf("after Reset: path %q, save bar shown = %v", d.path.value.Peek(), h.tt.HasText(locales.UnsavedChanges()))
	}
}

func TestRemoveAsks(t *testing.T) {
	h := open(t, sample(), route.Project("prj_1"))
	h.click(t, locales.ProjectRemove())
	if !h.tt.HasText(locales.ProjectRemoveQuestion("solax")) {
		t.Fatalf("no question: %q", h.tt.Texts())
	}
	h.click(t, locales.Cancel())
	if h.tt.HasText(locales.ProjectRemoveQuestion("solax")) {
		t.Fatal("Cancel left the question open")
	}
}

func TestNewForm(t *testing.T) {
	h := open(t, sample(), route.Projects)
	p := h.p
	h.click(t, locales.NewProject())
	if h.rt.Location() != route.NewProject || p.form.machine.Peek() != "mbp" || !h.tt.HasText(locales.ProjectAdd()) {
		t.Fatalf("new form at %q, machine %q: %q", h.rt.Location(), p.form.machine.Peek(), h.tt.Texts())
	}
	if a, ok := h.tt.AccessNamed(locales.ProjectAdd()); !ok || !a.Disabled {
		t.Fatalf("Add project with no name: %+v", a)
	}
	var errs []error
	p.rem.OnError = func(err error) { errs = append(errs, err) }
	p.form.name.Set("api")
	p.form.path.Set("~/src/api")
	h.tt.Frame()
	h.click(t, locales.ProjectAdd())
	if len(errs) != 1 || p.form.busy.Peek() || h.rt.Location() != route.NewProject || p.form.name.Peek() != "api" {
		t.Fatalf("offline add: errors %v, at %q, busy %v, name %q", errs, h.rt.Location(), p.form.busy.Peek(), p.form.name.Peek())
	}
	h.click(t, locales.Cancel())
	if h.rt.Location() != route.Projects || p.form.name.Peek() != "" {
		t.Fatalf("Cancel went to %q and kept name %q", h.rt.Location(), p.form.name.Peek())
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
