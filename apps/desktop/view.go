package main

import (
	"math"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/locales"
)

var sidebarMotion = ui.Animation{Duration: 260 * time.Millisecond, Ease: ui.CubicBezier(0.25, 1, 0.5, 1)}

func (d *desktop) view(c *ui.Context) {
	theme.Set(d.look.Theme)
	pal := theme.For(c)
	c.SetTheme(theme.UI(c, pal))
	bar := c.TitleBar()

	row := ui.Row(c).Fill().AlignItems(ui.Stretch)
	theme.Backdrop(c, row)
	progress := min(max(row.AnimateTo("sidebar", b2f(!d.look.SidebarHidden), sidebarMotion), 0), 1)
	width := d.look.SidebarWidth
	sideW := round(width * progress)
	shown := sideW / width
	widget.SetChrome(widget.Chrome{SidebarShown: shown, ToggleSidebar: func() { d.run("sidebar.toggle") }})
	row.Children(func() {
		ui.Row(c.Key("sidebar")).Width(sideW).Shrink(0).AlignItems(ui.Stretch).ClipX().Children(func() {
			if sideW == 0 {
				return
			}
			ui.Column(c).Width(width).Shrink(0).Margin(0, 0, 0, sideW-width).Opacity(0.4 + 0.6*shown).
				Children(func() { d.sidebar(c, pal, bar) })
		})
		ui.Column(c.Key("main")).Grow(1).MinWidth(0).Children(func() {
			if shown > 0.01 {
				d.resizeHandle(c)
			}
			page := ui.Column(c.Key("pane")).Grow(1).MinHeight(0).Background(pal.Card).Clip()
			if sideW > 0 {
				page.BorderWidth(0, 0, 0, 1).BorderColor(pal.Divider)
			}
			page.Children(func() {
				d.statusBanner(c, pal)
				d.pageView(c)
			})
		})
	})
	d.paletteView(c, pal)
	d.confirm.View(c)
}

func (d *desktop) pageView(c *ui.Context) {
	switch d.page {
	case pageTasks:
		d.tasksPage(c)
	case pageWorkflows:
		d.workflowsPage(c)
	case pageAgents:
		d.agentsPage(c)
	case pageProjects:
		d.projectsPage(c)
	case pageMachines:
		d.machinesPage(c)
	case pageSettings:
		d.settingsPage(c)
	default:
		d.chatPage(c)
	}
}

func (d *desktop) statusBanner(c *ui.Context, pal *theme.Palette) {
	if d.status == "" {
		return
	}
	ui.Row(c.Key("status")).Gap(10).Padding(8, 12, 8, 16).AlignItems(ui.Center).Background(pal.DangerBg).Children(func() {
		ui.Text(c, d.status).FontSize(12.5).TextColor(pal.Danger).Grow(1).Selectable()
		if widget.Button(c, "dismiss", locales.Dismiss(), widget.PlainButton, false) {
			d.status = ""
		}
	})
}

func b2f(b bool) float32 {
	if b {
		return 1
	}
	return 0
}

func round(v float32) float32 { return float32(math.Round(float64(v))) }
