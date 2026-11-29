package main

import (
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/locales"
)

const (
	gutter     = 20
	pageW      = 760
	wideW      = 1040
	sectionPad = 16
	fieldW     = 260
	itemH      = 44
)

type pageSpec struct {
	icon    *ui.SVG
	title   string
	sub     string
	actions func()
	wide    bool
}

func (d *desktop) showPage(c *ui.Context, p pageSpec, body func()) {
	d.header(c, p)
	ui.Scroll(c.Key("page")).Grow(1).MinHeight(0).Children(func() {
		ui.Row(c).Justify(ui.Center).Padding(8, gutter, 32, gutter).Children(func() {
			w := float32(pageW)
			if p.wide {
				w = wideW
			}
			ui.Column(c).Grow(1).MinWidth(0).MaxWidth(w).Gap(28).Children(body)
		})
	})
}

func (d *desktop) header(c *ui.Context, p pageSpec) {
	pal := paletteFor(c)
	bar := c.TitleBar()
	ui.Row(c.Key("header")).Height(headerH).Shrink(0).Gap(8).AlignItems(ui.Center).Padding(0, 12, 0, gutter).
		DragWindow().Children(func() {
		if d.shown < 0.5 {
			if bar.Left > 0 {
				ui.Box(c).Width(max(bar.Left-gutter, 0)).Shrink(0)
			}
			iconButton(c, "show-sidebar", sidebarIcon, tip(locales.ShowSidebar(), "sidebar.toggle"), pal, func() { d.run("sidebar.toggle") })
		}
		if p.icon != nil {
			ui.Icon(c, p.icon).Size(14, 14).TextColor(pal.textMuted).Shrink(0)
		}
		ui.Text(c, p.title).FontSize(13).FontWeight(600).TextColor(pal.text).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
		ui.Text(c, p.sub).FontSize(13).TextColor(pal.textFaint).SingleLine().Ellipsis("…").Grow(1).Shrink(2).MinWidth(0)
		if p.actions != nil {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(p.actions)
		}
	})
}

type sectionSpec struct {
	title   string
	count   string
	desc    string
	lead    func()
	actions func()
	footer  func()
	rows    rowKind
}

type rowKind int

const (
	settingRows rowKind = iota
	listRows
)

func section(c *ui.Context, key string, s sectionSpec, body func()) {
	pal := paletteFor(c)
	ui.Column(c.Key(key)).Gap(10).Children(func() {
		if s.title != "" || s.actions != nil || s.desc != "" {
			ui.Column(c).Gap(2).Padding(0, 2).Children(func() {
				if s.title != "" || s.actions != nil {
					ui.Row(c).Gap(8).AlignItems(ui.Center).MinHeight(28).Children(func() {
						if s.lead != nil {
							s.lead()
						}
						ui.Text(c, s.title).FontSize(14).FontWeight(600).TextColor(pal.text).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
						if s.count != "" {
							ui.Text(c, s.count).FontSize(13).TextColor(pal.textFaint).FontFeatures("tnum").SingleLine().Shrink(0)
						}
						ui.Spacer(c)
						if s.actions != nil {
							ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(s.actions)
						}
					})
				}
				if s.desc != "" {
					ui.Text(c, s.desc).FontSize(12.5).LineHeight(1.45).TextColor(pal.textMuted)
				}
			})
		}
		ui.Column(c).Radius(12).Border(1, pal.divider).Background(pal.panel).Clip().Dividers(1, pal.divider).Children(body)
		if s.footer != nil {
			ui.Row(c).Gap(8).Justify(ui.End).AlignItems(ui.Center).Children(s.footer)
		}
	})
}

func row(c *ui.Context, key, label, help string, control func()) {
	pal := paletteFor(c)
	ui.Row(c.Key(key)).Gap(20).AlignItems(ui.Center).MinHeight(52).Padding(10, sectionPad).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, label).FontSize(13).TextColor(pal.text)
			if help != "" {
				ui.Text(c, help).FontSize(12).LineHeight(1.4).TextColor(pal.textMuted)
			}
		})
		if control != nil {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Shrink(0).Children(control)
		}
	})
}

func stackRow(c *ui.Context, key, label, help string, control func()) {
	pal := paletteFor(c)
	ui.Column(c.Key(key)).Gap(8).Padding(12, sectionPad).Children(func() {
		ui.Column(c).Gap(2).Children(func() {
			ui.Text(c, label).FontSize(13).TextColor(pal.text)
			if help != "" {
				ui.Text(c, help).FontSize(12).LineHeight(1.4).TextColor(pal.textMuted)
			}
		})
		control()
	})
}

func valueText(c *ui.Context, text string, mono bool) ui.Element {
	pal := paletteFor(c)
	t := ui.Text(c, text).FontSize(13).TextColor(pal.textMuted).SingleLine().Ellipsis("…").MaxWidth(380).Selectable()
	if mono {
		t.Font("monospace").FontSize(12)
	}
	return t
}

func listItem(c *ui.Context, key string, selected bool, label string, fn func()) ui.Element {
	pal := paletteFor(c)
	r := ui.ButtonBase(c.Key(key)).MinHeight(itemH).Padding(0, sectionPad).Gap(10).AlignItems(ui.Center).Label(label)
	bg := ui.Transparent
	switch {
	case selected:
		bg = pal.rowSelected
	case r.Hovered():
		bg = pal.rowHover
	}
	r.Background(r.AnimateColor("bg", bg, ui.Animation{Duration: 110 * time.Millisecond}))
	r.Children(fn)
	return r
}

func note(c *ui.Context, text string) {
	pal := paletteFor(c)
	ui.Text(c, text).FontSize(13).LineHeight(1.45).TextColor(pal.textMuted).Padding(14, sectionPad)
}

type mark int

const (
	markQuiet mark = iota
	markAccent
	markGood
	markWarn
	markBad
)

func (m mark) color(pal *palette) ui.Color {
	switch m {
	case markAccent:
		return pal.accent
	case markGood:
		return pal.success
	case markWarn:
		return pal.attention
	case markBad:
		return pal.danger
	}
	return pal.textMuted
}

func chip(c *ui.Context, text string, m mark) ui.Element {
	pal := paletteFor(c)
	col := m.color(pal)
	bg := col.Alpha(0.14)
	if m == markQuiet {
		bg = pal.chip
	}
	return ui.Text(c, text).FontSize(11.5).FontWeight(500).TextColor(col).SingleLine().Shrink(0).
		Padding(2, 7).Radius(6).Background(bg)
}

func dot(c *ui.Context, m mark) ui.Element {
	pal := paletteFor(c)
	col := m.color(pal)
	if m == markQuiet {
		col = pal.textFaint
	}
	return ui.Box(c).Size(8, 8).Radius(4).Shrink(0).Background(col)
}

func avatar(c *ui.Context, svg *ui.SVG, m mark) {
	pal := paletteFor(c)
	col := m.color(pal)
	ui.Box(c).Size(24, 24).Radius(7).Center().Shrink(0).Background(col.Alpha(0.14)).TextColor(col).Children(func() {
		ui.Icon(c, svg).Size(13, 13)
	})
}

func onOff(online bool) (mark, string) {
	if online {
		return markGood, locales.Online()
	}
	return markQuiet, locales.Offline()
}
