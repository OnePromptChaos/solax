package tasks

import (
	"cmp"
	"slices"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/text"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/protocol"
)

func (p *Page) lineageBar(id string, rev *ui.Signal[uint64], task func() protocol.Task) {
	parent := ui.NewMemo(func() protocol.Task {
		par, _ := p.rem.ParentTask(task())
		return par
	})
	children := ui.NewMemoFunc(func() []protocol.Task {
		_ = rev.Get()
		return p.rem.ChildTasks(id)
	}, slices.Equal)
	hasLineage := ui.NewMemo(func() bool {
		return parent.Get().ID != "" || len(children.Get()) > 0
	})

	ui.Show(hasLineage, func() {
		ui.Row().Key("task-lineage-"+id).Style(
			s.Justify(s.Center), s.Padding(6, widget.Gutter), s.NoShrink(true),
			s.BorderWidth(0, 0, 1, 0),
			s.Dynamic(func() s.Attr {
				return s.BorderColor(theme.For().Divider.Alpha(0.55))
			}),
		).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.MaxWidth(widget.ReadW), s.Gap(6)).Children(func() {
				ui.Show(func() bool { return parent.Get().ID != "" }, func() {
					p.parentRow(parent)
				})
				ui.Show(func() bool { return len(children.Get()) > 0 }, func() {
					p.workersRow(rev, children)
				})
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

func (p *Page) workersRow(rev *ui.Signal[uint64], children *ui.Memo[[]protocol.Task]) {
	ui.Row().Style(s.Align(s.Center), s.Gap(8), s.Wrap(true), s.MinWidth(0)).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(5), s.NoShrink(true)).Children(func() {
			ui.Icon(icon.Agent).Style(s.Width(12), s.Height(12), s.TextColor(theme.TextMuted))
			ui.Text(locales.TaskWorkers()).Style(theme.FontSize(11.5), s.FontWeight(600), s.TextColor(theme.TextMuted), s.SingleLine(true))
			ui.Text(func() string { return text.Count(len(children.Get())) }).Style(
				theme.FontSize(10.5), s.FontWeight(500), s.TextColor(theme.TextFaint), s.FontFeatures("tnum"),
				s.Padding(1, 5), s.Radius(6), s.Background(theme.Chip),
			)
		})
		ui.Dynamic(func() {
			_ = rev.Get()
			_ = p.stopSeq.Get()
			for _, child := range children.Get() {
				ch := child
				p.workerPill(ch)
			}
		})
	})
}

func (p *Page) workerPill(ch protocol.Task) {
	active := ch.State.Active()
	canStop := active && p.rem.TaskAccess(ch).CanStop
	stopping := p.stopping[ch.ID]
	code := ""
	if ch.Number > 0 {
		code = ch.Code()
	}
	title := cmp.Or(ch.Title, p.rem.TaskTargetLabel(ch), code, locales.SessionUntitled())
	status := text.StateWord(string(ch.State))

	ui.Row().Key("worker-pill-"+ch.ID).Style(
		s.Height(26), s.Radius(7), s.BorderWidth(1), s.Align(s.Center), s.Overflow(s.Clip), s.NoShrink(true),
		s.Dynamic(func() s.Attr {
			pal := theme.For()
			if active {
				return s.Of(s.Background(pal.Accent.Alpha(0.1)), s.BorderColor(pal.Accent.Alpha(0.35)))
			}
			return s.Of(s.Background(pal.Panel), s.BorderColor(pal.Divider.Alpha(0.75)))
		}),
	).Children(func() {
		openBtn := ui.ButtonBase().Key("open-"+ch.ID).Label(ch.Label(title)).Tooltip(ch.Label(title) + " · " + status).Style(
			s.Height(24), s.Padding(0, 8), s.Gap(5), s.Align(s.Center),
			s.Dynamic(func() s.Attr {
				return s.Hover(s.Background(theme.For().RowHover))
			}),
		)
		openBtn.Children(func() {
			widget.StatusIcon(string(ch.State), false, 10)
			if code != "" {
				ui.Text(code).Style(
					s.Font("monospace"), theme.FontSize(11), s.FontWeight(600), s.SingleLine(true), s.NoShrink(true),
					s.TextColor(func() s.Color {
						if active {
							return theme.For().Accent
						}
						return theme.For().Text
					}),
				)
			}
			ui.Text(title).Style(
				theme.FontSize(11.5), s.TextColor(theme.Text), s.SingleLine(true), s.Ellipsis("…"), s.MaxWidth(180),
			)
			ui.Text(status).Style(
				theme.FontSize(11), s.SingleLine(true), s.NoShrink(true),
				s.TextColor(func() s.Color {
					pal := theme.For()
					switch ch.State {
					case protocol.TaskRunning, protocol.TaskQueued:
						return pal.Accent
					case protocol.TaskDone:
						return pal.Success
					case protocol.TaskFailed:
						return pal.Danger
					}
					return pal.TextFaint
				}),
			)
		})
		openBtn.OnClick(func() {
			if p.open != nil {
				p.open(route.Task(ch.ID))
			}
		})

		if canStop {
			stopLabel := locales.Stop()
			if code != "" {
				stopLabel += " " + code
			}
			stopBtn := ui.ButtonBase().Key("stop-"+ch.ID).Group().Label(stopLabel).Tooltip(locales.Stop()).
				Disabled(stopping).Style(
				s.Width(24), s.Height(24), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
				s.BorderWidth(0, 0, 0, 1),
				s.Dynamic(func() s.Attr {
					pal := theme.For()
					return s.Of(
						s.BorderColor(pal.Accent.Alpha(0.25)),
						s.Hover(s.Background(pal.Danger)),
					)
				}),
			)
			stopBtn.Children(func() {
				if stopping {
					widget.StatusIcon("running", false, 10)
					return
				}
				ui.Box().Style(
					s.Width(7), s.Height(7), s.Radius(1.5),
					s.Dynamic(func() s.Attr {
						pal := theme.For()
						return s.Of(s.Background(pal.Danger), s.GroupHover(s.Background(pal.OnSolid)))
					}),
				)
			})
			stopBtn.OnClick(func() { p.interrupt(ch) })
		}
	})
}
