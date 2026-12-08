package shell

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/actions"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/text"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
)

func (s *Shell) Start(ready func()) {
	theme.SetAppearance(s.look.Appearance)
	mygo.App.SetMenu(s.menu())
	mygo.App.OnSecondInstance(func([]string, string) { s.show() })
	mygo.App.OnDidBecomeActive(mygo.ClearNotifications)
	mygo.App.OnLocaleChanged(func(string) { mygo.App.SetMenu(s.menu()) })
	mygo.App.WhenReady(func() {
		s.lang = mygo.App.ChosenLocale()
		s.langSig.Set(s.lang)
		s.sendNote, s.setBadge, s.badge = s.systemNote, mygo.App.SetBadgeCount, -1
		s.win = mygo.NewWindow(framed(mygo.WindowOptions{
			Title: "Solax", Width: 1360, Height: 860, MinWidth: 960, MinHeight: 520,
			StateKey: "main", Vibrancy: mygo.VibrancySidebar, Content: ui.View(s.View),
		}))
		s.win.OnFocus(func() { s.Update(func() { s.setFocused(true) }) })
		s.win.OnBlur(func() { s.Update(func() { s.setFocused(false) }) })
		ready()
	})
}

func framed(o mygo.WindowOptions) mygo.WindowOptions {
	o.TitleBarStyle = mygo.TitleBarHiddenInset
	o.TitleBarHeight = widget.HeaderH
	o.TrafficLightPosition = &mygo.Point{X: 18, Y: widget.HeaderH/2 - 7}
	return o
}

func (s *Shell) show() {
	if s.win != nil {
		s.win.Show()
		s.win.Focus()
	}
}

func (s *Shell) menu() *mygo.Menu {
	app := append([]*mygo.MenuItem{{Role: mygo.RoleAbout}, mygo.Separator()}, s.items(actions.MenuApp)...)
	app = append(app, mygo.Separator(),
		&mygo.MenuItem{Role: mygo.RoleHide}, &mygo.MenuItem{Role: mygo.RoleHideOthers}, &mygo.MenuItem{Role: mygo.RoleUnhide},
		mygo.Separator(), &mygo.MenuItem{Role: mygo.RoleQuit})
	view := append(s.items(actions.MenuView), mygo.Separator(), &mygo.MenuItem{Role: mygo.RoleToggleFullScreen})
	return mygo.NewMenu([]*mygo.MenuItem{
		{Role: mygo.RoleAppMenu, Submenu: app},
		{Role: mygo.RoleEditMenu},
		{Label: text.MenuTitle(actions.MenuGo), Submenu: s.items(actions.MenuGo)},
		{Label: text.MenuTitle(actions.MenuView), Submenu: view},
		{Role: mygo.RoleWindowMenu},
	})
}

func (s *Shell) items(menu string) []*mygo.MenuItem {
	var out []*mygo.MenuItem
	for _, a := range actions.InMenu(menu) {
		if a.NewGroup && len(out) > 0 {
			out = append(out, mygo.Separator())
		}
		id := a.ID
		out = append(out, &mygo.MenuItem{
			Label: text.ActionTitle(id), Accelerator: a.Keys,
			Click: func(*mygo.MenuItem, *mygo.Window) { s.Update(func() { s.Run(id) }) },
		})
	}
	return out
}
