package workflows

import (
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

func (p *Page) SidebarSubtitle() string {
	l := p.rem.Workflows()
	return text.Count(len(l.Runs))
}

func (p *Page) SidebarWaiting() bool {
	for _, w := range p.rem.Workflows().Runs {
		if w.State == protocol.WorkflowWaiting || w.State == protocol.WorkflowPending {
			return true
		}
	}
	return false
}

func (p *Page) SidebarActions() {
	widget.IconButton(icon.Reload, locales.Refresh(), p.rem.ReloadWorkflows)
	widget.IconButton(icon.Promote, locales.OpenAll(), func() {
		if p.open != nil {
			p.open(route.Workflows)
		}
	})
}

func (p *Page) Sidebar(shown func(loc string) bool) {
	rev := widget.Track(p.rem)
	ui.Dynamic(func() {
		_ = rev.Get()
		l := p.rem.Workflows()
		if len(l.Runs) == 0 && len(l.Saved) == 0 {
			widget.Note(locales.WorkflowsEmptyTitle())
			return
		}
		if len(l.Runs) > 0 {
			sideHead("runs", locales.WorkflowRuns(), len(l.Runs))
			for _, w := range l.Runs {
				p.sideRunRow(w, shown)
			}
		}
		if len(l.Saved) > 0 {
			sideHead("saved", locales.WorkflowSaved(), len(l.Saved))
			for _, sw := range l.Saved {
				p.sideSavedRow(sw, shown)
			}
		}
	})
}

func (p *Page) sideRunRow(w protocol.Workflow, shown func(loc string) bool) {
	target := route.Workflow(w.ID)
	selected := func() bool { return shown(target) }
	at := w.UpdatedAt
	if at.IsZero() {
		at = w.CreatedAt
	}
	row := widget.SideRow("wrun-"+w.ID, selected).Label(w.Title).Tooltip(w.Title).Style(
		s.Height(s.Auto), s.MinHeight(40), s.Padding(5, 8), s.Align(s.Center),
	)
	row.Children(func() {
		ui.Row().Style(s.Width(15), s.NoShrink(true), s.Justify(s.Center), s.Align(s.Center)).Children(func() {
			widget.StatusIcon(string(w.State), w.State == protocol.WorkflowWaiting || w.State == protocol.WorkflowPending || w.State == protocol.WorkflowFailed, 12)
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Row().Style(s.Gap(6), s.Align(s.Center), s.MinWidth(0)).Children(func() {
				ui.Text(w.Title).Style(
					theme.FontSize(13), s.TextColor(theme.Text), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
				)
				switch w.State {
				case protocol.WorkflowPending:
					widget.Chip(locales.TagReview(), widget.MarkWarn)
				case protocol.WorkflowWaiting:
					widget.Chip(locales.TagAsks(), widget.MarkWarn)
				default:
					if !at.IsZero() {
						ui.Text(text.Since(at)).Style(
							theme.FontSize(11.5), s.TextColor(theme.TextFaint), s.FontFeatures("tnum"), s.SingleLine(true), s.NoShrink(true),
						)
					}
				}
			})
			sub := text.StateWord(string(w.State))
			if w.Name != "" && w.Name != w.Title {
				sub = w.Name + " · " + sub
			}
			ui.Text(sub).Style(theme.FontSize(11.5), s.TextColor(theme.TextFaint), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0))
		})
	})
	row.OnClick(func() {
		if p.open != nil {
			p.open(target)
		}
	})
}

func (p *Page) sideSavedRow(sw protocol.SavedWorkflow, shown func(loc string) bool) {
	target := route.Workflow(sw.Name)
	selected := func() bool { return shown(target) }
	row := widget.SideRow("wsaved-"+sw.Name, selected).Label(sw.Name).Tooltip(sw.Description).Style(
		s.Height(s.Auto), s.MinHeight(40), s.Padding(5, 8), s.Align(s.Center),
	)
	row.Children(func() {
		ui.Row().Style(s.Width(15), s.NoShrink(true), s.Justify(s.Center), s.Align(s.Center)).Children(func() {
			ui.Icon(icon.Workflow).Style(s.Width(13), s.Height(13), s.TextColor(theme.TextFaint))
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Text(sw.Name).Style(
				theme.FontSize(13), s.TextColor(theme.Text), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0),
			)
			if sw.Description != "" {
				ui.Text(sw.Description).Style(
					theme.FontSize(11.5), s.TextColor(theme.TextFaint), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0),
				)
			}
		})
		ui.Icon(icon.Play).Style(s.Width(11), s.Height(11), s.TextColor(theme.TextFaint), s.NoShrink(true))
	})
	row.OnClick(func() {
		if p.open != nil {
			p.open(target)
		}
	})
}

func sideHead(key, title string, n int) {
	ui.Row().Key("whead-"+key).Style(
		s.Height(26), s.Margin(8, 0, 2, 0), s.Padding(0, 8), s.Gap(6), s.Align(s.Center), s.NoShrink(true),
	).Children(func() {
		ui.Text(title).Style(theme.FontSize(11.5), s.FontWeight(500), s.TextColor(theme.TextFaint), s.SingleLine(true))
		if n > 0 {
			ui.Textf("%d", n).Style(theme.FontSize(11.5), s.TextColor(theme.TextFaint), s.FontFeatures("tnum"))
		}
	})
}
