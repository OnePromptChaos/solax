package home

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/protocol"
)

func openHome(t *testing.T, snap *remote.Snapshot) (*ui.Tester, *int, *int, *[]string) {
	t.Helper()
	rem := remote.New(func(fn func()) { fn() })
	if snap != nil {
		rem.Seed(*snap)
	}
	newSessions, addProjects := 0, 0
	var opened []string
	p := New(rem, Actions{
		NewSession: func() { newSessions++ },
		AddProject: func() { addProjects++ },
		Open:       func(loc string) { opened = append(opened, loc) },
	})
	rt := ui.NewRouter(route.Home)
	rt.Transition = ui.PageNone
	tt := ui.NewTester(func() {
		rt.View(func(r *ui.Route) { p.View(r) })
	}, 960, 720)
	return tt, &newSessions, &addProjects, &opened
}

func TestHomeReadyAndPendingMachine(t *testing.T) {
	snap := remote.Snapshot{
		Machines: []protocol.Machine{
			{ID: "mac_1", Name: "mbp", State: protocol.MachineApproved, Online: true},
			{ID: "mac_2", Name: "build-box", State: protocol.MachinePending},
		},
		Projects: []protocol.Project{
			{ID: "prj_1", Name: "solax", MachineID: "mac_1", Online: true},
		},
	}
	tt, newSessions, addProjects, opened := openHome(t, &snap)
	for _, want := range []string{locales.HomeTitle(), locales.ProjectNewSession(), locales.ProjectAdd(), locales.HomePendingMachines(1), locales.HomeReviewInSettings()} {
		if !tt.HasText(want) {
			t.Fatalf("home missing %q: %q", want, tt.Texts())
		}
	}
	if err := tt.Click(locales.ProjectNewSession()); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click(locales.ProjectAdd()); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click(locales.HomeReviewInSettings()); err != nil {
		t.Fatal(err)
	}
	if *newSessions != 1 || *addProjects != 1 || !slices.Equal(*opened, []string{route.SettingsSection(route.SettingsMachines)}) {
		t.Fatalf("actions: new=%d add=%d opened=%q", *newSessions, *addProjects, *opened)
	}
}

func TestHomeEmptyAndOffline(t *testing.T) {
	tt, _, _, opened := openHome(t, nil)
	if !tt.HasText(locales.HomeOfflineTitle()) || !tt.HasText(locales.OpenSettings()) {
		t.Fatalf("offline home missing text: %q", tt.Texts())
	}
	if err := tt.Click(locales.OpenSettings()); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(*opened, []string{route.SettingsSection(route.SettingsServer)}) {
		t.Fatalf("offline settings link opened %q", *opened)
	}

	empty := remote.Snapshot{}
	tt2, _, addProjects, _ := openHome(t, &empty)
	if !tt2.HasText(locales.HomeEmptyTitle()) || !tt2.HasText(locales.ProjectAdd()) {
		t.Fatalf("empty home missing text: %q", tt2.Texts())
	}
	if err := tt2.Click(locales.ProjectAdd()); err != nil {
		t.Fatal(err)
	}
	if *addProjects != 1 {
		t.Fatalf("addProjects = %d, want 1", *addProjects)
	}
}
