package projects

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/protocol"
)

func historySample() remote.Snapshot {
	snap := sessionSample()
	snap.Tasks = nil
	now := time.Now()
	for i := range historyBatch + 1 {
		snap.Tasks = append(snap.Tasks, protocol.Task{
			ID: fmt.Sprintf("tsk_%d", i), ProjectID: "prj_1", RequestedBy: "human", TargetKind: protocol.TargetBot, Bot: "Coder",
			Title: fmt.Sprintf("Session %d", i), State: protocol.TaskDone, CreatedAt: now.Add(-time.Duration(i) * time.Hour),
		})
	}
	snap.Tasks = append(snap.Tasks,
		protocol.Task{ID: "child", ProjectID: "prj_1", RequestedBy: "delegate", ParentSessionID: "task/tsk_0", Title: "Report on tests", TargetKind: protocol.TargetBot, Bot: "Reviewer", State: protocol.TaskRunning, CreatedAt: now},
		protocol.Task{ID: "archive", ProjectID: "prj_1", RequestedBy: "super", ChatID: "old", Title: "Archived work", State: protocol.TaskDone, CreatedAt: now},
	)
	return snap
}

func TestSidebarSessions(t *testing.T) {
	h := open(t, historySample(), route.Projects)
	var selected []string
	h.p.SetOpenSession(func(id string) { selected = append(selected, id) })
	side := &harness{tt: ui.NewTester(func() {
		ui.ScrollView().Children(func() { h.p.Sidebar(func(loc string) bool { return loc == route.Task("tsk_0") }) })
	}, 260, 900)}
	for _, want := range []string{"solax", "Session 0", "Report on tests", "Coder", locales.ShowMore(sidebarBatch)} {
		if !side.tt.HasText(want) {
			t.Errorf("missing %q in sidebar: %q", want, side.tt.Texts())
		}
	}
	for _, hidden := range []string{"Archived work", "Session 4"} {
		if side.tt.HasText(hidden) {
			t.Errorf("unexpected %q in sidebar: %q", hidden, side.tt.Texts())
		}
	}
	side.click(t, "Report on tests")
	if !slices.Equal(selected, []string{"child"}) || len(h.opened) != 0 {
		t.Fatalf("child selection %q, panel %q", selected, h.opened)
	}
	selected = nil
	side.click(t, locales.ProjectSessionsCollapse("solax"))
	if side.tt.HasText("Session 0") || side.tt.HasText("Report on tests") {
		t.Fatal("collapsed project still shows sessions")
	}
	side.click(t, locales.ProjectSessionsExpand("solax"))
	side.click(t, locales.ShowMore(sidebarBatch))
	if !side.tt.HasText("Session 7") || side.tt.HasText("Session 8") {
		t.Fatalf("wrong second batch %q", side.tt.Texts())
	}
	side.click(t, locales.ShowMore(1))
	side.click(t, "Session 8")
	if !slices.Equal(selected, []string{"tsk_8"}) || len(h.opened) != 0 {
		t.Fatalf("selection %q, panel %q", selected, h.opened)
	}
	side.click(t, locales.ShowLess())
	if side.tt.HasText("Session 4") {
		t.Fatal("Show less did not reset the sidebar limit")
	}
	side.click(t, locales.ProjectSessionHere("solax"))
	h.tt.Frame()
	if h.rt.Location() != route.NewSessionIn("prj_1") || !h.tt.HasText(locales.ProjectSessionPrompt()) {
		t.Fatalf("sidebar launch opened %q with %q", h.rt.Location(), h.tt.Texts())
	}
	side.click(t, "app")
	h.tt.Frame()
	if h.rt.Location() != route.Project("prj_2") {
		t.Fatalf("project name opened %q", h.rt.Location())
	}
	if len(side.tt.Untracked())+len(side.tt.OwnedWrites())+len(side.tt.StaticEffects()) > 0 {
		t.Fatalf("sidebar effects: %v, %v, %v", side.tt.Untracked(), side.tt.OwnedWrites(), side.tt.StaticEffects())
	}
}

func TestProjectSessionHistory(t *testing.T) {
	h := open(t, historySample(), route.Project("prj_1"))
	var selected []string
	h.p.SetOpenSession(func(id string) { selected = append(selected, id) })
	if h.tt.HasText("Session 8") || h.tt.HasText("Archived work") || !h.tt.HasText(locales.SessionCount(9)) || !h.tt.HasText(locales.ProjectDelegatedTasks()) {
		t.Fatalf("wrong project history %q", h.tt.Texts())
	}
	h.click(t, locales.ShowMore(1))
	h.click(t, "Session 8")
	h.click(t, "Report on tests")
	if !slices.Equal(selected, []string{"tsk_8"}) || !slices.Equal(h.opened, []string{route.Task("child")}) {
		t.Fatalf("opened tabs %q, panel %q", selected, h.opened)
	}
	h.click(t, locales.ProjectFiles())
	if want := route.FilesAt("mac_1", "~/codes/solax"); h.rt.Location() != want {
		t.Fatalf("clicking Files opened %q, want %q", h.rt.Location(), want)
	}
}

func TestNewSessionTarget(t *testing.T) {
	h := open(t, sessionSample(), route.Project("prj_1"))
	for _, id := range []string{"prj_1", "prj_2", ""} {
		h.p.NewSession(id)
		h.tt.Frame()
		if h.rt.Location() != route.NewSessionIn(id) || !h.tt.HasText(locales.ProjectSessionPrompt()) {
			t.Fatalf("request for %q opened %q: %q", id, h.rt.Location(), h.tt.Texts())
		}
	}
	hEmpty := open(t, remote.Snapshot{}, route.Projects)
	hEmpty.p.NewSession("")
	hEmpty.tt.Frame()
	if !hEmpty.p.AddDialogOpen() || hEmpty.rt.Location() != route.Projects {
		t.Fatalf("empty workspace NewSession: dialog=%v loc=%q, want dialog open at %q", hEmpty.p.AddDialogOpen(), hEmpty.rt.Location(), route.Projects)
	}
}
