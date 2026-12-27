package projects

import (
	"image/png"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/local"
	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestSidebarProjectAlignmentAndIndoorChevron(t *testing.T) {
	t.Cleanup(func() { theme.Set(theme.Default) })
	theme.Set(theme.GitHub)

	now := time.Now()
	snap := remote.Snapshot{
		Machines: []protocol.Machine{
			{
				ID: "mac_1", Name: "mbp", State: protocol.MachineApproved, Online: true,
				Runtimes: []protocol.RuntimeProbe{{Kind: protocol.KindClaude, Version: "2.1.0", OK: true}},
			},
		},
		Projects: []protocol.Project{
			{ID: "prj_codes", Name: "codes", Machine: "mbp", MachineID: "mac_1", Path: "~/codes", Online: true},
			{ID: "prj_solax", Name: "solax", Machine: "mbp", MachineID: "mac_1", Path: "~/codes/solax", Online: true},
		},
		Tasks: []protocol.Task{
			{
				ID: "tsk_parent", ProjectID: "prj_codes", RequestedBy: "human",
				TargetKind: protocol.TargetDirect, Runtime: protocol.KindClaude,
				Title: "Audit remote LSP flow", State: protocol.TaskRunning, CreatedAt: now.Add(-2 * time.Minute),
			},
			{
				ID: "tsk_child", ProjectID: "prj_codes", RequestedBy: "delegate",
				ParentSessionID: "task/tsk_parent", Number: 1,
				TargetKind: protocol.TargetBot, Bot: "Reviewer",
				Title: "Verify desktop sidebar layout", State: protocol.TaskRunning, CreatedAt: now.Add(-time.Minute),
			},
			{
				ID: "tsk_done", ProjectID: "prj_codes", RequestedBy: "human",
				TargetKind: protocol.TargetBot, Bot: "Coder",
				Title: "Fix path normalization", State: protocol.TaskDone, CreatedAt: now.Add(-time.Hour),
			},
		},
	}

	h := open(t, snap, route.Projects)
	var openedSessions []string
	h.p.SetOpenSession(func(id string) { openedSessions = append(openedSessions, id) })

	side := &harness{tt: ui.NewTester(func() {
		theme.SyncDark(ui.Current())
		ui.Column().Style(
			s.Width(s.Fill), s.Height(s.Fill), s.Padding(8, 10),
			s.Background(theme.Chrome),
		).Children(func() {
			ui.ScrollView().Style(s.Grow(1), s.MinHeight(0)).Children(func() {
				h.p.Sidebar(func(loc string) bool { return loc == route.Task("tsk_parent") })
			})
		})
	}, 290, 440)}
	defer side.tt.Close()
	side.tt.SetDark(true)
	side.tt.Frame()
	side.tt.Advance(200 * time.Millisecond)
	side.tt.Frame()

	codesBtn, ok := side.tt.AccessByRole(ui.RoleButton, "codes")
	if !ok {
		t.Fatal("missing project button for codes")
	}
	solaxBtn, ok := side.tt.AccessByRole(ui.RoleButton, "solax")
	if !ok {
		t.Fatal("missing project button for solax")
	}
	if codesBtn.Bounds.X != solaxBtn.Bounds.X {
		t.Fatalf("project inner button X misaligned: codes=%v solax=%v", codesBtn.Bounds.X, solaxBtn.Bounds.X)
	}

	codesText, ok := side.tt.Find("codes")
	if !ok {
		t.Fatal("missing codes text")
	}
	solaxText, ok := side.tt.Find("solax")
	if !ok {
		t.Fatal("missing solax text")
	}
	if codesText.X != solaxText.X {
		t.Fatalf("project name X misaligned: codes=%v solax=%v", codesText.X, solaxText.X)
	}

	chev, ok := side.tt.AccessByRole(ui.RoleButton, locales.ProjectSessionsCollapse("codes"))
	if !ok {
		t.Fatal("missing indoor disclosure button for codes")
	}
	if chev.Bounds.X >= codesBtn.Bounds.X {
		t.Fatalf("expected chevron to sit left of project button: chev=%+v codesBtn=%+v", chev.Bounds, codesBtn.Bounds)
	}
	chevCenterX := chev.Bounds.X + chev.Bounds.W/2
	wantTrunkX := float32(10) + treeOuterW + treeInnerX
	if diff := math.Abs(float64(chevCenterX - wantTrunkX)); diff > 1.0 {
		t.Fatalf("chevron center X = %.2f, want aligned with level-2 trunk X = %.2f (diff=%.2f)", chevCenterX, wantTrunkX, diff)
	}

	img := side.tt.Image()
	bg := img.RGBAAt(2, img.Bounds().Max.Y-2)
	scanPillLeft := func(startX, midY int) int {
		for x := startX; x < img.Bounds().Max.X; x++ {
			if img.RGBAAt(x, midY) != bg {
				return x
			}
		}
		return -1
	}
	codesPillX := scanPillLeft(int(10+treeOuterW-1), int(codesBtn.Bounds.Y+codesBtn.Bounds.H/2))
	solaxPillX := scanPillLeft(int(10+treeOuterW-1), int(solaxBtn.Bounds.Y+solaxBtn.Bounds.H/2))
	if codesPillX <= 0 || codesPillX != solaxPillX {
		t.Fatalf("rendered pill left edge X misaligned: codes=%d solax=%d", codesPillX, solaxPillX)
	}

	parentBtn, ok := side.tt.AccessByRole(ui.RoleButton, "Audit remote LSP flow")
	if !ok {
		t.Fatal("missing session button for Audit remote LSP flow")
	}
	doneBtn, ok := side.tt.AccessByRole(ui.RoleButton, "Fix path normalization")
	if !ok {
		t.Fatal("missing session button for Fix path normalization")
	}
	if parentBtn.Bounds.X != doneBtn.Bounds.X {
		t.Fatalf("session inner button X misaligned: withChildren=%v noChildren=%v", parentBtn.Bounds.X, doneBtn.Bounds.X)
	}
	parentTitle, ok := side.tt.Find("Audit remote LSP flow")
	if !ok {
		t.Fatal("missing parent session title")
	}
	doneTitle, ok := side.tt.Find("Fix path normalization")
	if !ok {
		t.Fatal("missing plain session title")
	}
	if parentTitle.X != doneTitle.X {
		t.Fatalf("session title X misaligned: withChildren=%v noChildren=%v", parentTitle.X, doneTitle.X)
	}

	sessChev, ok := side.tt.AccessByRole(ui.RoleButton, locales.SessionChildrenCollapse("Audit remote LSP flow"))
	if !ok {
		t.Fatal("missing indoor disclosure button for session with child tasks")
	}
	if sessChev.Bounds.X >= parentBtn.Bounds.X {
		t.Fatalf("expected session chevron left of session button: chev=%+v btn=%+v", sessChev.Bounds, parentBtn.Bounds)
	}
	sessChevCenterX := sessChev.Bounds.X + sessChev.Bounds.W/2
	wantChildTrunkX := float32(10) + treeOuterW + treeInnerW + treeChildX
	if diff := math.Abs(float64(sessChevCenterX - wantChildTrunkX)); diff > 1.0 {
		t.Fatalf("session chevron center X = %.2f, want aligned with level-3 trunk X = %.2f (diff=%.2f)", sessChevCenterX, wantChildTrunkX, diff)
	}

	if outPath := os.Getenv("SOLAX_SIDEBAR_SCREENSHOT"); outPath != "" {
		if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
			t.Fatal(err)
		}
		f, err := os.Create(outPath)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, side.tt.Image()); err != nil {
			t.Fatal(err)
		}
	}

	side.click(t, locales.SessionChildrenCollapse("Audit remote LSP flow"))
	if side.tt.HasText("Verify desktop sidebar layout") {
		t.Fatalf("session collapse chevron did not hide child task: %q", side.tt.Texts())
	}
	if !side.tt.HasText("Audit remote LSP flow") || !side.tt.HasText("Fix path normalization") {
		t.Fatalf("collapsing session child tasks hid sibling sessions: %q", side.tt.Texts())
	}
	if len(openedSessions) != 0 {
		t.Fatalf("clicking session chevron navigated unexpectedly: %q", openedSessions)
	}
	side.click(t, locales.SessionChildrenExpand("Audit remote LSP flow"))
	if !side.tt.HasText("Verify desktop sidebar layout") {
		t.Fatalf("session expand chevron did not restore child task: %q", side.tt.Texts())
	}

	side.click(t, "Audit remote LSP flow")
	side.click(t, "Fix path normalization")
	if want := []string{"tsk_parent", "tsk_done"}; !slices.Equal(openedSessions, want) {
		t.Fatalf("openedSessions = %q, want %q", openedSessions, want)
	}

	side.click(t, locales.ProjectSessionsCollapse("codes"))
	if side.tt.HasText("Audit remote LSP flow") || side.tt.HasText("Verify desktop sidebar layout") {
		t.Fatalf("collapse chevron did not hide sessions: %q", side.tt.Texts())
	}
	if h.rt.Location() != route.Projects {
		t.Fatalf("clicking chevron navigated unexpectedly to %q", h.rt.Location())
	}
	side.click(t, locales.ProjectSessionsExpand("codes"))
	if !side.tt.HasText("Audit remote LSP flow") || !side.tt.HasText("Verify desktop sidebar layout") {
		t.Fatalf("expand chevron did not restore sessions: %q", side.tt.Texts())
	}

	side.click(t, "solax")
	h.tt.Frame()
	if h.rt.Location() != route.Project("prj_solax") {
		t.Fatalf("clicking solax opened %q, want %q", h.rt.Location(), route.Project("prj_solax"))
	}
	side.click(t, "codes")
	h.tt.Frame()
	if h.rt.Location() != route.Project("prj_codes") {
		t.Fatalf("clicking codes opened %q, want %q", h.rt.Location(), route.Project("prj_codes"))
	}

	side.click(t, locales.SessionChildrenCollapse("Audit remote LSP flow"))
	if side.tt.HasText("Verify desktop sidebar layout") {
		t.Fatal("expected child task hidden before Reset")
	}
	h.p.Reset()
	side.tt.Frame()
	if !side.tt.HasText("Verify desktop sidebar layout") {
		t.Fatal("expected Reset to restore default expanded child tasks")
	}

	if len(side.tt.Untracked())+len(side.tt.OwnedWrites())+len(side.tt.StaticEffects()) > 0 {
		t.Fatalf("sidebar effects: untracked=%v owned=%v static=%v", side.tt.Untracked(), side.tt.OwnedWrites(), side.tt.StaticEffects())
	}
}

func TestSidebarMachineCollapseAndPersistence(t *testing.T) {
	t.Cleanup(func() { theme.Set(theme.Default) })
	theme.Set(theme.GitHub)

	now := time.Now()
	snap := remote.Snapshot{
		Machines: []protocol.Machine{
			{ID: "mac_1", Name: "cw1", State: protocol.MachineApproved, Online: true},
			{ID: "mac_2", Name: "cw2", State: protocol.MachineApproved, Online: true},
		},
		Projects: []protocol.Project{
			{ID: "prj_1", Name: "biu-sa", Machine: "cw1", MachineID: "mac_1", Path: "~/biu-sa", Online: true},
			{ID: "prj_2", Name: "biu-sdk", Machine: "cw1", MachineID: "mac_1", Path: "~/biu-sdk", Online: true},
			{ID: "prj_3", Name: "builderFlow", Machine: "cw2", MachineID: "mac_2", Path: "~/builderFlow", Online: true},
			{ID: "prj_4", Name: "project-2", Machine: "cw2", MachineID: "mac_2", Path: "~/project-2", Online: true},
		},
		Tasks: []protocol.Task{
			{
				ID: "tsk_1", ProjectID: "prj_1", RequestedBy: "human",
				TargetKind: protocol.TargetDirect, Runtime: protocol.KindCodex,
				Title: "Audit cw1 repo", State: protocol.TaskRunning, CreatedAt: now.Add(-time.Minute),
			},
			{
				ID: "tsk_2", ProjectID: "prj_3", RequestedBy: "human",
				TargetKind: protocol.TargetDirect, Runtime: protocol.KindCodex,
				Title: "Review cw2 build", State: protocol.TaskDone, CreatedAt: now.Add(-2 * time.Minute),
			},
		},
	}

	store := local.New("", nil)
	store.SetProfile("work", "http://work")
	rem := remote.New(func(fn func()) { fn() })
	rem.Seed(snap)
	confirm := &widget.Confirm{}
	var opened []string
	p := New(rem, confirm, func(loc string) { opened = append(opened, loc) }, store)

	side := &harness{tt: ui.NewTester(func() {
		theme.SyncDark(ui.Current())
		ui.Column().Style(
			s.Width(s.Fill), s.Height(s.Fill), s.Padding(8, 10),
			s.Background(theme.Chrome),
		).Children(func() {
			ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Gap(2)).Children(func() {
				p.Sidebar(func(loc string) bool { return loc == route.Task("tsk_1") })
			})
		})
	}, 290, 440)}
	defer side.tt.Close()
	side.tt.SetDark(true)
	side.tt.Frame()
	side.tt.Advance(200 * time.Millisecond)
	side.tt.Frame()

	cw1Btn, ok := side.tt.AccessByRole(ui.RoleButton, locales.MachineProjectsCollapse("cw1"))
	if !ok || !cw1Btn.Expanded {
		t.Fatalf("cw1 machine toggle = (%+v, %v), want expanded", cw1Btn, ok)
	}
	if cw1Btn.Bounds.W < 220 {
		t.Fatalf("cw1 machine header width = %.1f, want full sidebar width minus add button", cw1Btn.Bounds.W)
	}
	cw1Add, ok := side.tt.AccessByRole(ui.RoleButton, locales.ProjectAddOn("cw1"))
	if !ok {
		t.Fatal("missing per-machine add project button for cw1")
	}
	if cw1Add.Bounds.X < cw1Btn.Bounds.X+cw1Btn.Bounds.W {
		t.Fatalf("cw1 add button %+v should sit to the right of machine header %+v", cw1Add.Bounds, cw1Btn.Bounds)
	}
	cw2Btn, ok := side.tt.AccessByRole(ui.RoleButton, locales.MachineProjectsCollapse("cw2"))
	if !ok || !cw2Btn.Expanded {
		t.Fatalf("cw2 machine toggle = (%+v, %v), want expanded", cw2Btn, ok)
	}
	for _, want := range []string{"biu-sa", "biu-sdk", "Audit cw1 repo", "builderFlow", "project-2", "Review cw2 build"} {
		if !side.tt.HasText(want) {
			t.Fatalf("missing %q before collapse: %q", want, side.tt.Texts())
		}
	}

	side.click(t, locales.ProjectSessionsCollapse("biu-sa"))
	if side.tt.HasText("Audit cw1 repo") {
		t.Fatal("expected biu-sa sessions hidden before collapsing machine")
	}

	side.click(t, "cw1")
	if len(opened) != 0 {
		t.Fatalf("collapsing machine navigated unexpectedly: %q", opened)
	}
	for _, hidden := range []string{"biu-sa", "biu-sdk", "Audit cw1 repo"} {
		if side.tt.HasText(hidden) {
			t.Fatalf("collapsing cw1 did not hide %q: %q", hidden, side.tt.Texts())
		}
	}
	for _, visible := range []string{"cw1", "cw2", "builderFlow", "project-2", "Review cw2 build"} {
		if !side.tt.HasText(visible) {
			t.Fatalf("collapsing cw1 hid %q: %q", visible, side.tt.Texts())
		}
	}
	if a, ok := side.tt.AccessByRole(ui.RoleButton, locales.MachineProjectsExpand("cw1")); !ok || a.Expanded {
		t.Fatalf("collapsed cw1 toggle = (%+v, %v), want Expanded=false", a, ok)
	}

	if outPath := os.Getenv("SOLAX_SIDEBAR_COLLAPSE_SCREENSHOT"); outPath != "" {
		if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
			t.Fatal(err)
		}
		f, err := os.Create(outPath)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, side.tt.Image()); err != nil {
			t.Fatal(err)
		}
	}

	side.click(t, locales.MachineProjectsExpand("cw1"))
	if !side.tt.HasText("biu-sa") || !side.tt.HasText("biu-sdk") {
		t.Fatalf("expanding cw1 did not restore projects: %q", side.tt.Texts())
	}
	if side.tt.HasText("Audit cw1 repo") {
		t.Fatal("re-expanding cw1 should preserve biu-sa collapsed session state")
	}

	side.click(t, locales.MachineProjectsCollapse("cw2"))
	if side.tt.HasText("builderFlow") {
		t.Fatal("expected cw2 projects hidden after collapse")
	}
	reloaded := New(rem, confirm, func(string) {}, store)
	if !reloaded.collapsedMachines.PeekHas("mac_2") || reloaded.collapsedMachines.PeekHas("mac_1") {
		t.Fatalf("reloaded collapsedMachines = %v, want [mac_2]", reloaded.collapsedMachines.PeekKeys())
	}

	store.SetProfile("other", "http://other")
	p.Reset()
	side.tt.Frame()
	if !side.tt.HasText("builderFlow") || !side.tt.HasText("biu-sa") {
		t.Fatalf("switching to fresh profile did not reset machine collapse: %q", side.tt.Texts())
	}
	store.SetProfile("work", "http://work")
	p.Reset()
	side.tt.Frame()
	if side.tt.HasText("builderFlow") || !side.tt.HasText("biu-sa") {
		t.Fatalf("switching back to work profile did not restore collapsed cw2: %q", side.tt.Texts())
	}

	if len(side.tt.Untracked())+len(side.tt.OwnedWrites())+len(side.tt.StaticEffects()) > 0 {
		t.Fatalf("sidebar effects: untracked=%v owned=%v static=%v", side.tt.Untracked(), side.tt.OwnedWrites(), side.tt.StaticEffects())
	}
}

func TestSidebarDirectMachineAddProjectAndEmptyMachine(t *testing.T) {
	t.Cleanup(func() { theme.Set(theme.Default) })
	theme.Set(theme.GitHub)

	snap := remote.Snapshot{
		Machines: []protocol.Machine{
			{ID: "mac_1", Name: "cw1", State: protocol.MachineApproved, Online: true},
			{ID: "mac_2", Name: "cw2", State: protocol.MachineApproved, Online: false},
			{ID: "mac_3", Name: "pending-box", State: protocol.MachinePending, Online: false},
		},
		Projects: []protocol.Project{
			{ID: "prj_1", Name: "biu-sa", Machine: "cw1", MachineID: "mac_1", Path: "~/biu-sa", Online: true},
			{ID: "prj_legacy", Name: "old-app", Machine: "pending-box", MachineID: "mac_3", Path: "~/old-app"},
		},
	}

	rem := remote.New(func(fn func()) { fn() })
	rem.Seed(snap)
	confirm := &widget.Confirm{}
	var opened []string
	p := New(rem, confirm, func(loc string) { opened = append(opened, loc) }, nil)

	side := &harness{tt: ui.NewTester(func() {
		theme.SyncDark(ui.Current())
		ui.Column().Style(
			s.Width(s.Fill), s.Height(s.Fill), s.Padding(8, 10),
			s.Background(theme.Chrome),
		).Children(func() {
			ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Gap(2)).Children(func() {
				p.Sidebar(func(string) bool { return false })
			})
		})
		p.OverlayView()
	}, 290, 560)}
	defer side.tt.Close()
	side.tt.SetDark(true)
	side.tt.Frame()

	if !side.tt.HasText("cw2") || !side.tt.HasText(locales.MachineNoProjects()) {
		t.Fatalf("empty approved machine missing from sidebar: %q", side.tt.Texts())
	}
	if _, ok := side.tt.AccessByRole(ui.RoleButton, locales.ProjectAddOn("pending-box")); ok {
		t.Fatal("pending machine should not expose a direct add project button")
	}

	cw1Add, ok := side.tt.AccessByRole(ui.RoleButton, locales.ProjectAddOn("cw1"))
	if !ok {
		t.Fatal("missing cw1 add project button")
	}
	projPlus, ok := side.tt.AccessByRole(ui.RoleButton, locales.ProjectSessionHere("biu-sa"))
	if !ok {
		t.Fatal("missing biu-sa new session button")
	}
	if cw1Add.Bounds.X != projPlus.Bounds.X || cw1Add.Bounds.W != projPlus.Bounds.W {
		t.Fatalf("machine add button %+v misaligned with project plus button %+v", cw1Add.Bounds, projPlus.Bounds)
	}

	side.click(t, locales.ProjectAddOn("cw2"))
	if !p.AddDialogOpen() || p.addDialog.browser.machine.Peek() != "mac_2" {
		t.Fatalf("add dialog open=%v machine=%q, want open on mac_2", p.AddDialogOpen(), p.addDialog.browser.machine.Peek())
	}
	if p.collapsedMachines.PeekHas("mac_2") {
		t.Fatal("clicking add project on cw2 collapsed the machine group")
	}
	if len(opened) != 0 {
		t.Fatalf("clicking add project navigated unexpectedly: %q", opened)
	}
	side.click(t, locales.Cancel())
	if p.AddDialogOpen() {
		t.Fatal("Cancel did not close Add Project dialog")
	}

	if len(side.tt.Untracked())+len(side.tt.OwnedWrites())+len(side.tt.StaticEffects()) > 0 {
		t.Fatalf("sidebar effects: untracked=%v owned=%v static=%v", side.tt.Untracked(), side.tt.OwnedWrites(), side.tt.StaticEffects())
	}
}
