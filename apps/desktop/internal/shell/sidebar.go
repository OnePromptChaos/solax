package shell

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/text"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
)

func (sh *Shell) sidebarHost(mainPath func() string, remRev, inbRev *ui.Signal[uint64]) {
	if len(sh.views) == 0 {
		sh.legacySidebar(mainPath)
		return
	}
	if len(sh.views) > 1 {
		sh.sidebarIconStrip(remRev, inbRev)
	}
	ui.DynamicOn(sh.activeView.Get, func(id string) {
		v, ok := sh.findView(id)
		if !ok {
			return
		}
		title := text.ActionTitle(v.Action)
		if title == "" {
			title = v.ID
		}
		topPad := float32(4)
		if len(sh.views) == 1 {
			topPad = 8
		}
		ui.Row().Key("side-head").Style(
			s.Height(34), s.NoShrink(true), s.Align(s.Center), s.Gap(6),
			s.Padding(topPad, 8, 2, 12),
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

		ui.ScrollView().Key("side-body-"+v.ID).Style(
			s.Grow(1), s.MinHeight(0), s.Padding(4, 8, 10, 8), s.Gap(2),
		).Children(func() {
			if v.View != nil {
				v.View(sh.shown)
			}
		})

		if v.Dock != nil {
			v.Dock(sh.shown)
		}
	})
}

func (sh *Shell) legacySidebar(mainPath func() string) {
	ui.Column().Key("nav").Style(s.NoShrink(true), s.Padding(8, 8, 0, 8), s.Gap(1)).Children(func() {
		for _, n := range sh.nav {
			sh.navRow(n, mainPath)
		}
	})
	ui.ScrollView().Key("sections").Style(
		s.Grow(1), s.Padding(0, 8, 12, 8), s.Gap(1),
	).Children(func() {
		for _, sec := range sh.sections {
			sec(sh.shown)
		}
	})
}
