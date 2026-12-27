package activity

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/inbox"
	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/data/work"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/text"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/protocol"
)

const needsShown = 5

type Sidebar struct {
	rem  *remote.State
	inb  *inbox.State
	open func(loc string)

	more   *ui.Set[string]
	closed *ui.Set[string]
}

func New(rem *remote.State, inb *inbox.State, open func(loc string)) *Sidebar {
	return &Sidebar{
		rem: rem, inb: inb, open: open,
		more:   ui.NewSet[string](),
		closed: ui.NewSet[string](),
	}
}

func (sb *Sidebar) Reset() {
	sb.more.Clear()
	sb.closed.Clear()
}

func (sb *Sidebar) project(id string) (protocol.Project, bool) {
	for _, p := range sb.rem.Projects() {
		if p.ID == id {
			return p, true
		}
	}
	return protocol.Project{}, false
}

func (sb *Sidebar) NeedsYouStrip(shown func(loc string) bool) {
	remRev := widget.Track(sb.rem)
	inbRev := widget.Track(sb.inb)
	ui.Dynamic(func() {
		_ = remRev.Get()
		_ = inbRev.Get()
		all := work.Split(sb.rem.Tasks(), sb.rem.Workflows().Runs, sb.inb.Unread)
		if len(all.Needs) == 0 {
			return
		}
		open := !sb.closed.Has("needs")
		widget.AccordionHead("needs", locales.SideNeedsYou(), len(all.Needs), open, nil, func() {
			sb.closed.Toggle("needs")
		}).Style(s.Margin(8, 0, 2, 0))
		if open {
			moreOpen := sb.more.Has("needs")
			for i, it := range all.Needs {
				if i == needsShown && !moreOpen {
					break
				}
				sb.needsRow(it, shown)
			}
			if len(all.Needs) > needsShown {
				moreButton("needs", len(all.Needs)-needsShown, moreOpen, func() { sb.more.Toggle("needs") })
			}
		}
		ui.Box().Style(s.Height(1), s.Margin(8, 6, 4, 6), s.Background(theme.Divider), s.NoShrink(true))
	})
}

func moreButton(key string, hidden int, open bool, onClick func()) {
	label := locales.ShowMore(hidden)
	if open {
		label = locales.ShowLess()
	}
	ui.ButtonBase().Key("more-"+key).Label(label).Style(
		s.Height(26), s.Radius(7), s.Align(s.Center), s.Justify(s.Center),
		s.Dynamic(func() s.Attr {
			pal := theme.For()
			return s.Of(s.TextColor(pal.TextFaint), s.Hover(s.TextColor(pal.TextMuted)))
		}),
	).Children(func() {
		ui.Text(label).Style(theme.FontSize(12))
	}).OnClick(onClick)
}

func loc(it work.Item) string {
	if it.Run != nil {
		return route.Workflow(it.Run.ID)
	}
	return route.Task(it.Task.ID)
}

func tip(it work.Item) string {
	if it.Run != nil {
		if it.Run.Name != "" && it.Run.Name != it.Run.Title {
			return it.Run.Name + "\n" + it.Run.Title
		}
		return it.Run.Title
	}
	j := *it.Task
	return j.Label(j.TargetLabel()) + "\n" + text.Clip(j.Prompt, 300)
}

func (sb *Sidebar) subline(it work.Item) string {
	var parts []string
	if it.Task != nil {
		if it.Task.Number > 0 {
			parts = append(parts, it.Task.Code())
		}
		if label := sb.rem.TaskTargetLabel(*it.Task); label != "" {
			parts = append(parts, label)
		}
		if p, ok := sb.project(it.Task.ProjectID); ok {
			parts = append(parts, p.Name)
		}
	} else if it.Run != nil {
		parts = append(parts, text.StateWord(string(it.Run.State)))
		if len(it.Tasks) > 0 {
			if p, ok := sb.project(it.Tasks[0].ProjectID); ok {
				parts = append(parts, p.Name)
			}
			parts = append(parts, locales.SubchatSteps(len(it.Tasks)))
		}
	}
	return strings.Join(parts, " · ")
}

func (sb *Sidebar) needsRow(it work.Item, shown func(string) bool) {
	target := loc(it)
	selected := func() bool { return shown(target) }
	sub := sb.subline(it)
	row := widget.SideRow(it.ID(), selected).Label(it.Title()).Tooltip(tip(it)).Style(
		s.Height(s.Auto), s.MinHeight(40), s.Padding(5, 8), s.Align(s.Center),
	)
	row.Children(func() {
		ui.Row().Style(s.Width(15), s.NoShrink(true), s.Justify(s.Center), s.Align(s.Center)).Children(func() {
			widget.StatusIcon(it.State(), true, 12)
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Row().Style(s.Gap(6), s.Align(s.Center), s.MinWidth(0)).Children(func() {
				attrs := []s.Attr{theme.FontSize(13), s.TextColor(theme.Text), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0)}
				if it.Unread {
					attrs = append(attrs, s.FontWeight(600))
				}
				ui.Text(it.Title()).Style(attrs...)
				switch {
				case it.Pending():
					widget.Chip(locales.TagReview(), widget.MarkWarn)
				case it.Asks():
					widget.Chip(locales.TagAsks(), widget.MarkWarn)
				default:
					widget.Chip(locales.TagFailed(), widget.MarkBad)
				}
			})
			if sub != "" {
				ui.Text(sub).Style(
					theme.FontSize(11.5), s.TextColor(theme.TextFaint), s.FontFeatures("tnum"),
					s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0),
				)
			}
		})
	})
	row.OnClick(func() {
		if !ui.Untrack(selected) {
			sb.open(target)
		}
	})
}
