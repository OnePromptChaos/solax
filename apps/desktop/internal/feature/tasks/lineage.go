package tasks

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/protocol"
)

// lineageBar shows a parent-session navigation bar when viewing a delegated child worker.
func (p *Page) lineageBar(id string, _ *ui.Signal[uint64], task func() protocol.Task) {
	parent := ui.NewMemo(func() protocol.Task {
		par, _ := p.rem.ParentTask(task())
		return par
	})
	hasParent := ui.NewMemo(func() bool {
		return parent.Get().ID != ""
	})

	ui.Show(hasParent, func() {
		ui.Row().Key("task-lineage-"+id).Style(
			s.Justify(s.Center), s.Padding(6, widget.Gutter), s.NoShrink(true),
			s.BorderWidth(0, 0, 1, 0),
			s.Dynamic(func() s.Attr {
				return s.BorderColor(theme.For().Divider.Alpha(0.55))
			}),
		).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.MaxWidth(widget.ReadW), s.Gap(6)).Children(func() {
				p.parentRow(parent)
			})
		})
	})
}

func (p *Page) parentRow(parent *ui.Memo[protocol.Task]) {
	ui.Row().Style(s.Align(s.Center), s.MinWidth(0)).Children(func() {
		btn := ui.ButtonBase().Key("open-parent").Label(func() string {
			par := parent.Get()
			return locales.ParentSession() + " " + par.Label(par.Title)
		}).Style(
			s.Height(26), s.Padding(0, 8), s.Gap(6), s.Radius(6), s.Align(s.Center),
			s.MinWidth(0), s.MaxWidth(widget.ReadW),
			ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 110 * time.Millisecond}, Colors: true}),
			s.Dynamic(func() s.Attr {
				pal := theme.For()
				return s.Of(
					s.Background(pal.Panel), s.BorderWidth(1), s.BorderColor(pal.Divider.Alpha(0.75)),
					s.Hover(s.Background(pal.RowHover)),
				)
			}),
		)
		btn.Children(func() {
			ui.Icon(icon.ArrowLeft).Style(s.Width(11), s.Height(11), s.TextColor(theme.TextMuted), s.NoShrink(true))
			ui.Text(locales.ParentSession()).Style(theme.FontSize(11.5), s.FontWeight(500), s.TextColor(theme.TextMuted), s.SingleLine(true), s.NoShrink(true))
			ui.Dynamic(func() {
				par := parent.Get()
				if par.Number > 0 {
					ui.Text(par.Code()).Style(
						s.Font("monospace"), theme.FontSize(11), s.FontWeight(600),
						s.TextColor(theme.Text), s.SingleLine(true), s.NoShrink(true),
					)
				}
				if title := par.Title; title != "" {
					ui.Text(title).Style(
						theme.FontSize(12), s.TextColor(theme.Text),
						s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
					)
				}
			})
		})
		btn.OnClick(func() {
			if par := parent.Peek(); par.ID != "" && p.open != nil {
				p.open(route.Task(par.ID))
			}
		})
	})
}
