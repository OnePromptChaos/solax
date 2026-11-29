package main

import (
	"github.com/egoist/mygo"

	"github.com/austiecodes/solax/apps/desktop/internal/actions"
)

func (d *desktop) run(id string) {
	switch id {
	case "palette.open":
		d.openPalette()
	case "settings.open":
		d.goTo(pageSettings)
	case "sidebar.toggle":
		d.prefs.SidebarHidden = !d.prefs.SidebarHidden
		d.savePrefs()
	case "theme.toggle":
		d.toggleDark()
	case "data.reload":
		d.reloadAll()
	case "nav.tasks":
		d.taskSel = ""
		d.goTo(pageTasks)
	case "nav.workflows":
		d.wf.sel = ""
		d.goTo(pageWorkflows)
	default:
		for _, p := range navPages {
			if p.action == id {
				d.goTo(p.id)
			}
		}
	}
	if d.win != nil {
		d.win.Invalidate()
	}
}

func (d *desktop) goTo(page string) {
	d.page, d.status = page, ""
	if page == pageTasks && d.taskSel != "" {
		d.loadEvents(d.taskSel)
	}
	if page == pageWorkflows {
		d.reloadWorkflows()
	}
}

func (d *desktop) toggleDark() {
	d.prefs.Appearance = "dark"
	if mygo.Theme.IsDark() {
		d.prefs.Appearance = "light"
	}
	applyAppearance(d.prefs.Appearance)
	d.savePrefs()
}

func applyAppearance(a string) {
	switch a {
	case "light":
		mygo.Theme.SetSource(mygo.ThemeLight)
	case "dark":
		mygo.Theme.SetSource(mygo.ThemeDark)
	default:
		mygo.Theme.SetSource(mygo.ThemeSystem)
	}
}

func title(id string) string {
	if t, ok := actionTitles[id]; ok {
		return t()
	}
	a, _ := actions.Find(id)
	return a.Title
}

func keys(id string) string {
	a, _ := actions.Find(id)
	return actions.Glyphs(a.Keys)
}

func tip(label, id string) string {
	if k := keys(id); k != "" {
		return label + " (" + k + ")"
	}
	return label
}

func (d *desktop) item(a actions.Action) *mygo.MenuItem {
	id := a.ID
	return &mygo.MenuItem{
		Label: title(a.ID), Accelerator: a.Keys,
		Click: func(*mygo.MenuItem, *mygo.Window) { d.update(func() { d.run(id) }) },
	}
}

func (d *desktop) items(menu string) []*mygo.MenuItem {
	var out []*mygo.MenuItem
	for _, a := range actions.InMenu(menu) {
		out = append(out, d.item(a))
	}
	return out
}

func (d *desktop) menu() *mygo.Menu {
	app := append([]*mygo.MenuItem{{Role: mygo.RoleAbout}, mygo.Separator()}, d.items(actions.MenuApp)...)
	app = append(app, mygo.Separator(),
		&mygo.MenuItem{Role: mygo.RoleHide}, &mygo.MenuItem{Role: mygo.RoleHideOthers}, &mygo.MenuItem{Role: mygo.RoleUnhide},
		mygo.Separator(), &mygo.MenuItem{Role: mygo.RoleQuit})
	view := append(d.items(actions.MenuView), mygo.Separator(), &mygo.MenuItem{Role: mygo.RoleToggleFullScreen})
	return mygo.NewMenu([]*mygo.MenuItem{
		{Role: mygo.RoleAppMenu, Submenu: app},
		{Role: mygo.RoleEditMenu},
		{Label: menuTitle(actions.MenuGo), Submenu: d.items(actions.MenuGo)},
		{Label: menuTitle(actions.MenuView), Submenu: view},
		{Role: mygo.RoleWindowMenu},
	})
}
