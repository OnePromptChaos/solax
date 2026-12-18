package shell

import (
	"math"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/text"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
)

var sidebarMotion = ui.Animation{Duration: 260 * time.Millisecond, Ease: ui.CubicBezier(0.25, 1, 0.5, 1)}

type routers struct {
	main  *ui.Router
	panel *ui.Router
}

func (sh *Shell) View() {
	c := ui.Current()
	theme.SyncDark(c)
	remRev := widget.Track(sh.rem)
	inbRev := widget.Track(sh.inb)
	tb := c.TitleBar()
	winSize := c.Size()

	railW := float32(0)
	if len(sh.views) > 0 {
		railW = RailW
	}

	sideAnim := ui.AnimateTo(func() float32 { return b2f(!sh.sidebarHidden.Get()) }, sidebarMotion)
	sideW := ui.NewMemo(func() float32 { return round(sh.sidebarWidth.Get() * unit(sideAnim.Get())) })
	shown := ui.NewMemo(func() float32 {
		w := sh.sidebarWidth.Get()
		if w == 0 {
			return 0
		}
		return sideW.Get() / w
	})
	full := ui.NewMemo(func() float32 {
		winW := winSize.Get().Width
		wanted := sh.panelWidthSig.Get()
		if sh.panel.wide.Get() {
			wanted = winW
		}
		return panelWidth(winW-railW-sideW.Get(), wanted)
	})
	panelAnim := ui.AnimateTo(func() float32 { return b2f(sh.panel.shown.Get()) }, sidebarMotion)
	panelW := ui.NewMemo(func() float32 { return round(full.Get() * unit(panelAnim.Get())) })

	ui.Watch(func() routers {
		return routers{main: sh.main.Get(), panel: sh.panel.router.Get()}
	}, func(rt, _ routers) {
		ch := widget.Chrome{
			HasTopBar:     true,
			SidebarShown:  shown.Get,
			ToggleSidebar: func() { sh.Run("sidebar.toggle") },
			MainWidth:     func() float32 { return winSize.Get().Width - railW - sideW.Get() - panelW.Get() },
			Main:          rt.main,
			Panel:         rt.panel,
			PanelShown:    sh.panel.shown.Get,
			PanelWide:     sh.panel.wide.Get,
			PromotePanel:  sh.PromotePanel,
			WidenPanel:    sh.panel.widen,
			ClosePanel:    sh.panel.close,
		}
		if rt.panel != nil {
			ch.ShowPanel = sh.panel.toggle
		}
		widget.SetChrome(ch)
	})

	ui.Watch(func() placeKey {
		cur := placeKey{Location: sh.main.Get().Location()}
		if loc, ok := sh.panel.location(); ok {
			cur.Detail = loc
		}
		return cur
	}, func(cur, _ placeKey) {
		sh.handleRoute(cur)
	})

	mainPath := func() string { return sh.main.Get().Path() }

	ui.Themed(func() *ui.Theme {
		base := c.Theme()
		return theme.UI(base, theme.ForDark(base.Dark))
	}).Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Transparent)).Children(func() {
		root := ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch))
		theme.Backdrop(root)
		root.Children(func() {
			sh.topbar(tb)

			ui.Row().Key("workbench").Style(s.Grow(1), s.MinHeight(0), s.Align(s.Stretch)).Children(func() {
				if len(sh.views) > 0 {
					sh.railView(mainPath, remRev, inbRev)
				}

				ui.Row().Key("sidebar").Style(
					s.Width(func() s.Length { return s.Px(sideW.Get()) }),
					s.NoShrink(true), s.Align(s.Stretch), s.Overflow(s.ClipX),
				).Children(func() {
					ui.Show(func() bool { return sideW.Get() > 0 }, func() {
						ui.Column().Style(
							s.Width(func() s.Length { return s.Px(sh.sidebarWidth.Get()) }),
							s.NoShrink(true),
							s.Dynamic(func() s.Attr {
								return s.Margin(0, 0, 0, sideW.Get()-sh.sidebarWidth.Get())
							}),
							s.Opacity(func() float32 { return 0.4 + 0.6*shown.Get() }),
						).Children(func() { sh.sidebarHost(mainPath, remRev, inbRev) })
					})
				})

				ui.Column().Key("main").Style(s.Grow(1), s.MinWidth(0)).Children(func() {
					ui.Column().Key("pane").Style(
						s.Grow(1), s.MinHeight(0), s.Background(theme.Card), s.Overflow(s.Clip),
						s.Dynamic(func() s.Attr {
							if sideW.Get() > 0 {
								return s.Of(s.BorderWidth(0, 0, 0, 1), s.BorderColor(theme.For().Divider))
							}
							return s.BorderWidth(0)
						}),
					).Children(func() {
						if len(sh.views) > 0 {
							sh.tabBar(remRev)
						}
						sh.bannerView()
						ui.DynamicOn(sh.gen.Get, func(_ int) {
							sh.main.Peek().View(func(r *ui.Route) { sh.mainPage(r) })
						})
					})
					ui.Show(func() bool { return shown.Get() > 0.01 }, func() {
						sh.resizeHandle()
					})
				})

				ui.Show(func() bool { return panelW.Get() > 0 && sh.panel.router.Get() != nil }, func() {
					ui.Row().Key("panel").Style(
						s.Width(func() s.Length { return s.Px(panelW.Get()) }),
						s.NoShrink(true), s.Align(s.Stretch),
					).Children(func() {
						ui.Row().Style(
							s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch), s.Overflow(s.ClipX),
						).Children(func() {
							ui.Column().Style(
								s.Width(func() s.Length { return s.Px(full.Get()) }),
								s.NoShrink(true), s.Background(theme.Card),
								s.BorderWidth(0, 0, 0, 1), s.BorderColor(theme.Divider), s.Overflow(s.Clip),
							).Children(func() {
								ui.DynamicOn(sh.panel.gen.Get, func(_ int) {
									if rt := sh.panel.router.Peek(); rt != nil {
										rt.View(func(r *ui.Route) {
											widget.WithPanel(func() { sh.detailPage(r) })
										})
									}
								})
							})
						})
						ui.Show(func() bool { return sh.panel.shown.Get() }, func() {
							sh.panelHandle(full, func() float32 { return winSize.Peek().Width - railW - sideW.Peek() })
						})
					})
				})
			})

			sh.statusbar(remRev, inbRev)
		})

		for _, view := range sh.overlays {
			view()
		}
	})
}

func (sh *Shell) mainPage(r *ui.Route) {
	for _, p := range sh.pages {
		if p.pane == Main && r.Match(p.pattern) {
			p.view(r)
			return
		}
	}
	if sh.promoted[r.Path()] {
		for _, p := range sh.pages {
			if p.pane == Detail && r.Match(p.pattern) {
				p.view(r)
				return
			}
		}
	}
	c := ui.Current()
	loc := ui.Untrack(sh.main.Peek().Location)
	c.Post(func() {
		if sh.paneOf(loc) == Detail {
			sh.panel.open(loc)
		}
		sh.main.Peek().Replace(route.Chat)
	})
}

func (sh *Shell) detailPage(r *ui.Route) {
	for _, p := range sh.pages {
		if p.pane == Detail && r.Match(p.pattern) {
			p.view(r)
			return
		}
	}
	c := ui.Current()
	rt := sh.panel.router.Peek()
	var loc string
	if rt != nil {
		loc = ui.Untrack(rt.Location)
	}
	c.Post(func() {
		if loc != "" && sh.paneOf(loc) == Main {
			sh.main.Peek().Push(loc)
		}
		sh.panel.clear()
	})
}

func (sh *Shell) shown(loc string) bool {
	if sh.paneOf(loc) == Main {
		if strings.Contains(loc, "?") {
			return sh.main.Get().Location() == loc
		}
		return sh.main.Get().Path() == pathOf(loc)
	}
	p := pathOf(loc)
	return sh.detailPath() == p || (sh.promoted[p] && sh.main.Get().Path() == p)
}

func (sh *Shell) detailPath() string {
	if loc, shown := sh.panel.location(); shown {
		return pathOf(loc)
	}
	return ""
}

func (sh *Shell) peekDetailPath() string {
	if loc, shown := sh.panel.peekLocation(); shown {
		return pathOf(loc)
	}
	return ""
}

func (sh *Shell) navRow(n NavItem, mainPath func() string) {
	label := text.ActionTitle(n.Action)
	selected := func() bool {
		p := mainPath()
		return p == n.Path || strings.HasPrefix(p, n.Path+"/")
	}
	row := widget.SideRow(n.Path, selected).Label(label).Tooltip(text.Tip(label, n.Action))
	row.Children(func() {
		ui.Icon(n.Icon).Style(
			s.Width(14), s.Height(14), s.NoShrink(true),
			s.TextColor(func() s.Color {
				pal := theme.For()
				if selected() {
					return pal.Text
				}
				return pal.TextMuted
			}),
		)
		ui.Text(label).Style(
			s.FontSize(13), s.TextColor(theme.Text), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
		)
		if n.Status != nil {
			n.Status()
		}
	})
	row.OnClick(func() {
		if ui.Untrack(mainPath) != n.Path {
			sh.Open(n.Path)
		}
	})
}

func (sh *Shell) resizeBar(key string, left float32, onPointer func(ev ui.PointerEvent, dragging *ui.Signal[bool])) {
	hovered := ui.NewSignal(false)
	dragging := ui.NewSignal(false)
	ui.Row().Key(key).KeepFocus().Style(
		s.Position(s.Absolute), s.Left(left), s.Top(0), s.Bottom(0), s.Width(9),
		s.Justify(s.Center), s.Align(s.Stretch), s.ZIndex(10), s.Cursor(s.CursorResizeColumn),
	).OnHover(func(in bool) {
		hovered.Set(in)
	}).OnPointer(func(ev ui.PointerEvent) {
		onPointer(ev, dragging)
	}).Children(func() {
		ui.Box().PassThrough(true).Style(
			s.Width(2), s.Height(s.Fill),
			s.Dynamic(func() s.Attr {
				pal := theme.For()
				switch {
				case dragging.Get():
					return s.Background(pal.Accent)
				case hovered.Get():
					return s.Background(pal.Accent.Alpha(0.5))
				default:
					return s.Background(s.Transparent)
				}
			}),
		)
	})
}

func (sh *Shell) resizeHandle() {
	var startX, startW float32
	sh.resizeBar("resize", -4, func(ev ui.PointerEvent, dragging *ui.Signal[bool]) {
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button != 0 {
				return
			}
			if ev.Clicks == 2 {
				dragging.Set(false)
				sh.look.SidebarWidth = defaultSidebar
				sh.saveLook()
				return
			}
			dragging.Set(true)
			startX = ev.Window.X
			startW = sh.sidebarWidth.Peek()
		case ui.PointerMove:
			if !dragging.Peek() {
				return
			}
			w := min(max(startW+(ev.Window.X-startX), minSidebar), maxSidebar)
			sh.look.SidebarWidth = w
			sh.sidebarWidth.Set(w)
		case ui.PointerRelease, ui.PointerCancel:
			if dragging.Peek() {
				dragging.Set(false)
				sh.saveLook()
			}
		}
	})
}

func panelWidth(room, wanted float32) float32 {
	return max(min(wanted, room-minMain), min(minPanel, round(room*panelShare)))
}

func (sh *Shell) panelHandle(full *ui.Memo[float32], room func() float32) {
	var startX, startW float32
	sh.resizeBar("panel-resize", -4, func(ev ui.PointerEvent, dragging *ui.Signal[bool]) {
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button != 0 {
				return
			}
			if ev.Clicks == 2 {
				dragging.Set(false)
				sh.look.PanelWidth = defaultPanel
				sh.panel.wide.Set(false)
				sh.saveLook()
				return
			}
			dragging.Set(true)
			startX = ev.Window.X
			startW = full.Peek()
			if sh.panel.wide.Peek() {
				sh.panel.wide.Set(false)
				sh.look.PanelWidth = startW
				sh.panelWidthSig.Set(startW)
			}
		case ui.PointerMove:
			if !dragging.Peek() {
				return
			}
			wanted := startW - (ev.Window.X - startX)
			var w float32
			if r := room(); r > 0 {
				w = panelWidth(r, wanted)
			} else {
				w = max(wanted, minPanel)
			}
			sh.look.PanelWidth = w
			sh.panelWidthSig.Set(w)
		case ui.PointerRelease, ui.PointerCancel:
			if dragging.Peek() {
				dragging.Set(false)
				sh.saveLook()
			}
		}
	})
}

func unit(v float32) float32 { return min(max(v, 0), 1) }

func b2f(b bool) float32 {
	if b {
		return 1
	}
	return 0
}

func round(v float32) float32 { return float32(math.Round(float64(v))) }
