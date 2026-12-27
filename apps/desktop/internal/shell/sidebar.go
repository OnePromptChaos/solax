package shell

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/text"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
)

func (sh *Shell) sidebarHost(remRev, inbRev *ui.Signal[uint64]) {
	v := sh.sidebar
	if v == nil {
		return
	}
	title := text.ActionTitle(v.Action)
	ui.Row().Key("side-head").Style(
		s.Height(34), s.NoShrink(true), s.Align(s.Center), s.Gap(6),
		s.Padding(8, 8, 2, 12),
	).Children(func() {
		ui.Text(title).Style(
			theme.FontSize(12.5), s.FontWeight(600), s.TextColor(theme.Text), s.SingleLine(true), s.NoShrink(true),
		)
		if v.Subtitle != nil {
			fn := v.Subtitle
			sub := ui.NewMemo(func() string {
				_ = remRev.Get()
				_ = inbRev.Get()
				return fn()
			})
			ui.Show(func() bool { return sub.Get() != "" }, func() {
				ui.Text(sub.Get).Style(
					theme.FontSize(11.5), s.TextColor(theme.TextFaint), s.FontFeatures("tnum"),
					s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
				)
			})
		}
		ui.Spacer()
		if v.Actions != nil {
			ui.Row().Style(s.Gap(2), s.Align(s.Center), s.NoShrink(true)).Children(v.Actions)
		}
	})

	ui.ScrollView().Key("side-body").Style(
		s.Grow(1), s.MinHeight(0), s.Padding(4, 8, 10, 8), s.Gap(2),
	).Children(func() {
		if v.View != nil {
			v.View(sh.shown)
		}
	})
}
