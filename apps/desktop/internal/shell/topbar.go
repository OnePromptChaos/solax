package shell

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/actions"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/text"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/locales"
)

const TopBarH = 38

func (sh *Shell) topbar(tb ui.Reader[ui.TitleBar]) {
	ui.Row().Key("topbar").DragWindow().Style(
		s.Height(TopBarH), s.NoShrink(true), s.Align(s.Center), s.Gap(8),
		s.Background(theme.Rail),
		s.BorderWidth(0, 0, 1, 0), s.BorderColor(theme.Divider),
		s.Dynamic(func() s.Attr {
			return s.Padding(0, 10, 0, max(tb.Get().Left, 14))
		}),
	).Children(func() {
		ui.Row().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Align(s.Center), s.Gap(2)).Children(func() {
			sh.historyBtn(icon.ArrowLeft, "nav.back", func() bool {
				rt := sh.main.Get()
				return rt != nil && rt.CanGoBack()
			})
			sh.historyBtn(icon.ArrowRight, "nav.forward", func() bool {
				rt := sh.main.Get()
				return rt != nil && rt.CanGoForward()
			})
		})

		sh.commandCenter()

		ui.Row().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Align(s.Center), s.Justify(s.End), s.Gap(2)).Children(func() {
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

			ui.Show(func() bool { return sh.panel.router.Get() != nil }, func() {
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
		})
	})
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

func (sh *Shell) commandCenter() {
	if !sh.Handles("palette.open") {
		return
	}
	a, _ := actions.Find("palette.open")
	keys := actions.Glyphs(a.Keys)
	ui.ButtonBase().Key("command-center").Label(locales.GoTo()).Tooltip(text.Tip(locales.GoTo(), "palette.open")).Style(
		s.Grow(1), s.MinWidth(220), s.MaxWidth(440), s.Height(26), s.Padding(0, 8, 0, 10),
		s.Gap(8), s.Radius(7), s.Align(s.Center), s.BorderWidth(1),
		s.Dynamic(func() s.Attr {
			pal := theme.For()
			return s.Of(
				s.Background(pal.Panel),
				s.BorderColor(pal.Divider),
				s.TextColor(pal.TextMuted),
				s.Hover(s.Background(pal.RowHover), s.TextColor(pal.Text)),
			)
		}),
	).Children(func() {
		ui.Icon(icon.Search).Style(s.Width(13), s.Height(13), s.NoShrink(true))
		ui.Text(locales.CommandCenterHint()).Style(
			s.FontSize(12), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
		)
		if keys != "" {
			widget.Kbd(keys)
		}
	}).OnClick(func() { sh.Run("palette.open") })
}
