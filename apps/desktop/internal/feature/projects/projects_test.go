package projects

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/local"
	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/client"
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
	}, nil)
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
		h.p.OverlayView()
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

func TestFilesButtonOpensFilesExplorer(t *testing.T) {
	h := open(t, sample(), route.Project("prj_1"))
	if h.tt.HasText(locales.ProjectOverview()) {
		t.Fatal("legacy Overview/Files segmented toggle should not render")
	}
	h.click(t, locales.ProjectFiles())
	if want := route.FilesAt("mac_1", "~/codes/solax"); h.rt.Location() != want {
		t.Fatalf("Files button opened %q, want %q", h.rt.Location(), want)
	}
}

func TestBrowseDialog(t *testing.T) {
	h := open(t, sample(), route.Project("prj_1"))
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

func TestAddProjectDialog(t *testing.T) {
	h := open(t, sample(), route.Projects)
	p := h.p
	d := p.addDialog

	h.click(t, locales.NewProject())
	if h.rt.Location() != route.Projects || !p.AddDialogOpen() || d.browser.machine.Peek() != "mac_1" || !h.tt.HasText(locales.ProjectAdd()) {
		t.Fatalf("add dialog at %q, open=%v, machine=%q: %q", h.rt.Location(), p.AddDialogOpen(), d.browser.machine.Peek(), h.tt.Texts())
	}
	if a, ok := h.tt.AccessNamed(locales.ProjectAdd()); !ok || !a.Disabled {
		t.Fatalf("Add project with no name: %+v", a)
	}

	d.path.Set("~/src/api")
	h.tt.Frame()
	if got := d.name.Peek(); got != "api" {
		t.Fatalf("auto-derived name = %q, want api", got)
	}
	if a, ok := h.tt.AccessNamed(locales.ProjectAdd()); !ok || a.Disabled {
		t.Fatalf("Add project should be enabled with valid path and name: %+v", a)
	}

	h.click(t, locales.ProjectAdd())
	if d.busy.Peek() || !p.AddDialogOpen() || h.rt.Location() != route.Projects || !h.tt.HasText(locales.NotConnected()) {
		t.Fatalf("offline add: busy=%v open=%v loc=%q texts=%q", d.busy.Peek(), p.AddDialogOpen(), h.rt.Location(), h.tt.Texts())
	}

	d.name.Set("solax")
	h.tt.Frame()
	if !h.tt.HasText(locales.ProjectNameExists("solax", "mbp")) {
		t.Fatalf("missing duplicate hint: %q", h.tt.Texts())
	}
	if a, ok := h.tt.AccessNamed(locales.ProjectAdd()); !ok || !a.Disabled {
		t.Fatalf("Add project should be disabled on duplicate name: %+v", a)
	}

	d.name.Set("api")
	d.path.Set("src/api")
	h.tt.Frame()
	if !h.tt.HasText(locales.ProjectPathInvalid()) {
		t.Fatalf("missing invalid path hint: %q", h.tt.Texts())
	}

	h.click(t, locales.Cancel())
	if p.AddDialogOpen() || h.rt.Location() != route.Projects {
		t.Fatalf("Cancel left open=%v at %q", p.AddDialogOpen(), h.rt.Location())
	}

	h.click(t, locales.ProjectAddOn("dgx0"))
	if !p.AddDialogOpen() || d.browser.machine.Peek() != "mac_2" || h.rt.Location() != route.Projects {
		t.Fatalf("per-machine add: open=%v machine=%q loc=%q", p.AddDialogOpen(), d.browser.machine.Peek(), h.rt.Location())
	}
	h.click(t, locales.Cancel())
	if len(h.tt.Untracked())+len(h.tt.OwnedWrites())+len(h.tt.StaticEffects()) > 0 {
		t.Fatalf("effects: untracked=%v owned=%v static=%v", h.tt.Untracked(), h.tt.OwnedWrites(), h.tt.StaticEffects())
	}
}

func TestDeriveProjectName(t *testing.T) {
	for input, want := range map[string]string{
		"":                        "",
		"~":                       "",
		"/":                       "",
		"~/codes/solax":           "solax",
		"~/codes/solax/":          "solax",
		"/Users/a/My Cool App":    "My-Cool-App",
		"/Users/a/.hidden_repo":   "hidden_repo",
		"/Users/a/proj.v2_beta-1": "proj.v2_beta-1",
		"/Users/a/中文项目":           "",
	} {
		if got := deriveProjectName(input); got != want {
			t.Errorf("deriveProjectName(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestAddProjectDialogBrowseAndSubmit(t *testing.T) {
	var createdReq protocol.CreateProjectRequest
	var createdProj protocol.Project
	created := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/machines/mac_1/directories":
			var req protocol.DirectoryRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			var entries []protocol.DirectoryEntry
			switch req.Path {
			case "~":
				entries = []protocol.DirectoryEntry{{Name: "codes", IsDirectory: true}}
			case "~/codes":
				entries = []protocol.DirectoryEntry{{Name: "crush", IsDirectory: true}}
			}
			_ = json.NewEncoder(w).Encode(protocol.DirectoryList{Entries: entries})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/projects":
			if err := json.NewDecoder(r.Body).Decode(&createdReq); err != nil {
				t.Errorf("decode create project request: %v", err)
			}
			createdProj = protocol.Project{
				ID:          "prj_new",
				Name:        createdReq.Name,
				Description: createdReq.Description,
				Kind:        "local",
				MachineID:   "mac_1",
				Machine:     "mbp",
				Path:        createdReq.Path,
				Online:      true,
			}
			_ = json.NewEncoder(w).Encode(createdProj)
			select {
			case created <- struct{}{}:
			default:
			}
		case r.Method == http.MethodGet && r.URL.Path == "/v1/projects":
			list := append([]protocol.Project(nil), sample().Projects...)
			if createdProj.ID != "" {
				list = append(list, createdProj)
			}
			_ = json.NewEncoder(w).Encode(list)
		default:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`[]`))
		}
	}))
	defer srv.Close()

	queue := make(chan func(), 32)
	drain := func() {
		for {
			select {
			case fn := <-queue:
				fn()
			default:
				return
			}
		}
	}
	snap := sample()
	snap.Client = client.New(srv.URL, "sxc_test")
	rem := remote.New(func(fn func()) { queue <- fn })
	rem.Seed(snap)
	store := local.New(filepath.Join(t.TempDir(), "app.json"), func(fn func()) { fn() })
	store.SetProfile("default", srv.URL)
	confirm := &widget.Confirm{}
	rt := ui.NewRouter(route.Projects)
	rt.Transition = ui.PageNone
	p := New(rem, confirm, func(loc string) { rt.Push(loc) }, store)
	p.toggleMachine("mac_1")
	if !p.collapsedMachines.PeekHas("mac_1") {
		t.Fatal("expected mac_1 to start collapsed")
	}

	widget.SetChrome(widget.Chrome{Main: rt})
	t.Cleanup(func() { widget.SetChrome(widget.Chrome{}) })
	tt := ui.NewTester(func() {
		rt.View(func(r *ui.Route) { p.View(r) })
		p.OverlayView()
		confirm.View()
	}, 1240, 860)
	defer tt.Close()

	p.OpenAddDialog("mac_1")
	waitOption := func(want string) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			drain()
			tt.Frame()
			if _, ok := tt.AccessNamed(locales.ProjectBrowseOpen(want)); ok {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for option %q in %q", want, tt.Texts())
	}

	waitOption("codes")
	if err := tt.Click(locales.ProjectBrowseOpen("codes")); err != nil {
		t.Fatal(err)
	}
	waitOption("crush")
	if err := tt.Click("crush"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := p.addDialog.path.Peek(); got != "~/codes/crush" {
		t.Fatalf("selected path = %q, want ~/codes/crush", got)
	}
	if got := p.addDialog.name.Peek(); got != "crush" {
		t.Fatalf("auto-derived name = %q, want crush", got)
	}
	p.addDialog.desc.Set("CLI agent")
	tt.Frame()

	if err := tt.Click(locales.ProjectAdd()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-created:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for CreateProject request")
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		drain()
		tt.Frame()
		if !p.AddDialogOpen() {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if p.AddDialogOpen() {
		t.Fatal("dialog did not close after CreateProject succeeded")
	}
	if createdReq.Machine != "mac_1" || createdReq.Path != "~/codes/crush" || createdReq.Name != "crush" || createdReq.Description != "CLI agent" {
		t.Fatalf("created request = %+v", createdReq)
	}
	if rt.Location() != route.Projects {
		t.Fatalf("adding project changed location to %q, want %q", rt.Location(), route.Projects)
	}
	if p.collapsedMachines.PeekHas("mac_1") {
		t.Fatal("adding project did not expand collapsed machine in sidebar")
	}
	if recents := readRecentFolders(store).Machines["mac_1"]; !slices.Equal(recents, []string{"~/codes/crush"}) {
		t.Fatalf("recent folders = %#v, want [~/codes/crush]", recents)
	}
	if !slices.ContainsFunc(rem.Projects(), func(pr protocol.Project) bool { return pr.ID == "prj_new" && pr.Name == "crush" }) {
		t.Fatalf("new project missing from remote state: %+v", rem.Projects())
	}
	if len(tt.Untracked())+len(tt.OwnedWrites())+len(tt.StaticEffects()) > 0 {
		t.Fatalf("effects: untracked=%v owned=%v static=%v", tt.Untracked(), tt.OwnedWrites(), tt.StaticEffects())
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
