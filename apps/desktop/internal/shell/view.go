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

	row := ui.Row(c).Fill().AlignItems(ui.Stretch)
	theme.Backdrop(c, row)
	progress := min(max(row.AnimateTo("sidebar", b2f(!s.look.SidebarHidden), sidebarMotion), 0), 1)
	width := s.look.SidebarWidth
	sideW := round(width * progress)
	shown := sideW / width
	widget.SetChrome(widget.Chrome{SidebarShown: shown, ToggleSidebar: func() { s.Run("sidebar.toggle") }})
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
				s.router.View(c.Key(s.gen), func(r *ui.Route) {
					for _, p := range s.pages {
						if r.Match(p.pattern) {
							p.view.View(c, r)
							return
						}
					}
					s.router.Replace(route.Chat())
				})
			})
		})
	})
	for _, view := range s.overlays {
		view(c, s.router)
	}
	c.After(clockTick)
}

func (s *Shell) sidebar(c *ui.Context, pal *theme.Palette, bar ui.TitleBar) {
	r := s.router
	path := r.Path()
	ui.Row(c).Height(widget.HeaderH).Shrink(0).AlignItems(ui.Center).Gap(6).Padding(0, 10, 0, max(bar.Left, 16)).DragWindow().Children(func() {
		ui.Spacer(c)
		widget.IconButton(c, "hide-sidebar", icon.Sidebar, text.Tip(locales.HideSidebar(), "sidebar.toggle"), func() { s.Run("sidebar.toggle") })
	})
	ui.Column(c.Key("nav")).Shrink(0).Padding(0, 8).Gap(1).Children(func() {
		for _, n := range s.nav {
			navRow(c, pal, r, n, path)
		}
	})
	ui.Scroll(c.Key("sections")).Grow(1).Padding(0, 8, 12, 8).Gap(1).DragWindow().Children(func() {
		for _, sec := range s.sections {
			if sec.Sidebar != nil {
				sec.Sidebar(c, r)
			}
		}
	})
	s.footer(c, pal, path)
}

func navRow(c *ui.Context, pal *theme.Palette, r *ui.Router, n NavItem, path string) {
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
		r.Push(n.Path)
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
			return
		}
		for _, sec := range s.sections {
			if sec.Footer != nil {
				sec.Footer(c, s.router)
			}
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

func b2f(b bool) float32 {
	if b {
		return 1
	}
	return 0
}

func round(v float32) float32 { return float32(math.Round(float64(v))) }
