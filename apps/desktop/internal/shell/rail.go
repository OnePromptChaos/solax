package shell

import (
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/text"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
)

func (sh *Shell) sidebarIconStrip(remRev, inbRev *ui.Signal[uint64]) {
	ui.Row().Key("side-icons").Style(
		s.Height(widget.WorkbenchBar), s.NoShrink(true), s.Align(s.Center), s.Padding(0, 8), s.Gap(2),
		s.Background(theme.Rail),
		s.BorderWidth(0, 0, 1, 0), s.BorderColor(theme.Divider),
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
				sh.topIconItem(v, remRev, inbRev)
			}
		}
		if hasWork && hasSetup {
			ui.Box().Style(
				s.Width(1), s.Height(16), s.Margin(0, 3), s.Background(theme.Divider), s.NoShrink(true),
			)
		}
		for _, v := range sh.views {
			if v.Group == RailSetup {
				sh.topIconItem(v, remRev, inbRev)
			}
		}
		ui.Spacer()
	})
}

func (sh *Shell) topIconItem(v SidebarView, remRev, inbRev *ui.Signal[uint64]) {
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
	sh.topIconButton(
		"rail-"+id,
		v.Icon,
		label,
		text.Tip(label, v.Action),
		func() bool { return sh.activeView.Get() == id },
		badge,
		func() { sh.ShowView(id) },
	)
}

func (sh *Shell) topIconButton(key string, svg *ui.SVG, label, tip string, active func() bool, badge func() Badge, onClick func()) {
	ui.ButtonBase().Key(key).Label(label).Tooltip(tip).Style(
		s.Width(30), s.Height(28), s.Radius(6), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		s.Dynamic(func() s.Attr {
			pal := theme.For()
			if active() {
				return s.Of(s.Background(pal.RowSelected), s.TextColor(pal.Text))
			}
			return s.Of(s.Background(s.Transparent), s.TextColor(pal.TextFaint), s.Hover(s.Background(pal.RowHover), s.TextColor(pal.Text)))
		}),
	).Children(func() {
		ui.Icon(svg).Style(s.Width(16), s.Height(16))
		if badge != nil {
			ui.Show(func() bool {
				b := badge()
				return b.Count > 0 || b.Dot
			}, func() {
				ui.Show(func() bool { return badge().Count > 0 }, func() {
					ui.Row().Style(
						s.Position(s.Absolute), s.Top(2), s.Right(2),
						s.MinWidth(14), s.Height(14), s.Padding(0, 3.5), s.Radius(7),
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
						}).Style(s.FontSize(9.5), s.FontWeight(600), s.FontFeatures("tnum"), s.SingleLine(true))
					})
				}, func() {
					ui.Box().Style(
						s.Position(s.Absolute), s.Top(5), s.Right(5),
						s.Width(5), s.Height(5), s.Radius(2.5),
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
