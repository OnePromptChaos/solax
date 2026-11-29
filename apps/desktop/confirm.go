package main

import (
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/locales"
)

type confirmation struct {
	open    bool
	title   string
	detail  string
	action  string
	keep    string
	destroy bool
	run     func()
}

func (d *desktop) ask(title, detail, action string, destroy bool, run func()) *confirmation {
	d.confirm = &confirmation{open: true, title: title, detail: detail, action: action, destroy: destroy, run: run}
	return d.confirm
}

func (d *desktop) confirmView(c *ui.Context, pal *palette) {
	cf := d.confirm
	if cf == nil {
		return
	}
	run := false
	ui.DialogBase(c.Key("confirm"), &cf.open, func(backdrop, panel ui.Element) {
		backdrop.Background(pal.overlay)
		floating(panel.Width(400).Padding(20).Gap(6).Radius(16).Background(pal.popover), pal).Label(cf.title)
		ui.Text(c, cf.title).FontSize(14).FontWeight(600).TextColor(pal.text)
		ui.Text(c, cf.detail).FontSize(13).TextColor(pal.textMuted).LineHeight(1.45)
		ui.Row(c).Gap(8).Justify(ui.End).Margin(16, 0, 0, 0).Children(func() {
			keep := cf.keep
			if keep == "" {
				keep = locales.Cancel()
			}
			if button(c, "cancel", keep, plainButton, false) {
				cf.open = false
			}
			kind := primaryButton
			if cf.destroy {
				kind = dangerButton
			}
			if buttonBase(c, "ok", cf.action, kind, false).AutoFocus().Clicked() || c.Shortcut(0, ui.KeyEnter) {
				run = true
			}
		})
	})
	if run {
		cf.open = false
		cf.run()
	}
	if !cf.open {
		d.confirm = nil
	}
}
