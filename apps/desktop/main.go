package main

import (
	"log"
	"path/filepath"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/local"
	"github.com/austiecodes/solax/apps/desktop/internal/data/profile"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
)

const keychainService = "dev.austiecodes.solax"

func main() {
	if !mygo.App.RequestSingleInstanceLock() {
		return
	}
	path, err := profile.DefaultPath()
	if err != nil {
		log.Fatal(err)
	}
	profiles, err := profile.Open(path, profile.Keychain{Service: keychainService})
	if err != nil {
		log.Fatal(err)
	}
	d := newDesktop(profiles, local.New(filepath.Join(filepath.Dir(path), "app.json"), mygo.RunOnMain))
	d.readLocal = profile.ReadLocal
	d.notes = systemNotifier{d}
	theme.SetAppearance(d.look.Appearance)
	mygo.App.SetMenu(d.menu())
	mygo.App.OnSecondInstance(func([]string, string) { d.showWindow() })
	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) { d.quit() })
	mygo.App.OnDidBecomeActive(mygo.ClearNotifications)
	mygo.App.OnLocaleChanged(func(string) { d.localeChanged() })
	mygo.App.WhenReady(func() {
		d.lang = mygo.App.ChosenLocale()
		d.win = mygo.NewWindow(framed(mygo.WindowOptions{
			Title: "Solax", Width: 1240, Height: 820, MinWidth: 720, MinHeight: 480,
			StateKey: "main", Vibrancy: mygo.VibrancySidebar, Content: ui.View(d.view),
		}))
		d.win.OnFocus(func() { d.update(func() { d.setFocused(true) }) })
		d.win.OnBlur(func() { d.update(func() { d.setFocused(false) }) })
		go d.connect()
	})
	defer d.rem.Disconnect()
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

func framed(o mygo.WindowOptions) mygo.WindowOptions {
	o.TitleBarStyle = mygo.TitleBarHiddenInset
	o.TitleBarHeight = widget.HeaderH
	o.TrafficLightPosition = &mygo.Point{X: 18, Y: widget.HeaderH/2 - 7}
	return o
}

func (d *desktop) showWindow() {
	if d.win != nil {
		d.win.Show()
		d.win.Focus()
	}
}

func (d *desktop) setFocused(f bool) {
	d.focused = f
	if f && d.page == pageTasks && d.inb.MarkRead(d.taskSel) {
		d.updateBadge()
	}
}

func (d *desktop) quit() {
	d.markSeen()
	d.savePrefs()
	if err := d.store.Flush(); err != nil {
		log.Printf("solax: save app.json: %v", err)
	}
}
