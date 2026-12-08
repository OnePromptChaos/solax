package shell

import (
	"math"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/text"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
)

const clockTick = 20 * time.Second

var sidebarMotion = ui.Animation{Duration: 260 * time.Millisecond, Ease: ui.CubicBezier(0.25, 1, 0.5, 1)}

func (s *Shell) View(c *ui.Context) {
	s.routed()
	theme.Set(s.look.Theme)
	pal := theme.For(c)
	c.SetTheme(theme.UI(c, pal))
	bar := c.TitleBar()
	winW, _ := c.Size()

	row := ui.Row(c).Fill().AlignItems(ui.Stretch)
	theme.Backdrop(c, row)
	width := s.look.SidebarWidth
	sideW := round(width * unit(row.AnimateTo("sidebar", b2f(!s.look.SidebarHidden), sidebarMotion)))
	shown := sideW / width
	wanted := s.look.PanelWidth
	if s.panel.wide {
		wanted = winW
	}
	full := panelWidth(winW-sideW, wanted)
	panelW := round(full * unit(row.AnimateTo("panel", b2f(s.panel.shown), sidebarMotion)))
	s.setChrome(shown)
	row.Children(func() {
		ui.Row(c.Key("sidebar")).Width(sideW).Shrink(0).AlignItems(ui.Stretch).ClipX().Children(func() {
			if sideW == 0 {
				return
			}
			ui.Column(c).Width(width).Shrink(0).Margin(0, 0, 0, sideW-width).Opacity(0.4 + 0.6*shown).
				Children(func() { s.sidebar(c, pal, bar) })
		})
		ui.Column(c.Key("main")).Grow(1).MinWidth(0).Children(func() {
			if shown > 0.01 {
				s.resizeHandle(c)
			}
			pane := ui.Column(c.Key("pane")).Grow(1).MinHeight(0).Background(pal.Card).Clip()
			if sideW > 0 {
				pane.BorderWidth(0, 0, 0, 1).BorderColor(pal.Divider)
			}
			pane.Children(func() {
				s.bannerView(c, pal)
				s.main.View(c.Key(s.gen), func(r *ui.Route) { s.mainPage(c, r) })
			})
		})
		if panelW == 0 || s.panel.router == nil {
			return
		}
		ui.Row(c.Key("panel")).Width(panelW).Shrink(0).AlignItems(ui.Stretch).ClipX().Children(func() {
			ui.Column(c).Width(full).Shrink(0).Background(pal.Card).BorderWidth(0, 0, 0, 1).BorderColor(pal.Divider).Clip().
				Children(func() {
					s.panelHandle(c, full)
					s.panel.router.View(c.Key(s.panel.gen), func(r *ui.Route) { s.detailPage(c, r) })
				})
		})
	})
	for _, view := range s.overlays {
		view(c)
	}
	c.After(clockTick)
}

func (s *Shell) setChrome(sidebarShown float32) {
	ch := widget.Chrome{
		SidebarShown:  sidebarShown,
		ToggleSidebar: func() { s.Run("sidebar.toggle") },
		Panel:         s.panel.router,
		PanelShown:    s.panel.shown,
		PanelWide:     s.panel.wide,
		WidenPanel:    s.panel.widen,
		ClosePanel:    s.panel.close,
	}
	if s.panel.router != nil {
		ch.ShowPanel = s.panel.toggle
	}
	widget.SetChrome(ch)
}

func (s *Shell) mainPage(c *ui.Context, r *ui.Route) {
	for _, p := range s.pages {
		if p.pane == Main && r.Match(p.pattern) {
			p.view(c, r)
			return
		}
	}
	if loc := s.main.Location(); s.paneOf(loc) == Detail {
		s.panel.open(loc)
	}
	s.main.Replace(route.Chat())
}

func (s *Shell) detailPage(c *ui.Context, r *ui.Route) {
	for _, p := range s.pages {
		if p.pane == Detail && r.Match(p.pattern) {
			p.view(c, r)
			return
		}
	}
	if loc := s.panel.router.Location(); s.paneOf(loc) == Main {
		s.main.Push(loc)
	}
	s.panel.clear()
}

func (s *Shell) detailPath() string {
	if loc, shown := s.panel.location(); shown {
		return pathOf(loc)
	}
	return ""
}

func (s *Shell) sidebar(c *ui.Context, pal *theme.Palette, bar ui.TitleBar) {
	path := s.main.Path()
	detail := s.detailPath()
	ui.Row(c).Height(widget.HeaderH).Shrink(0).AlignItems(ui.Center).Gap(6).Padding(0, 10, 0, max(bar.Left, 16)).DragWindow().Children(func() {
		ui.Spacer(c)
		widget.IconButton(c, "hide-sidebar", icon.Sidebar, text.Tip(locales.HideSidebar(), "sidebar.toggle"), func() { s.Run("sidebar.toggle") })
	})
	ui.Column(c.Key("nav")).Shrink(0).Padding(0, 8).Gap(1).Children(func() {
		for _, n := range s.nav {
			s.navRow(c, pal, n, path)
		}
	})
	ui.Scroll(c.Key("sections")).Grow(1).Padding(0, 8, 12, 8).Gap(1).DragWindow().Children(func() {
		for _, sec := range s.sections {
			sec(c, detail)
		}
	})
	s.footer(c, pal, path)
}

func (s *Shell) navRow(c *ui.Context, pal *theme.Palette, n NavItem, path string) {
	label := text.ActionTitle(n.Action)
	selected := path == n.Path
	row := widget.SideRow(c, n.Path, selected).Label(label).Tooltip(text.Tip(label, n.Action))
	fg := pal.TextMuted
	if selected {
		fg = pal.Text
	}
	row.Children(func() {
		ui.Icon(c, n.Icon).Size(14, 14).TextColor(fg).Shrink(0)
		ui.Text(c, label).FontSize(13).TextColor(pal.Text).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
		if n.Status != nil {
			n.Status(c)
		}
	})
	if row.Clicked() && !selected {
		s.Open(n.Path)
	}
}

func (s *Shell) footer(c *ui.Context, pal *theme.Palette, path string) {
	ui.Row(c).Height(44).Shrink(0).Padding(0, 8, 4, 8).Gap(2).AlignItems(ui.Center).DragWindow().Children(func() {
		gear := widget.IconButton(c, "settings", icon.Gear, text.Tip(locales.Settings(), "settings.open"), func() { s.Run("settings.open") })
		if path == route.Settings() {
			gear.Background(pal.RowSelected).TextColor(pal.Text)
		}
		if s.Handles("palette.open") {
			widget.IconButton(c, "palette", icon.Search, text.Tip(locales.GoTo(), "palette.open"), func() { s.Run("palette.open") })
		}
		widget.IconButton(c, "reload", icon.Reload, text.Tip(locales.ActionReload(), "data.reload"), func() { s.Run("data.reload") })
		ui.Spacer(c)
		if s.rem.Conn().State != remote.Connected {
			s.connNote(c, pal)
		}
	})
}

func (s *Shell) connNote(c *ui.Context, pal *theme.Palette) {
	conn := s.rem.Conn()
	dot := pal.Danger
	if conn.State == remote.Connecting {
		dot = pal.Attention
	}
	tip := conn.Server
	if conn.Err != nil {
		tip += "\n" + ErrorText(conn.Err)
	}
	note := ui.Row(c.Key("conn")).Gap(7).Padding(0, 6).AlignItems(ui.Center).MinWidth(0).Shrink(1)
	if tip != "" {
		note.Tooltip(tip)
	}
	note.Children(func() {
		ui.Box(c).Size(7, 7).Radius(3.5).Background(dot).Shrink(0)
		ui.Text(c, text.StateWord(conn.State)).FontSize(12).TextColor(pal.TextMuted).SingleLine().Ellipsis("…").MinWidth(0)
	})
}

func (s *Shell) resizeHandle(c *ui.Context) {
	h := ui.Box(c.Key("resize")).Absolute().Left(-4).Top(0).Bottom(0).Width(9).Cursor(ui.CursorResizeColumn).KeepFocus()
	if dx, _, ok := h.Dragged(); ok {
		if s.drag == 0 {
			s.drag = s.look.SidebarWidth
		}
		s.drag += dx
		s.look.SidebarWidth = min(max(s.drag, minSidebar), maxSidebar)
	} else if s.drag != 0 && !h.Pressed() {
		s.drag = 0
		s.saveLook()
	}
	if h.DoubleClicked() {
		s.look.SidebarWidth = defaultSidebar
		s.saveLook()
	}
}

func panelWidth(room, wanted float32) float32 {
	return max(min(wanted, room-minMain), min(minPanel, round(room*panelShare)))
}

func (s *Shell) panelHandle(c *ui.Context, cur float32) {
	h := ui.Box(c.Key("panel-resize")).Absolute().Left(0).Top(0).Bottom(0).Width(6).Cursor(ui.CursorResizeColumn).KeepFocus()
	if dx, _, ok := h.Dragged(); ok {
		if s.panelDrag == 0 {
			s.panelDrag, s.panel.wide = cur, false
		}
		s.panelDrag -= dx
		s.look.PanelWidth = min(max(s.panelDrag, minPanel), maxPanel)
	} else if s.panelDrag != 0 && !h.Pressed() {
		s.panelDrag = 0
		s.saveLook()
	}
	if h.DoubleClicked() {
		s.look.PanelWidth, s.panel.wide = defaultPanel, false
		s.saveLook()
	}
}

func unit(v float32) float32 { return min(max(v, 0), 1) }

func b2f(b bool) float32 {
	if b {
		return 1
	}
	return 0
}

func round(v float32) float32 { return float32(math.Round(float64(v))) }
