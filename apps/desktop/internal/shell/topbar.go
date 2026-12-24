package shell

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/actions"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/text"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
)

const TopBarH = 38

func (sh *Shell) topbar(tb ui.Reader[ui.TitleBar], winSize ui.Reader[ui.Size], mainPath func() string, remRev *ui.Signal[uint64]) {
	const searchShiftLeft = 20
	ui.Row().Key("topbar").DragWindow().Style(
		s.Height(TopBarH), s.NoShrink(true), s.Align(s.Center), s.Padding(0, 12, 0, 0), s.Gap(8),
		s.Background(s.Transparent),
	).Children(func() {
		ui.Row().Key("top-left").DragWindow().Style(
			s.Grow(1), s.Basis(0), s.MinWidth(0), s.Align(s.Center), s.Gap(6),
			s.Dynamic(func() s.Attr {
				left := tb.Get().Left
				if left > 0 {
					left += 20
				} else {
					left = 14
				}
				return s.Padding(0, 0, 0, left)
			}),
		).Children(func() {
			ui.Text(locales.NavChat()).Style(
				theme.FontSize(16), s.FontWeight(600), s.TextColor(theme.Text), s.SingleLine(true), s.NoShrink(true),
			)
		})

		ui.Row().Key("top-center").Style(
			s.Align(s.Center), s.Gap(6), s.NoShrink(true),
		).Children(func() {
			sh.historyBtn(icon.ArrowLeft, "nav.back", func() bool {
				if sh.activeGroup.Get() == groupEditor {
					if rt := sh.editor.router.Get(); rt != nil && rt.CanGoBack() {
						return true
					}
				}
				rt := sh.main.Get()
				return rt != nil && rt.CanGoBack()
			})
			sh.historyBtn(icon.ArrowRight, "nav.forward", func() bool {
				if sh.activeGroup.Get() == groupEditor {
					if rt := sh.editor.router.Get(); rt != nil && rt.CanGoForward() {
						return true
					}
				}
				rt := sh.main.Get()
				return rt != nil && rt.CanGoForward()
			})
			if sh.Handles("palette.open") {
				sh.commandCenterPill(winSize)
			}
		})

		ui.Row().Key("top-right").DragWindow().Style(
			s.Grow(1), s.Basis(2*searchShiftLeft), s.MinWidth(0), s.Justify(s.End), s.Align(s.Center), s.Gap(4),
		).Children(func() {
			sideBtn := widget.IconButton(
				icon.Sidebar,
				text.Tip(locales.ActionToggleSidebar(), "sidebar.toggle"),
				func() { sh.Run("sidebar.toggle") },
			)
			sideBtn.Style(s.Dynamic(func() s.Attr {
				pal := theme.For()
				if !sh.sidebarHidden.Get() {
					return s.TextColor(pal.Text)
				}
				return s.TextColor(pal.TextMuted)
			}))

			hasPanelTarget := ui.NewMemo(func() bool {
				if sh.panel.router.Get() != nil {
					return true
				}
				if len(sh.views) == 0 {
					return false
				}
				_ = remRev.Get()
				return sh.defaultPanelTarget() != ""
			})
			ui.Show(hasPanelTarget.Get, func() {
				panelBtn := widget.IconButtonDynamic(
					func() *ui.SVG { return icon.Panel },
					func() string {
						if sh.panel.shown.Get() {
							return text.Tip(locales.ActionTogglePanel(), "panel.toggle")
						}
						return text.Tip(locales.ShowPanel(), "panel.toggle")
					},
					func() { sh.Run("panel.toggle") },
				)
				panelBtn.Style(s.Dynamic(func() s.Attr {
					pal := theme.For()
					if sh.panel.shown.Get() {
						return s.TextColor(pal.Text)
					}
					return s.TextColor(pal.TextMuted)
				}))
			})

			pendingMachines := ui.NewMemo(func() int {
				_ = remRev.Get()
				return sh.rem.PendingMachines()
			})
			ui.Box().Key("settings-btn-wrap").Style(s.NoShrink(true)).Children(func() {
				setBtn := widget.IconButton(
					icon.Gear,
					text.Tip(locales.Settings(), "settings.open"),
					func() { sh.Run("settings.open") },
				)
				setBtn.Style(s.Dynamic(func() s.Attr {
					pal := theme.For()
					if (sh.settingsOpen != nil && sh.settingsOpen()) || mainPath() == route.Settings {
						return s.Of(s.Background(pal.RowSelected), s.TextColor(pal.Text))
					}
					return s.TextColor(pal.TextMuted)
				}))
				ui.Show(func() bool { return pendingMachines.Get() > 0 }, func() {
					ui.Box().Key("settings-pending-dot").PassThrough(true).Style(
						s.Position(s.Absolute), s.Top(4), s.Right(4),
						s.Width(6), s.Height(6), s.Radius(3),
						s.Background(theme.Attention),
					)
				})
			})
		})
	})
}

func (sh *Shell) commandCenterPill(winSize ui.Reader[ui.Size]) {
	key := ""
	if a, ok := actions.Find("palette.open"); ok {
		key = actions.Glyphs(a.Keys)
	}
	ui.ButtonBase().Key("command-center").Label(locales.GoTo()).Tooltip(text.Tip(locales.GoTo(), "palette.open")).Style(
		s.Height(26), s.Padding(0, 8), s.Gap(8), s.Radius(7), s.Align(s.Center), s.NoShrink(true),
		s.BorderWidth(1),
		s.Width(func() s.Length {
			w := winSize.Get().Width * 0.34
			return s.Px(min(max(w, 220), 420))
		}),
		s.Dynamic(func() s.Attr {
			pal := theme.For()
			return s.Of(
				s.Background(pal.Card), s.BorderColor(pal.Divider), s.TextColor(pal.TextMuted),
				s.Hover(s.Background(pal.RowHover), s.TextColor(pal.Text)),
			)
		}),
	).Children(func() {
		const iconSize, inset = 13, 2
		leading := ui.Row().Style(s.MinWidth(iconSize+inset), s.NoShrink(true), s.Align(s.Center)).Children(func() {
			ui.Icon(icon.Search).Style(s.Width(iconSize), s.Height(iconSize), s.Margin(0, 0, 0, inset))
		})
		ui.Text(locales.CommandCenterHint()).Style(
			theme.FontSize(12), s.TextAlign(s.Center), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
		)
		trailing := ui.Row().Style(s.MinWidth(iconSize+inset), s.NoShrink(true), s.Justify(s.End)).Children(func() {
			if key != "" {
				ui.Text(key).Style(
					theme.FontSize(10.5), s.FontWeight(500), s.TextColor(theme.TextFaint),
					s.Padding(1, 5), s.Radius(4), s.Background(theme.Kbd), s.SingleLine(true), s.NoShrink(true),
				)
			}
		}).Size()
		leading.Style(s.Width(func() s.Length { return s.Px(trailing.Get().Width) }))
	}).OnClick(func() { sh.Run("palette.open") })
}

func (sh *Shell) historyBtn(svg *ui.SVG, actionID string, enabled func() bool) {
	tip := text.Tip(text.ActionTitle(actionID), actionID)
	ui.ButtonBase().Key(actionID).Label(tip).Tooltip(tip).Disabled(func() bool { return !enabled() }).Style(
		s.Width(26), s.Height(24), s.Radius(6), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		s.Disabled(s.Opacity(0.35)),
		s.Dynamic(func() s.Attr {
			pal := theme.For()
			return s.Of(
				s.TextColor(pal.TextMuted),
				s.Hover(s.Background(pal.RowHover), s.TextColor(pal.Text)),
			)
		}),
	).Children(func() {
		ui.Icon(svg).Style(s.Width(13), s.Height(13))
	}).OnClick(func() {
		if ui.Untrack(enabled) {
			sh.Run(actionID)
		}
	})
}
