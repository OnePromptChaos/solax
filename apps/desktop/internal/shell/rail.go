package shell

import (
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/text"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
)

const RailW = 46

func (sh *Shell) railView(mainPath func() string, remRev, inbRev *ui.Signal[uint64]) {
	ui.Column().Key("rail").Style(
		s.Width(RailW), s.NoShrink(true), s.Align(s.Center), s.Padding(6, 0, 8, 0), s.Gap(2),
		s.Background(theme.Rail),
		s.BorderWidth(0, 1, 0, 0), s.BorderColor(theme.Divider),
	).Children(func() {
		hasWork, hasSetup := false, false
		for _, v := range sh.views {
			if v.Group == RailWork {
				hasWork = true
			} else {
				hasSetup = true
			}
		}
		for _, v := range sh.views {
			if v.Group == RailWork {
				sh.railItem(v, remRev, inbRev)
			}
		}
		if hasWork && hasSetup {
			ui.Box().Style(
				s.Width(20), s.Height(1), s.Margin(4, 0), s.Background(theme.Divider), s.NoShrink(true),
			)
		}
		for _, v := range sh.views {
			if v.Group == RailSetup {
				sh.railItem(v, remRev, inbRev)
			}
		}

		ui.Spacer()

		sh.railButton(
			"settings",
			icon.Gear,
			locales.Settings(),
			text.Tip(locales.Settings(), "settings.open"),
			func() bool { return mainPath() == route.Settings },
			nil,
			func() { sh.Run("settings.open") },
		)
	})
}

func (sh *Shell) railItem(v SidebarView, remRev, inbRev *ui.Signal[uint64]) {
	label := text.ActionTitle(v.Action)
	if label == "" {
		label = v.ID
	}
	id := v.ID
	var badge func() Badge
	if v.Badge != nil {
		fn := v.Badge
		m := ui.NewMemo(func() Badge {
			_ = remRev.Get()
			_ = inbRev.Get()
			return fn()
		})
		badge = m.Get
	}
	sh.railButton(
		"rail-"+id,
		v.Icon,
		label,
		text.Tip(label, v.Action),
		func() bool { return !sh.sidebarHidden.Get() && sh.activeView.Get() == id },
		badge,
		func() { sh.toggleView(id) },
	)
}

func (sh *Shell) railButton(key string, svg *ui.SVG, label, tip string, active func() bool, badge func() Badge, onClick func()) {
	ui.ButtonBase().Key(key).Label(label).Tooltip(tip).Style(
		s.Width(RailW), s.Height(40), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		s.Dynamic(func() s.Attr {
			pal := theme.For()
			if active() {
				return s.TextColor(pal.Text)
			}
			return s.Of(s.TextColor(pal.TextFaint), s.Hover(s.TextColor(pal.Text)))
		}),
	).Children(func() {
		ui.Show(active, func() {
			ui.Box().Style(
				s.Position(s.Absolute), s.Left(0), s.Top(8), s.Bottom(8), s.Width(2),
				s.Radius(1), s.Background(theme.Text),
			)
		})
		ui.Icon(svg).Style(s.Width(18), s.Height(18))
		if badge != nil {
			ui.Show(func() bool {
				b := badge()
				return b.Count > 0 || b.Dot
			}, func() {
				ui.Show(func() bool { return badge().Count > 0 }, func() {
					ui.Row().Style(
						s.Position(s.Absolute), s.Top(5), s.Right(6),
						s.MinWidth(15), s.Height(15), s.Padding(0, 4), s.Radius(7.5),
						s.Align(s.Center), s.Justify(s.Center),
						s.Dynamic(func() s.Attr {
							pal := theme.For()
							m := badge().Mark
							bg := m.Color(pal)
							if m == widget.MarkQuiet {
								bg = pal.Accent
							}
							fg := s.Hex("#ffffff")
							if m == widget.MarkWarn {
								fg = s.Hex("#181818")
							}
							return s.Of(s.Background(bg), s.TextColor(fg))
						}),
					).Children(func() {
						ui.Text(func() string {
							n := badge().Count
							if n > 99 {
								return "99+"
							}
							return strconv.Itoa(n)
						}).Style(s.FontSize(10), s.FontWeight(600), s.FontFeatures("tnum"), s.SingleLine(true))
					})
				}, func() {
					ui.Box().Style(
						s.Position(s.Absolute), s.Top(8), s.Right(10),
						s.Width(6), s.Height(6), s.Radius(3),
						s.Background(func() s.Color {
							pal := theme.For()
							m := badge().Mark
							if m == widget.MarkQuiet {
								return pal.Attention
							}
							return m.Color(pal)
						}),
					)
				})
			})
		}
	}).OnClick(onClick)
}
