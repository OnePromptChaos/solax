package main

import (
	"github.com/egoist/mygo"

	"github.com/austiecodes/solax/apps/desktop/internal/actions"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/text"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
)

func (d *desktop) run(id string) {
	switch id {
	case "palette.open":
		d.openPalette()
	case "settings.open":
		d.goTo(pageSettings)
	case "sidebar.toggle":
		d.look.SidebarHidden = !d.look.SidebarHidden
		d.savePrefs()
	case "theme.toggle":
		d.toggleDark()
	case "data.reload":
		d.rem.Reload()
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
	d.savePrefs()
	if page == pageWorkflows {
		d.rem.ReloadWorkflows()
	}
}

func (d *desktop) toggleDark() {
	d.look.Appearance = "dark"
	if mygo.Theme.IsDark() {
		d.look.Appearance = "light"
	}
	theme.SetAppearance(d.look.Appearance)
	d.savePrefs()
}

func (d *desktop) item(a actions.Action) *mygo.MenuItem {
	id := a.ID
	return &mygo.MenuItem{
		Label: text.ActionTitle(a.ID), Accelerator: a.Keys,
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
		{Label: text.MenuTitle(actions.MenuGo), Submenu: d.items(actions.MenuGo)},
		{Label: text.MenuTitle(actions.MenuView), Submenu: view},
		{Role: mygo.RoleWindowMenu},
	})
}
