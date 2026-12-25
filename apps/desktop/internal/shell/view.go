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

const (
	stagePad    = 4
	paneGap     = 3.0
	resizeWidth = 9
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

	sideAnim := ui.AnimateTo(func() float32 { return b2f(!sh.sidebarHidden.Get()) }, sidebarMotion)
	sideW := ui.NewMemo(func() float32 { return round(sh.sidebarWidth.Get() * unit(sideAnim.Get())) })
	shown := ui.NewMemo(func() float32 {
		w := sh.sidebarWidth.Get()
		if w == 0 {
			return 0
		}
		return sideW.Get() / w
	})
	sideGap := func() float32 { return round(paneGap * shown.Get()) }
	room := ui.NewMemo(func() float32 {
		return winSize.Get().Width - 2*stagePad - sideW.Get() - sideGap()
	})
	full := ui.NewMemo(func() float32 {
		wanted := sh.panelWidthSig.Get()
		if sh.panel.wide.Get() {
			wanted = room.Get()
		}
		return panelWidth(room.Get()-paneGap, wanted)
	})
	panelAnim := ui.AnimateTo(func() float32 { return b2f(sh.panel.shown.Get()) }, sidebarMotion)
	panelW := ui.NewMemo(func() float32 { return round(full.Get() * unit(panelAnim.Get())) })
	panelGap := func() float32 { return round(paneGap * unit(panelAnim.Get())) }
	centerW := ui.NewMemo(func() float32 { return max(room.Get()-panelW.Get()-panelGap(), 0) })
	hasEditor := ui.NewMemo(func() bool { return sh.editor.hasTabs() })
	editorW := ui.NewMemo(func() float32 {
		if !hasEditor.Get() {
			return 0
		}
		return editorWidth(centerW.Get(), sh.editorRatio.Get())
	})
	editorGap := func() float32 {
		if !hasEditor.Get() {
			return 0
		}
		return paneGap
	}

	ui.Watch(func() routers {
		return routers{main: sh.main.Get(), panel: sh.panel.router.Get()}
	}, func(rt, _ routers) {
		ch := widget.Chrome{
			HasTopBar:     true,
			PanelHasBar:   len(sh.views) > 0,
			SidebarShown:  shown.Get,
			ToggleSidebar: func() { sh.Run("sidebar.toggle") },
			MainWidth:     func() float32 { return max(centerW.Get()-editorW.Get()-editorGap(), 0) },
			Main:          rt.main,
			Panel:         rt.panel,
			PanelShown:    sh.panel.shown.Get,
			PanelWide:     sh.panel.wide.Get,
			PromotePanel:  sh.PromotePanel,
			WidenPanel:    sh.panel.widen,
			ClosePanel:    sh.panel.close,
		}
		if rt.panel != nil {
			ch.ShowPanel = sh.togglePanel
		}
		widget.SetChrome(ch)
	})

	ui.Watch(func() placeKey {
		cur := placeKey{
			Location:       sh.main.Get().Location(),
			EditorLocation: sh.editor.location(),
		}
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
	}).Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(theme.Backdrop)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
			sh.topbar(tb, winSize, mainPath, remRev)

			ui.Row().Key("workbench").Style(s.Grow(1), s.MinHeight(0), s.Align(s.Stretch), s.Padding(0, stagePad)).Children(func() {
				ui.Row().Key("sidebar").Style(
					s.Width(func() s.Length { return s.Px(sideW.Get()) }),
					s.NoShrink(true), s.Align(s.Stretch),
					s.Dynamic(func() s.Attr {
						m := s.Margin(0, sideGap(), 0, 0)
						if shown.Get() < 0.999 {
							return s.Of(m, s.Overflow(s.ClipX))
						}
						return m
					}),
				).Children(func() {
					ui.Show(func() bool { return sideW.Get() > 0 }, func() {
						ui.Column().Style(
							s.Width(func() s.Length { return s.Px(sh.sidebarWidth.Get()) }),
							s.NoShrink(true), s.Overflow(s.Clip),
							theme.PaneCard(theme.Chrome),
							s.Dynamic(func() s.Attr {
								return s.Margin(0, 0, 0, sideW.Get()-sh.sidebarWidth.Get())
							}),
							s.Opacity(func() float32 { return 0.4 + 0.6*shown.Get() }),
						).Children(func() { sh.sidebarHost(mainPath, remRev, inbRev) })
					})
				})

				ui.Row().Key("center-stage").Style(s.Grow(1), s.MinWidth(0), s.Align(s.Stretch)).Children(func() {
					ui.Column().Key("main").Style(s.Grow(1), s.MinWidth(0)).OnPressInside(func() {
						sh.activeGroup.Set(groupMain)
					}).Children(func() {
						ui.Column().Key("pane").Style(
							s.Grow(1), s.MinHeight(0), s.Overflow(s.Clip),
							theme.PaneCard(theme.Card),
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

					ui.Show(hasEditor.Get, func() {
						ui.Column().Key("editor-group").Style(
							s.Width(func() s.Length { return s.Px(editorW.Get()) }),
							s.NoShrink(true), s.Align(s.Stretch),
							s.Margin(0, 0, 0, paneGap),
						).OnPressInside(func() {
							sh.activeGroup.Set(groupEditor)
						}).Children(func() {
							ui.Column().Key("editor-pane").Style(
								s.Grow(1), s.MinHeight(0), s.Overflow(s.Clip),
								theme.PaneCard(theme.Card),
							).Children(func() {
								sh.editorTabBar(remRev)
								ui.DynamicOn(sh.editor.gen.Get, func(_ int) {
									if rt := sh.editor.router.Peek(); rt != nil {
										rt.View(func(r *ui.Route) { sh.editorPage(r) })
									}
								})
							})
							sh.editorHandle(editorW, func() float32 { return centerW.Peek() })
						})
					})
				})

				ui.Show(func() bool { return panelW.Get() > 0 && sh.panel.hasContent() }, func() {
					ui.Row().Key("panel").Style(
						s.Width(func() s.Length { return s.Px(panelW.Get()) }),
						s.NoShrink(true), s.Align(s.Stretch),
						s.Dynamic(func() s.Attr {
							return s.Margin(0, 0, 0, panelGap())
						}),
					).Children(func() {
						ui.Row().Style(
							s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch),
							s.Dynamic(func() s.Attr {
								if unit(panelAnim.Get()) < 0.999 {
									return s.Overflow(s.ClipX)
								}
								return s.Attr{}
							}),
						).Children(func() {
							ui.Column().Style(
								s.Width(func() s.Length { return s.Px(full.Get()) }),
								s.NoShrink(true), s.Overflow(s.Clip),
								theme.PaneCard(theme.Card),
							).Children(func() {
								if len(sh.views) > 0 {
									sh.panelBar(remRev)
								}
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
							sh.panelHandle(full, func() float32 { return room.Peek() - paneGap })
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
		sh.main.Peek().Replace(route.Home)
	})
}

func (sh *Shell) editorPage(r *ui.Route) {
	for _, p := range sh.pages {
		if p.pane == Main && r.Match(p.pattern) {
			p.view(r)
			return
		}
	}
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
			sh.Open(loc)
		}
		sh.panel.clear()
	})
}

func (sh *Shell) shown(loc string) bool {
	if isEditorRoute(loc) {
		if edLoc := sh.editor.location(); edLoc != "" && sameTab(edLoc, loc) {
			return true
		}
		if det, ok := sh.panel.location(); ok && sameTab(det, loc) {
			return true
		}
		return false
	}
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
			theme.FontSize(13), s.TextColor(theme.Text), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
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

func (sh *Shell) resizeBar(key string, onPointer func(ev ui.PointerEvent, dragging *ui.Signal[bool])) {
	const left = -(paneGap + resizeWidth) / 2
	hovered := ui.NewSignal(false)
	dragging := ui.NewSignal(false)
	ui.Row().Key(key).KeepFocus().Style(
		s.Position(s.Absolute), s.Left(left), s.Top(0), s.Bottom(0), s.Width(resizeWidth),
		s.Justify(s.Center), s.Align(s.Stretch), s.ZIndex(10), s.Cursor(s.CursorResizeColumn),
	).OnHover(func(in bool) {
		hovered.Set(in)
	}).OnPointer(func(ev ui.PointerEvent) {
		onPointer(ev, dragging)
	}).Children(func() {
		ui.Box().PassThrough(true).Style(
			s.Width(2), s.Height(s.Fill), s.Margin(10, 0), s.Radius(1),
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
	sh.resizeBar("resize", func(ev ui.PointerEvent, dragging *ui.Signal[bool]) {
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

func (sh *Shell) editorHandle(editorW *ui.Memo[float32], centerW func() float32) {
	var startX, startW float32
	sh.resizeBar("editor-resize", func(ev ui.PointerEvent, dragging *ui.Signal[bool]) {
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button != 0 {
				return
			}
			if ev.Clicks == 2 {
				dragging.Set(false)
				sh.look.EditorRatio = defaultEditorRatio
				sh.saveLook()
				return
			}
			dragging.Set(true)
			startX = ev.Window.X
			startW = editorW.Peek()
		case ui.PointerMove:
			if !dragging.Peek() {
				return
			}
			avail := centerW() - paneGap
			if avail <= 0 {
				return
			}
			wanted := startW - (ev.Window.X - startX)
			ratio := clampEditorRatio(wanted / avail)
			sh.look.EditorRatio = ratio
			sh.editorRatio.Set(ratio)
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
	sh.resizeBar("panel-resize", func(ev ui.PointerEvent, dragging *ui.Signal[bool]) {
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
